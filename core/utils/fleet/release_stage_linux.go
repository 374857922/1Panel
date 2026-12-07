//go:build linux

package fleet

import(
 "bytes"
 "context"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "golang.org/x/sys/unix"
)

// StageNativeRelease creates a fresh private stage for the preinstalled,
// separately trusted native maintenance transaction. Never execute a script
// from an uploaded archive. Only known component bytes are extracted.
func(c ReleaseCache) StageNativeRelease(ctx context.Context,id,arch,dest string)(ReleaseManifest,error){
 m,raw,archive,e:=c.OpenVerifiedBundle(ctx,id);if e!=nil{return m,e};defer archive.Close()
 if arch!="amd64"&&arch!="arm64"{return m,fmt.Errorf("%w: unsupported native stage architecture",ErrReleaseInvalid)}
 if !filepath.IsAbs(dest)||filepath.Clean(dest)!=dest{return m,fmt.Errorf("%w: stage must be a clean absolute path",ErrReleaseInvalid)}
 if e=checkCADirectory(filepath.Dir(dest));e!=nil{return m,fmt.Errorf("%w: stage parent must exist, be owned by execution user, have mode 0700 and contain no symlinks: %v",ErrReleaseInvalid,e)}
 if _,e=os.Lstat(dest);!os.IsNotExist(e){return m,fmt.Errorf("%w: stage destination must not exist",ErrReleaseInvalid)}
 stage,e:=os.MkdirTemp(filepath.Dir(dest),".native-stage-");if e!=nil{return m,e};defer os.RemoveAll(stage)
 names:=[]string{"1panel-core","1panel-agent","fleet-agent","fleet-ca"}
 writers:=map[string]io.Writer{}
 var info bytes.Buffer
 writers["BUILD-INFO"]=&info
 var opened []*os.File
 defer func(){for _,f:=range opened{f.Close()}}()
 for _,name:=range names{
  f,e:=os.OpenFile(filepath.Join(stage,name),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return m,e}
  opened=append(opened,f);writers[name+"-linux-"+arch]=f
 }
 items,e:=scanReleaseArchive(ctx,archive,writers)
 if e!=nil{return m,fmt.Errorf("%w: native archive scan failed",ErrReleaseInvalid)}
 if ValidateReleaseAgents(m,items)!=nil{return m,fmt.Errorf("%w: archive agent signature validation failed",ErrReleaseInvalid)}
 meta:=map[string]string{}
 for _,line:=range strings.Split(strings.TrimSpace(info.String()),"\n"){
  k,value,ok:=strings.Cut(line,"=");if !ok||meta[k]!=""{return m,ErrReleaseInvalid};meta[k]=value
 }
 kvm:=meta["kvm_"+arch+"_sha256"]
 if meta["revision"]!=m.Revision||meta["platform"]!="linux/all (amd64+arm64)"||!validLeaseHex(kvm){return m,fmt.Errorf("%w: BUILD-INFO revision, platform or KVM checksum mismatch",ErrReleaseInvalid)}
 var sums strings.Builder
 for _,name:=range names{
  found:=false
  for _,b:=range items{if b.Name==name+"-linux-"+arch{fmt.Fprintf(&sums,"%s  %s\n",b.SHA256,name);found=true;break}}
  if !found{return m,ErrReleaseInvalid}
 }
 for _,f:=range opened{if e=f.Sync();e!=nil{return m,e};if e=f.Close();e!=nil{return m,e}}
 write:=func(name string,data []byte)error{
  f,e:=os.OpenFile(filepath.Join(stage,name),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return e}
  _,e=f.Write(data);if e==nil{e=f.Sync()};ce:=f.Close();if e!=nil{return e};return ce
 }
 if e=write("SHA256SUMS",[]byte(sums.String()));e!=nil{return m,e}
 if e=write("BUILD-INFO",[]byte(fmt.Sprintf("revision=%s\nplatform=linux/%s\nkvm_sha256=%s\n",m.Revision,arch,kvm)));e!=nil{return m,e}
 if e=write(ReleaseManifestName,raw);e!=nil{return m,e}
 if e=syncReleaseDir(stage);e!=nil{return m,e}
 if ctx.Err()!=nil{return m,ctx.Err()}
 // A trusted 0700 parent is required; refuse a pre-existing destination.
 if _,e=os.Lstat(dest);!os.IsNotExist(e){return m,ErrReleaseInvalid}
 if e=unix.Renameat2(unix.AT_FDCWD,stage,unix.AT_FDCWD,dest,unix.RENAME_NOREPLACE);e!=nil{return m,e}
 return m,syncReleaseDir(filepath.Dir(dest))
}
