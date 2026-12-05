package fleet

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
	"net/http/httptest"
)

func TestSignedAgentUpdateAtomicAndRejectsTampering(t *testing.T){
	pub,priv,err:=ed25519.GenerateKey(rand.Reader);if err!=nil{t.Fatal(err)}
	executable,err:=os.Executable();if err!=nil{t.Fatal(err)}
	artifact,err:=os.ReadFile(executable);if err!=nil{t.Fatal(err)}
	dir:=t.TempDir();target:=filepath.Join(dir,"fleet-agent")
	if err=os.WriteFile(target,[]byte("old-binary"),0700);err!=nil{t.Fatal(err)}
	digestBytes:=sha256.Sum256(artifact);digest:=hex.EncodeToString(digestBytes[:]);version:="v1.2.3-abcdef0"
	sig:=base64.StdEncoding.EncodeToString(ed25519.Sign(priv,UpdateManifest(version,digest)))
	restarted:=make(chan struct{},1)
	h:=NewAgentUpgradeHandler(target,pub,func(){restarted<-struct{}{}})
	bad:=httptest.NewRequest("POST",AgentUpgradePath,bytes.NewReader(artifact));bad.Header.Set("X-Fleet-Update-Version",version);bad.Header.Set("X-Fleet-Update-SHA256",digest);bad.Header.Set("X-Fleet-Update-Signature",base64.StdEncoding.EncodeToString(make([]byte,ed25519.SignatureSize)))
	bw:=httptest.NewRecorder();h.ServeHTTP(bw,bad)
	if bw.Code!=403{t.Fatalf("tampered signature status %d",bw.Code)}
	before,_:=os.ReadFile(target);if string(before)!="old-binary"{t.Fatal("rejected artifact replaced existing executable")}
	req:=httptest.NewRequest("POST",AgentUpgradePath,bytes.NewReader(artifact));req.Header.Set("X-Fleet-Update-Version",version);req.Header.Set("X-Fleet-Update-SHA256",digest);req.Header.Set("X-Fleet-Update-Signature",sig)
	w:=httptest.NewRecorder();h.ServeHTTP(w,req)
	if w.Code!=200{t.Fatalf("valid update status %d: %s",w.Code,w.Body.String())}
	after,err:=os.ReadFile(target);if err!=nil||!bytes.Equal(after,artifact){t.Fatal("atomic replacement did not install signed artifact")}
	previous,err:=os.ReadFile(target+".previous");if err!=nil||string(previous)!="old-binary"{t.Fatal("previous executable was not retained for rollback")}
	select{case <-restarted:case <-time.After(3*time.Second):t.Fatal("service restart callback not scheduled")}
}
func TestUpdateManifestBindsPlatformAndVersion(t *testing.T){
	pub,priv,err:=ed25519.GenerateKey(rand.Reader);if err!=nil{t.Fatal(err)}
	digest:=hex.EncodeToString(make([]byte,32));version:="abcdef0123456789"
	sig:=base64.StdEncoding.EncodeToString(ed25519.Sign(priv,UpdateManifest(version,digest)))
	if !VerifyUpdateSignature(pub,version,digest,sig){t.Fatal("valid signature rejected")}
	if VerifyUpdateSignature(pub,version+"-other",digest,sig){t.Fatal("version substitution accepted")}
	if VerifyUpdateSignature(pub,version,digest+"00",sig){t.Fatal("digest substitution accepted")}
}
 
func TestUpdateSignatureBindsTargetArchitecture(t *testing.T){
	pub,priv,err:=ed25519.GenerateKey(rand.Reader);if err!=nil{t.Fatal(err)}
	digest:=hex.EncodeToString(make([]byte,32));version:="abcdef0123456789"
	sig:=base64.StdEncoding.EncodeToString(ed25519.Sign(priv,UpdateManifestForPlatform(version,digest,"linux","arm64")))
	if !VerifyUpdateSignatureForPlatform(pub,version,digest,sig,"linux","arm64"){t.Fatal("valid arm64 signature rejected by cross-arch Core")}
	if VerifyUpdateSignatureForPlatform(pub,version,digest,sig,"linux","amd64"){t.Fatal("arm64 artifact signature accepted for amd64")}
}
