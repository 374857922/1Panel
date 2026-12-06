package adminapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

const fleetBinaryPath="/usr/local/sbin/fleet-agent"
var receiptIDPattern=regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var receiptHashPattern=regexp.MustCompile("^[0-9a-f]{64}$")

// A durable hard-link receipt is published before the destination. An unknown
// SSH result can be recovered without deleting a pre-existing or replaced file.
// Parent paths must be root-owned, canonical and non-writable by other users.
func sshReceiptPrefix(id,hash string)(string,error){
	if !receiptIDPattern.MatchString(id)||!receiptHashPattern.MatchString(hash){return "",errors.New("invalid receipt")}
	return fmt.Sprintf("set -eu; dest=%s; receipt=/usr/local/sbin/.fleet-enroll-%s; expected=%s; ",fleetBinaryPath,id,hash)+
		"for p in /usr /usr/local /usr/local/sbin; do test -d \"$p\"; test ! -L \"$p\"; test \"$(stat -c %u \"$p\")\" = 0; test -z \"$(find \"$p\" -maxdepth 0 -perm /022 -print)\"; done; "+
		"test \"$(readlink -f /usr/local/sbin)\" = /usr/local/sbin; "+
		"verify() { test -f \"$1\" && test ! -L \"$1\" && test \"$(stat -c %u \"$1\")\" = 0 && test \"$(stat -c %a \"$1\")\" = 755 && test \"$(sha256sum \"$1\" | cut -d ' ' -f1)\" = \"$expected\"; }; ",nil
}
func sshPublishScript(id,hash string)(string,error){
	prefix,err:=sshReceiptPrefix(id,hash);if err!=nil{return "",err}
	return prefix+"test ! -e \"$dest\" && test ! -L \"$dest\"; test ! -e \"$receipt\" && test ! -L \"$receipt\"; "+
		"umask 077; tmp=$(mktemp /usr/local/sbin/.fleet-upload.XXXXXXXX); trap 'rm -f -- \"$tmp\"' EXIT; "+
		"cat > \"$tmp\"; chmod 0755 \"$tmp\"; verify \"$tmp\"; sync -f \"$tmp\"; "+
		"ln -T -- \"$tmp\" \"$receipt\"; sync -f /usr/local/sbin; ln -T -- \"$receipt\" \"$dest\"; sync -f /usr/local/sbin",nil
}
func sshCompensateScript(id,hash string)(string,error){
	prefix,err:=sshReceiptPrefix(id,hash);if err!=nil{return "",err}
	return prefix+
		// Never remove an executable that may belong to a functioning Fleet.
		"test ! -e /etc/1panel/fleet-agent/agent-pairing.json; test ! -L /etc/1panel/fleet-agent/agent-pairing.json; "+
		"state=$(systemctl show -p LoadState --value fleet-agent.service); test \"$state\" = not-found; "+
		"command -v pgrep >/dev/null; if pgrep -x fleet-agent >/dev/null; then exit 1; else test \"$?\" = 1; fi; "+
		"if test ! -e \"$receipt\" && test ! -L \"$receipt\"; then test ! -e \"$dest\" && test ! -L \"$dest\"; exit; fi; "+
		"verify \"$receipt\"; "+
		"if test -e \"$dest\" || test -L \"$dest\"; then verify \"$dest\"; test \"$dest\" -ef \"$receipt\"; rm -- \"$dest\"; sync -f /usr/local/sbin; fi; "+
		"rm -- \"$receipt\"; sync -f /usr/local/sbin; test ! -e \"$dest\" && test ! -L \"$dest\"",nil
}
func(a API) publishEnrollmentFleetBinary(ctx context.Context,target *sshTarget,actor string,j registry.SSHEnrollmentTransaction,local string)error{
	f,err:=os.Open(local);if err!=nil{return err}
	defer f.Close()
	digest:=sha256.New()
	if _,err=io.Copy(digest,f);err!=nil{return err}
	hash:=hex.EncodeToString(digest.Sum(nil))
	if _,err=f.Seek(0,io.SeekStart);err!=nil{return err}
	cmd,err:=sshPublishScript(j.ID,hash);if err!=nil{return err}
	if err=a.Store.RecordSSHBinaryIntent(ctx,actor,j.ID,hash);err!=nil{return err}
	_,_,err=runSSHCommand(target,cmd,f)
	return err
}

// This is a narrowly scoped compensation, not a native 1Panel uninstall.
// Existing native services, data and the locally generated identity remain.
func(a API) compensateEnrollmentFleetBinary(ctx context.Context,target *sshTarget,actor,id string)error{
	j,err:=a.Store.SSHEnrollment(ctx,id);if err!=nil{return err}
	if j.State!="open"||j.NodeID!=""||j.FleetBinarySHA256==""{return registry.ErrStateConflict}
	cmd,err:=sshCompensateScript(id,j.FleetBinarySHA256);if err!=nil{return err}
	if _,_,err=runSSHCommand(target,cmd,nil);err!=nil{return err}
	return a.Store.ClearSSHBinaryIntent(ctx,actor,id,j.FleetBinarySHA256)
}

// Auto-compensate only when the original connection remains usable, the Core
// record proves no node was registered and the receipt still proves ownership.
// A disconnected session retains its durable intent for explicit later retry.
func(a API) tryEnrollmentCompensation(ctx context.Context,target *sshTarget,actor,id string){
	if ctx.Err()!=nil{return}
	cleanup,cancel:=context.WithTimeout(ctx,8*time.Second)
	defer cancel()
	stop:=context.AfterFunc(cleanup,func(){_ = target.Close()})
	defer stop()
	_ = a.compensateEnrollmentFleetBinary(cleanup,target,actor,id)
}
func discardEnrollmentReceipt(ctx context.Context,target *sshTarget,j registry.SSHEnrollmentTransaction){
	if j.FleetBinarySHA256==""{return}
	prefix,err:=sshReceiptPrefix(j.ID,j.FleetBinarySHA256);if err!=nil{return}
	// After registration the target binary is never removed here.
	cleanup,cancel:=context.WithTimeout(ctx,8*time.Second)
	defer cancel()
	stop:=context.AfterFunc(cleanup,func(){_ = target.Close()})
	defer stop()
	_,_,_ = runSSHCommand(target,prefix+"if test -e \"$receipt\" || test -L \"$receipt\"; then verify \"$receipt\"; verify \"$dest\"; test \"$dest\" -ef \"$receipt\"; rm -- \"$receipt\"; sync -f /usr/local/sbin; fi",nil)
}
