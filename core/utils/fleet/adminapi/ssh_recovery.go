package adminapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/monitor"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

func (a API) sshTransactions(c *gin.Context){
	n,yes:=limit(c);if !yes{return}
	v,err:=a.Store.SSHEnrollments(c.Request.Context(),n)
	result(c,v,err)
}
func (a API) abandonSSHTransaction(c *gin.Context){
	var req struct{Confirm bool `json:"confirm"`}
	if !read(c,&req){return}
	if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
	if !sshEnrollmentLock.TryLock(){fail(c,409,"SSH_ENROLLMENT_BUSY");return}
	defer sshEnrollmentLock.Unlock()
	result(c,nil,a.Store.AbandonSSHEnrollment(c.Request.Context(),actor(c),c.Param("id")))
}

func (a API) resumeSSHEnrollment(c *gin.Context,target *sshTarget,journal registry.SSHEnrollmentTransaction,cp string,ca *fleet.CertificateAuthority,endpoint fleet.AgentEndpoint){
	ctx:=c.Request.Context()
	node,err:=a.Store.Get(ctx,journal.NodeID)
	if err!=nil{result(c,nil,err);return}
	if node.Name!=journal.Name||node.Endpoint!=journal.Endpoint||(node.State!=registry.Pending&&node.State!=registry.Approved){
		fail(c,409,"SSH_RESUME_CONFLICT");return
	}
	// Never trust a new CSR or replace the original node identity on recovery.
	out,_,err:=runSSHCommand(target,"test -S /etc/1panel/agent.sock && /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent csr",nil)
	var csr struct{CSR string `json:"csr"`;Fingerprint string `json:"fingerprint"`}
	if err!=nil||json.Unmarshal([]byte(out),&csr)!=nil{fail(c,409,"SSH_RESUME_CONFLICT");return}
	_,fp,err:=fleet.ValidateEnrollmentCSR([]byte(csr.CSR))
	if err!=nil||fp!=node.CSRFingerprint||fp!=csr.Fingerprint{fail(c,409,"SSH_RESUME_CONFLICT");return}
	var stage, arch, version string
	if journal.ReleaseDigest != "" {
		out, _, err := runSSHCommand(target, "uname -m", nil)
		var supported bool
		arch, supported = normalizeTargetArch(out)
		if err != nil || !supported {
			fail(c, 422, "SSH_ARCH_UNSUPPORTED")
			return
		}
		release, dir, err := stageSSHRelease(ctx, journal.ReleaseDigest, arch)
		if err != nil {
			fail(c, 409, "SSH_VERIFIED_RELEASE_MISSING")
			return
		}
		defer os.RemoveAll(dir)
		stage, version = dir, release.Version
	}
	a.completeSSHEnrollment(c, target, journal, node, cp, ca, endpoint, "", "", stage, arch, version)
}

