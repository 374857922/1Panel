//go:build linux

package fleet

import (
 "archive/tar"
 "bytes"
 "compress/gzip"
 "context"
 "crypto/ed25519"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
 "encoding/binary"
 "encoding/hex"
 "fmt"
 "net/http"
 "mime/multipart"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func fixtureUniversalRelease(t *testing.T,extra string)([]byte,[]byte,ReleaseManifest,ed25519.PublicKey){
 t.Helper()
 return fixturePaddedRelease(t,extra,0)
}
func fixturePaddedRelease(t *testing.T,extra string,padding int)([]byte,[]byte,ReleaseManifest,ed25519.PublicKey){
 t.Helper()
 pub,key,e:=ed25519.GenerateKey(rand.Reader);if e!=nil{t.Fatal(e)}
 revision:=strings.Repeat("a",40)
 var buf bytes.Buffer
 z:=gzip.NewWriter(&buf);tw:=tar.NewWriter(z)
 write:=func(name string,raw []byte){
  t.Helper()
  if e:=tw.WriteHeader(&tar.Header{Name:"./"+name,Mode:0600,Size:int64(len(raw)),Typeflag:tar.TypeReg});e!=nil{t.Fatal(e)}
  if _,e:=tw.Write(raw);e!=nil{t.Fatal(e)}
 }
 m:=ReleaseManifest{Schema:1,Repository:ReleaseRepository,Version:"v0.1.0-fleet-beta.3",Revision:revision,Channel:"beta",CreatedAt:time.Now().UTC(),Archive:"1panel-fleet-linux-all-"+revision+".tar.gz"}
 for _,arch:=range []string{"amd64","arm64"}{
  for _,component:=range []string{"1panel-core","1panel-agent","fleet-agent","fleet-ca","fleet-updater"}{
   // Minimal valid ELF64 executable header for architecture checks. These
   // fixtures are never executed, and do not stand in for real build tests.
   h:=make([]byte,64);copy(h,[]byte{0x7f,'E','L','F',2,1,1})
   binary.LittleEndian.PutUint16(h[16:],2)
   machine:=uint16(62);if arch=="arm64"{machine=183}
   binary.LittleEndian.PutUint16(h[18:],machine)
   binary.LittleEndian.PutUint32(h[20:],1)
   binary.LittleEndian.PutUint16(h[52:],64)
   binary.LittleEndian.PutUint16(h[54:],56)
   binary.LittleEndian.PutUint16(h[58:],64)
   raw:=append(h,[]byte(component+arch)...)
   write(component+"-linux-"+arch,raw)
   if component=="fleet-agent"{
    sum:=sha256.Sum256(raw);digest:=hex.EncodeToString(sum[:])
    sig:=ed25519.Sign(key,UpdateManifestForPlatform(revision,digest,"linux",arch))
    m.Agents=append(m.Agents,ReleaseAgentArtifact{Arch:arch,SHA256:digest,Size:int64(len(raw)),Signature:base64.StdEncoding.EncodeToString(sig)})
   }
  }
 }
 write("BUILD-INFO",[]byte(fmt.Sprintf("revision=%s\nplatform=linux/all (amd64+arm64)\nkvm_amd64_sha256=%s\nkvm_arm64_sha256=%s\n",revision,strings.Repeat("b",64),strings.Repeat("c",64))))
 write("SHA256SUMS",[]byte("test fixture; archive digest is independently signed"))
 for _,name:=range []string{"install-updater.py","fleet-updater-runner.py","native-upgrade-snapshot.py","native-upgrade-transaction.py","fleet-updater.service","fleet-updater.timer"}{write(name,[]byte(name+"\n"))}
 write("README.md",[]byte("test-only"))
 if extra!=""{write(extra,[]byte("unsafe fixture"))}
 if padding>0{p:=make([]byte,padding);if _,e=rand.Read(p);e!=nil{t.Fatal(e)};write("padding.py",p)}
 if e=tw.Close();e!=nil{t.Fatal(e)};if e=z.Close();e!=nil{t.Fatal(e)}
 archive:=buf.Bytes();sum:=sha256.Sum256(archive);m.SHA256=hex.EncodeToString(sum[:]);m.Size=int64(len(archive))
 signed,e:=SignReleaseManifest(m,key);if e!=nil{t.Fatal(e)}
 return signed,archive,m,pub
}
func releaseTestDirectory(t *testing.T)string{
 t.Helper();p:=t.TempDir();if e:=os.Chmod(p,0700);e!=nil{t.Fatal(e)};return p
}
func TestReleaseCacheAndNativeStage(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 ctx:=context.Background()
 broken:=append([]byte(nil),archive...);broken[len(broken)/2]^=1
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(broken));e==nil{t.Fatal("tampered archive accepted")}
 if rows,e:=cache.List();e!=nil||len(rows)!=0{t.Fatal("failed import published cache",e)}
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 cache=ReleaseCache{Dir:cache.Dir,PublicKey:pub}
 if rows,e:=cache.List();e!=nil||len(rows)!=1||rows[0].SHA256!=m.SHA256{t.Fatal("cache not durable",e)}
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal("idempotent import",e)}
 for _,arch:=range []string{"amd64","arm64"}{
  _,agent,path,e:=cache.StageAgent(ctx,m.SHA256,arch);if e!=nil{t.Fatal("agent stage",e)}
  if agent.Arch!=arch{t.Fatal("wrong agent stage")}
  os.Remove(path)
  stage:=filepath.Join(releaseTestDirectory(t),"stage")
  if _,e=cache.StageNativeRelease(ctx,m.SHA256,arch,stage);e!=nil{t.Fatal("native stage",e)}
  for _,name:=range []string{"1panel-core","1panel-agent","fleet-agent","fleet-ca"}{
   actual,e:=AgentArtifactArchitecture(filepath.Join(stage,name));if e!=nil||actual!=arch{t.Fatal("wrong staged native architecture",name,actual,e)}
  }
  if _,e=cache.StageNativeRelease(ctx,m.SHA256,arch,stage);e==nil||!strings.Contains(e.Error(),"destination must not exist"){t.Fatal("existing stage must be rejected with diagnostic",e)}
  unsafeParent:=filepath.Join(releaseTestDirectory(t),"public")
  if e=os.Mkdir(unsafeParent,0755);e!=nil{t.Fatal(e)}
  if _,e=cache.StageNativeRelease(ctx,m.SHA256,arch,filepath.Join(unsafeParent,"stage"));e==nil||!strings.Contains(e.Error(),"mode 0700"){t.Fatal("insecure stage parent must be rejected with diagnostic",e)}
  if _,e=os.Stat(filepath.Join(stage,"README.md"));!os.IsNotExist(e){t.Fatal("unneeded archive file extracted",e)}
 }
 file:=filepath.Join(cache.Dir,m.SHA256,m.Archive)
 if e:=os.WriteFile(file,broken,0600);e!=nil{t.Fatal(e)}
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(archive));e==nil{t.Fatal("corrupt cached archive accepted as valid retry")}
 if _,_,f,e:=cache.OpenVerifiedBundle(ctx,m.SHA256);e==nil{f.Close();t.Fatal("corrupt archive opened")}
}
func TestStageEnrollmentReleaseSelectsArchitecture(t *testing.T) {
	raw, archive, manifest, pub := fixtureUniversalRelease(t, "")
	cache := ReleaseCache{Dir: releaseTestDirectory(t), PublicKey: pub}
	ctx := context.Background()
	if _, err := cache.Import(ctx, raw, bytes.NewReader(archive)); err != nil { t.Fatal(err) }
	for _, arch := range []string{"amd64", "arm64"} {
		dir := releaseTestDirectory(t)
		if _, err := cache.StageEnrollmentRelease(ctx, manifest.SHA256, arch, dir); err != nil { t.Fatal(err) }
		sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
		if err != nil { t.Fatal(err) }
		for _, component := range []string{"1panel-agent", "fleet-agent", "fleet-updater"} {
			name := component + "-linux-" + arch
			path := filepath.Join(dir, name)
			actual, err := AgentArtifactArchitecture(path)
			if err != nil || actual != arch { t.Fatalf("%s: got %s: %v", name, actual, err) }
			data, err := os.ReadFile(path)
			if err != nil { t.Fatal(err) }
			if !strings.Contains(string(sums), fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)) { t.Fatal("incorrect staged component checksum", name) }
		}
		if _, err := os.Stat(filepath.Join(dir, "1panel-core-linux-"+arch)); !os.IsNotExist(err) { t.Fatal("staged unexpected Core binary", err) }
	}
}

