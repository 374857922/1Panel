package fleet

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"debug/elf"
)

const MaxAgentUpdateSize int64 = 200 << 20

func UpdateManifest(version,digest string)[]byte{return UpdateManifestForPlatform(version,digest,runtime.GOOS,runtime.GOARCH)}
func UpdateManifestForPlatform(version,digest,goos,arch string)[]byte{return []byte("1panel-fleet-agent\n"+version+"\n"+digest+"\n"+goos+"/"+arch+"\n")}
func ParseUpdatePublicKey(encoded string)(ed25519.PublicKey,error){
	b,err:=base64.StdEncoding.DecodeString(strings.TrimSpace(encoded));if err!=nil{b,err=base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))}
	if err!=nil||len(b)!=ed25519.PublicKeySize{return nil,ErrPeerDenied};return ed25519.PublicKey(b),nil
}
func LoadUpdatePublicKey(file string)(ed25519.PublicKey,error){
	if !filepath.IsAbs(file){return nil,ErrPeerDenied}
	st,err:=os.Lstat(file);if err!=nil||!st.Mode().IsRegular()||st.Mode()&os.ModeSymlink!=0||st.Mode().Perm()&0022!=0{return nil,ErrPeerDenied}
	b,err:=os.ReadFile(file);if err!=nil{return nil,err}
	if len(b)==ed25519.PublicKeySize{return ed25519.PublicKey(b),nil}
	return ParseUpdatePublicKey(string(b))
}
func VerifyUpdateSignature(pub ed25519.PublicKey,version,digest,signature string)bool{return VerifyUpdateSignatureForPlatform(pub,version,digest,signature,runtime.GOOS,runtime.GOARCH)}
func VerifyUpdateSignatureForPlatform(pub ed25519.PublicKey,version,digest,signature,goos,arch string)bool{
	if len(pub)!=ed25519.PublicKeySize||!validUpdateVersion(version)||len(digest)!=64||goos!="linux"||(arch!="amd64"&&arch!="arm64"){return false}
	if _,err:=hex.DecodeString(digest);err!=nil{return false}
	sig,err:=base64.StdEncoding.DecodeString(signature);if err!=nil{sig,err=base64.RawStdEncoding.DecodeString(signature)}
	return err==nil&&len(sig)==ed25519.SignatureSize&&ed25519.Verify(pub,UpdateManifestForPlatform(version,strings.ToLower(digest),goos,arch),sig)
}
func validUpdateVersion(v string)bool{
	if len(v)<7||len(v)>64{return false}
	for _,r:=range v{if !(r>='a'&&r<='z'||r>='A'&&r<='Z'||r>='0'&&r<='9'||r=='.'||r=='_'||r=='+'||r=='-'){return false}}
	return true
}
type AgentUpgradeHandler struct{binaryPath string;publicKey ed25519.PublicKey;restart func();mu sync.Mutex}
func NewAgentUpgradeHandler(binaryPath string,pub ed25519.PublicKey,restart func())http.Handler{
	h:=&AgentUpgradeHandler{binaryPath:binaryPath,publicKey:append(ed25519.PublicKey(nil),pub...),restart:restart}
	return http.HandlerFunc(h.serve)
}
func(h *AgentUpgradeHandler)serve(w http.ResponseWriter,r *http.Request){
	w.Header().Set("Cache-Control","no-store")
	if r.Method!=http.MethodPost||r.URL.Path!=AgentUpgradePath||r.URL.RawPath!=""||r.URL.RawQuery!=""||r.ContentLength<=0||r.ContentLength>MaxAgentUpdateSize||len(r.TransferEncoding)!=0||r.Header.Get("Content-Encoding")!=""{
		http.Error(w,"invalid signed update request",http.StatusBadRequest);return
	}
	version:=r.Header.Get("X-Fleet-Update-Version");digest:=strings.ToLower(r.Header.Get("X-Fleet-Update-SHA256"));signature:=r.Header.Get("X-Fleet-Update-Signature")
	if !VerifyUpdateSignature(h.publicKey,version,digest,signature)||!filepath.IsAbs(h.binaryPath){http.Error(w,"signed update rejected",http.StatusForbidden);return}
	h.mu.Lock();defer h.mu.Unlock()
	parent:=filepath.Dir(h.binaryPath)
	dir,err:=os.Lstat(parent);if err!=nil||!dir.IsDir()||dir.Mode()&os.ModeSymlink!=0||dir.Mode().Perm()&0022!=0{http.Error(w,"update destination denied",403);return}
	current,err:=os.Lstat(h.binaryPath);if err!=nil||!current.Mode().IsRegular()||current.Mode()&os.ModeSymlink!=0{http.Error(w,"update target unavailable",409);return}
	tmp,err:=os.CreateTemp(parent,".fleet-agent-update-*");if err!=nil{http.Error(w,"update staging unavailable",500);return}
	tmpName:=tmp.Name();defer os.Remove(tmpName)
	if err=tmp.Chmod(0755);err!=nil{tmp.Close();http.Error(w,"update staging failed",500);return}
	hash:=sha256.New();n,copyErr:=io.Copy(io.MultiWriter(tmp,hash),io.LimitReader(r.Body,MaxAgentUpdateSize+1))
	if copyErr!=nil||n!=r.ContentLength||n>MaxAgentUpdateSize||hex.EncodeToString(hash.Sum(nil))!=digest{tmp.Close();http.Error(w,"update digest mismatch",400);return}
	if err=tmp.Sync();err!=nil{tmp.Close();http.Error(w,"update staging sync failed",500);return}
	if err=tmp.Close();err!=nil{http.Error(w,"update staging close failed",500);return}
	if err=validateFleetELF(tmpName);err!=nil{http.Error(w,"update binary architecture rejected",400);return}
	// Preserve the last known executable for an explicit operator rollback.
	backupPath:=h.binaryPath+".previous"
	if previous,statErr:=os.Lstat(backupPath);statErr==nil&&(!previous.Mode().IsRegular()||previous.Mode()&os.ModeSymlink!=0){http.Error(w,"previous binary path denied",403);return}
	old,err:=os.Open(h.binaryPath);if err!=nil{http.Error(w,"previous binary unavailable",500);return}
	backup,err:=os.CreateTemp(parent,".fleet-agent-previous-*");if err!=nil{old.Close();http.Error(w,"rollback staging unavailable",500);return}
	backupName:=backup.Name();defer os.Remove(backupName)
	_,copyErr=io.Copy(backup,old);old.Close()
	if copyErr!=nil{_ = backup.Close();http.Error(w,"rollback staging failed",500);return}
	if err=backup.Chmod(0755);err!=nil{_ = backup.Close();http.Error(w,"rollback staging failed",500);return}
	if err=backup.Sync();err!=nil{_ = backup.Close();http.Error(w,"rollback staging failed",500);return}
	if err=backup.Close();err!=nil{http.Error(w,"rollback staging failed",500);return}
	if err=os.Rename(backupName,backupPath);err!=nil{http.Error(w,"rollback backup failed",500);return}
	if err=os.Rename(tmpName,h.binaryPath);err!=nil{http.Error(w,"atomic update failed; previous binary preserved",500);return}
	if d,e:=os.Open(parent);e==nil{_ = d.Sync();_ = d.Close()}
	w.Header().Set("Content-Type","application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code":200,"data":map[string]string{"version":version}})
	if f,ok:=w.(http.Flusher);ok{f.Flush()}
	restart:=h.restart
	if restart!=nil{time.AfterFunc(time.Second,restart)}
}
func AgentArtifactArchitecture(file string)(string,error){
	f,err:=elf.Open(file);if err!=nil{return "",err};defer f.Close()
	if f.Class!=elf.ELFCLASS64{return "",errors.New("Fleet Agent must be a 64-bit ELF")}
	switch f.Machine{case elf.EM_X86_64:return "amd64",nil;case elf.EM_AARCH64:return "arm64",nil;default:return "",fmt.Errorf("unsupported ELF machine: %s",f.Machine)}
}
func validateFleetELF(file string)error{
	arch,err:=AgentArtifactArchitecture(file);if err!=nil{return err}
	if arch!=runtime.GOARCH{return errors.New("wrong Fleet Agent architecture")}
	return nil
}
