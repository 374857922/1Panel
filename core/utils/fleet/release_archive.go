package fleet

import(
 "archive/tar"
 "compress/gzip"
 "context"
 "crypto/sha256"
 "encoding/binary"
 "encoding/hex"
 "io"
 "regexp"
 "strings"
)

var releaseEntryName=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,100}$")
type ReleaseBinary struct{Arch,Name,SHA256 string;Size int64}
type releaseContextReader struct{ctx context.Context;r io.Reader}
func(r releaseContextReader)Read(p []byte)(int,error){if e:=r.ctx.Err();e!=nil{return 0,e};return r.r.Read(p)}

// Scan the signed universal bundle without extracting archive-controlled paths.
// Every expected ELF must be present; only an explicitly selected Fleet Agent
// may be streamed to a caller-owned staging file.
func ScanReleaseArchive(ctx context.Context,input io.Reader,selected string,output io.Writer)([]ReleaseBinary,error){
 outputs:=map[string]io.Writer{}
 if selected!=""&&output!=nil{outputs[selected]=output}
 items,e:=scanReleaseArchive(ctx,input,outputs)
 if e!=nil{return nil,e}
 if selected!=""{found:=false;for _,b:=range items{if b.Name==selected{found=true}};if !found{return nil,ErrReleaseInvalid}}
 return items,nil
}
func scanReleaseArchive(ctx context.Context,input io.Reader,outputs map[string]io.Writer)([]ReleaseBinary,error){
 z,e:=gzip.NewReader(releaseContextReader{ctx,input});if e!=nil{return nil,e};defer z.Close()
 tr:=tar.NewReader(io.LimitReader(z,(1<<30)+1))
 seen:=map[string]bool{}
 expected:=map[string]string{}
 for _,arch:=range []string{"amd64","arm64"}{for _,name:=range []string{"1panel-core","1panel-agent","fleet-agent","fleet-ca"}{expected[name+"-linux-"+arch]=arch}}
 var items []ReleaseBinary
 var total int64
 for count:=0;;count++{
  h,e:=tr.Next();if e==io.EOF{break};if e!=nil{return nil,e}
  if count>=128{return nil,ErrReleaseInvalid}
  if h.Typeflag==tar.TypeDir&&(h.Name=="."||h.Name=="./"){continue}
  name:=strings.TrimPrefix(h.Name,"./")
  if !releaseEntryName.MatchString(name)||seen[name]||(h.Typeflag!=tar.TypeReg&&h.Typeflag!=tar.TypeRegA)||h.Size<0||h.Size>256<<20{return nil,ErrReleaseInvalid}
  seen[name]=true;total+=h.Size;if total>1<<30{return nil,ErrReleaseInvalid}
  arch,ok:=expected[name]
  if name=="fleet-updater-linux-amd64"||name=="fleet-release-linux-amd64"{arch,ok="amd64",true};if name=="fleet-updater-linux-arm64"||name=="fleet-release-linux-arm64"{arch,ok="arm64",true}
  if !ok{
   if h.Size>4<<20||!(name=="BUILD-INFO"||name=="README.md"||name=="BETA3_INSTALL.md"||name=="SHA256SUMS"||strings.HasSuffix(name,".sh")||strings.HasSuffix(name,".service")||strings.HasSuffix(name,".conf")||strings.HasSuffix(name,".timer")||strings.HasSuffix(name,".py")){return nil,ErrReleaseInvalid}
   w:=io.Writer(io.Discard);if out:=outputs[name];out!=nil{w=out}
   if _,e=io.Copy(w,tr);e!=nil{return nil,e};continue
  }
  var hdr [20]byte
  if _,e=io.ReadFull(tr,hdr[:]);e!=nil{return nil,e}
  machine:=uint16(62);if arch=="arm64"{machine=183}
  if string(hdr[:4])!="\x7fELF"||hdr[4]!=2||hdr[5]!=1||binary.LittleEndian.Uint16(hdr[18:])!=machine{return nil,ErrReleaseInvalid}
  hash:=sha256.New();var w io.Writer=hash
  if out:=outputs[name];out!=nil{w=io.MultiWriter(hash,out)}
  if _,e=w.Write(hdr[:]);e!=nil{return nil,e}
  n,e:=io.Copy(w,tr);if e!=nil||n+20!=h.Size{return nil,ErrReleaseInvalid}
  items=append(items,ReleaseBinary{Arch:arch,Name:name,SHA256:hex.EncodeToString(hash.Sum(nil)),Size:h.Size})
 }
 for name:=range expected{if !seen[name]{return nil,ErrReleaseInvalid}}
 if seen["fleet-release-linux-amd64"]!=seen["fleet-release-linux-arm64"]||seen["fleet-updater-linux-amd64"]!=seen["fleet-updater-linux-arm64"]||!seen["BUILD-INFO"]||!seen["SHA256SUMS"]||!seen["README.md"]{return nil,ErrReleaseInvalid}
 for name:=range outputs{if !seen[name]{return nil,ErrReleaseInvalid}}
 return items,nil
}
func ValidateReleaseAgents(m ReleaseManifest,items []ReleaseBinary)error{
 for _,a:=range m.Agents{
  ok:=false
  for _,b:=range items{if b.Name=="fleet-agent-linux-"+a.Arch&&b.SHA256==a.SHA256&&b.Size==a.Size{ok=true}}
  if !ok{return ErrReleaseInvalid}
 }
 return nil
}