func TestReleaseRejectUnsafeEntries(t *testing.T){
 for _,name:=range []string{"../escape","fleet-agent-linux-amd64","subdir/escape"}{
  raw,archive,_,pub:=fixtureUniversalRelease(t,name)
  cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
  if _,e:=cache.Import(context.Background(),raw,bytes.NewReader(archive));e==nil{t.Fatal("unsafe archive accepted",name)}
 }
}
func TestReleaseMultipartImport(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 var b bytes.Buffer
 // Exercise the real streaming multipart import with a controlled HTTP
 // recorder; transport authorization is tested separately by the existing
 // GuardAgentRequests mTLS tests.
 importWriter:=func()(*http.Request,error){
  return releaseTestMultipart(&b,raw,archive,m.Archive)
 }
 req,e:=importWriter();if e!=nil{t.Fatal(e)}
 got,e:=ImportReleaseRequest(httptest.NewRecorder(),req,cache)
 if e!=nil||got.SHA256!=m.SHA256{t.Fatal("streaming multipart import",e)}
}

func releaseTestMultipart(b *bytes.Buffer,raw,archive []byte,name string)(*http.Request,error){
 w:=multipart.NewWriter(b)
 part,e:=w.CreateFormFile("manifest",ReleaseManifestName);if e!=nil{return nil,e}
 if _,e=part.Write(raw);e!=nil{return nil,e}
 part,e=w.CreateFormFile("archive",name);if e!=nil{return nil,e}
 if _,e=part.Write(archive);e!=nil{return nil,e}
 if e=w.Close();e!=nil{return nil,e}
 req:=httptest.NewRequest(http.MethodPost,ReleaseImportPath,b)
 req.Header.Set("Content-Type",w.FormDataContentType());return req,nil
}