// Resume only at a verified registration checkpoint. Core does not persist SSH
// secrets, does not replay native installation, and never deletes an existing
// pairing or custom unit. Unknown remote outcomes are inspected before writing.
func (a API) completeSSHEnrollment(c *gin.Context,target *sshTarget,journal registry.SSHEnrollmentTransaction,node registry.Node,cp string,ca *fleet.CertificateAuthority,endpoint fleet.AgentEndpoint,group,remark,stage,arch,version string){
	ctx,who:=c.Request.Context(),actor(c)
	advance:=func(from,to string)bool{
		if journal.Phase!=from{return false}
		if err:=a.Store.AdvanceSSHEnrollment(ctx,who,journal.ID,from,to);err!=nil{result(c,nil,err);return false}
		journal.Phase=to
		return true
	}
	switch journal.Phase{
	case "registered","certificate_ready","pairing_written","service_started":
	default:fail(c,409,"SSH_RESUME_CONFLICT");return
	}
	if node.State==registry.Pending{
		if journal.Phase!="registered"{fail(c,409,"SSH_RESUME_CONFLICT");return}
		if err:=a.Store.Approve(ctx,who,node.ID,node.CSRFingerprint);err!=nil{result(c,nil,err);return}
	}
	if group!=""||remark!=""{
		if err:=a.Store.UpdateMetadata(ctx,who,node.ID,registry.Metadata{DisplayName:node.Name,Group:group,Remark:remark});err!=nil{result(c,nil,err);return}
	}
	cred,err:=a.Store.GetCertificate(ctx,node.ID)
	if errors.Is(err,registry.ErrNotFound)&&journal.Phase=="registered"{
		if _,err=a.Store.IssueCertificate(ctx,who,node.ID,cp,ca,90*24*time.Hour);err!=nil{result(c,nil,err);return}
		cred,err=a.Store.GetCertificate(ctx,node.ID)
	}
	if err!=nil{result(c,nil,err);return}
	if err=a.Store.AuthorizeAgentPeer(ctx,node.ID,cred.Fingerprint);err!=nil{fail(c,409,"SSH_RESUME_CONFLICT");return}
	client,err:=a.PrepareClient(cp,node.ID,ca)
	if err!=nil{fail(c,503,"FLEET_CLIENT_UNAVAILABLE");return}
	caFP,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	p:=fleet.Pairing{ControlPlaneID:cp,NodeID:node.ID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(cred.Certificate),CoreCertificate:string(client),CAFingerprint:caFP}
	if _,err=p.Validate(caFP,time.Now());err!=nil{fail(c,409,"FLEET_CERTIFICATE_INVALID");return}
	if journal.Phase=="registered"&&!advance("registered","certificate_ready"){return}
	data,err:=json.Marshal(p)
	if err!=nil{fail(c,500,"FLEET_INTERNAL_ERROR");return}
	if err=ensureSSHAgentPairing(target,p,data);err!=nil{fail(c,409,"SSH_PAIRING_RECOVERY_CONFLICT");return}
	if journal.Phase=="certificate_ready"&&!advance("certificate_ready","pairing_written"){return}
	if err=ensureSSHAgentService(target);err!=nil{fail(c,502,"SSH_SERVICE_START_FAILED");return}
	if stage != "" {
		if err := provisionSSHUpdater(target, stage, arch, version); err != nil {
			fail(c, 502, "SSH_UPDATER_INSTALL_FAILED")
			return
		}
	}
	if journal.Phase=="pairing_written"&&!advance("pairing_written","service_started"){return}
	node,err=a.Store.Get(ctx,node.ID)
	if err!=nil{result(c,nil,err);return}
	m:=monitor.Monitor{Store:a.Store,LoadCA:a.LoadCA,LoadClient:a.LoadClient,OnHealthEvent:a.OnHealthEvent}
	probed:=false
	var latency int64
	for attempt:=0;attempt<2;attempt++{
		if h,e:=m.Probe(ctx,node);e==nil{probed=true;latency=h.LatencyMs;break}
		if ctx.Err()!=nil{break}
		if attempt==0{time.Sleep(1500*time.Millisecond)}
	}
	if probed&&!advance("service_started","confirmed"){return}
	if updated,e:=a.Store.Get(ctx,node.ID);e==nil{node=updated}
	ok(c,gin.H{"node":node,"probed":probed,"latencyMs":latency,"transactionId":journal.ID,"phase":journal.Phase,"updaterConfigured":stage!=""})
}

func ensureSSHAgentPairing(target *sshTarget,p fleet.Pairing,data []byte)error{
	const dir="/etc/1panel/fleet-agent"
	out,_,err:=runSSHCommand(target,"if test -L "+dir+"/agent-pairing.json; then exit 1; elif test -e "+dir+"/agent-pairing.json; then printf present; else printf absent; fi",nil)
	if err!=nil{return err}
	if out=="absent"{
		cmd:=fmt.Sprintf("umask 077 && /usr/local/sbin/fleet-agent -dir %s -ca-fingerprint %s install",dir,p.CAFingerprint)
		if _,_,err=runSSHCommand(target,cmd,bytes.NewReader(data));err!=nil{return err}
	}else if out!="present"{return errors.New("unknown pairing state")}
	out,_,err=runSSHCommand(target,"/usr/local/sbin/fleet-agent -dir "+dir+" check-pairing",nil)
	var check struct{NodeID string `json:"nodeId"`;Endpoint string `json:"endpoint"`;State string `json:"state"`}
	if err!=nil||json.Unmarshal([]byte(out),&check)!=nil||check.NodeID!=p.NodeID||check.Endpoint!=p.Endpoint||check.State!="valid"{return errors.New("pairing identity mismatch")}
	return nil
}

func ensureSSHAgentService(target *sshTarget)error{
	const path="/etc/systemd/system/fleet-agent.service"
	out,_,err:=runSSHCommand(target,"if test -L "+path+"; then exit 1; elif test -f "+path+"; then sha256sum "+path+"; elif test -e "+path+"; then exit 1; else printf absent; fi",nil)
	if err!=nil{return err}
	sum:=sha256.Sum256([]byte(fleetAgentServiceUnit))
	want:=hex.EncodeToString(sum[:])
	if out=="absent"{
		// Do not shadow an installed vendor/custom service or follow symlinks.
		cmd:="set -eC; state=$(systemctl show -p LoadState --value fleet-agent.service); test \"$state\" = not-found; umask 022; cat > "+path+"; chmod 0644 "+path
		if _,_,err=runSSHCommand(target,cmd,strings.NewReader(fleetAgentServiceUnit));err!=nil{return err}
	}else if fields:=strings.Fields(out);len(fields)!=2||fields[0]!=want||fields[1]!=path{return errors.New("custom service conflict")}
	_,_,err=runSSHCommand(target,"set -e; systemctl daemon-reload; test \"$(systemctl show -p FragmentPath --value fleet-agent.service)\" = "+path+"; systemctl enable --now fleet-agent.service; systemctl is-active --quiet fleet-agent.service",nil)
	return err
}
