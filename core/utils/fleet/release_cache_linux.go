//go:build linux

package fleet

import(
 "context"
 "crypto/ed25519"
 "crypto/sha256"
 "encoding/hex"
 "io"
 "os"
 "path/filepath"
 "sync"
 "syscall"
)

const maxCachedReleases=8
var releaseCacheMu sync.Mutex
type ReleaseCache struct{Dir string;PublicKey ed25519.PublicKey}
func(c ReleaseCache) check()error{
 if len(c.PublicKey)!=ed25519.PublicKeySize{return ErrReleaseInvalid}
 return checkCADirectory(c.Dir)
}
func openReleaseFile(path string,max int64)(*os.File,error){
 fd,e:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK,0);if e!=nil{return nil,e}
 f:=os.NewFile(uintptr(fd),path)
 st,e:=f.Stat()
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()!=0600||!ownedByProcess(st)||st.Size()<=0||st.Size()>max{f.Close();return nil,ErrReleaseInvalid}
 return f,nil
}
func syncReleaseDir(dir string)error{f,e:=os.Open(dir);if e!=nil{return e};defer f.Close();return f.Sync()}
func(c ReleaseCache) manifest(id string)(ReleaseManifest,error){
 var m ReleaseManifest
 if !validLeaseHex(id)||c.check()!=nil{return m,ErrReleaseInvalid}
 dir:=filepath.Join(c.Dir,id)
 if e:=checkCADirectory(dir);e!=nil{return m,e}
 f,e:=openReleaseFile(filepath.Join(dir,ReleaseManifestName),MaxReleaseManifest);if e!=nil{return m,e};defer f.Close()
 raw,e:=io.ReadAll(io.LimitReader(f,MaxReleaseManifest+1));if e!=nil{return m,e}
 m,e=VerifyReleaseManifest(raw,c.PublicKey);if e!=nil||m.SHA256!=id{return ReleaseManifest{},ErrReleaseInvalid}
 return m,nil
}
func(c ReleaseCache) List()([]ReleaseManifest,error){
 if e:=c.check();e!=nil{return nil,e}
 entries,e:=os.ReadDir(c.Dir);if e!=nil{return nil,e}
 out:=make([]ReleaseManifest,0)
 for _,entry:=range entries{
  if !validLeaseHex(entry.Name()){continue}
  if len(out)>=maxCachedReleases{return nil,ErrReleaseInvalid}
  m,e:=c.manifest(entry.Name());if e!=nil{return nil,e}
  out=append(out,m)
 }
 return out,nil
}
func(c ReleaseCache) Import(ctx context.Context,raw []byte,input io.Reader)(ReleaseManifest,error){
 m,e:=VerifyReleaseManifest(raw,c.PublicKey);if e!=nil{return m,e}
 if e=c.check();e!=nil{return m,e}
 releaseCacheMu.Lock();defer releaseCacheMu.Unlock()
 // Core, Fleet Agent and the independent Updater can be separate processes.
 // Keep cache admission atomic across all of them; fail promptly if busy.
 lock,e:=os.Open(c.Dir);if e!=nil{return m,e};defer lock.Close()
 if e=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{return m,e}
 if ctx.Err()!=nil{return m,ctx.Err()}
 if e=c.checkRetiredRelease(m);e!=nil{return m,e}
 list,e:=c.List();if e!=nil{return m,e}
 for _,old:=range list{
  if old.SHA256==m.SHA256{
   if old.Version!=m.Version||old.Revision!=m.Revision{return m,ErrReleaseInvalid}
   _,_,f,e:=c.OpenVerifiedBundle(ctx,old.SHA256)
   if e!=nil{return m,e};f.Close()
   return old,nil
  }
  // Never let a new archive silently replace a previously seen version.
  if old.Version==m.Version{return m,ErrReleaseInvalid}
 }
 if len(list)>=maxCachedReleases{return m,ErrReleaseInvalid}
 stage,e:=os.MkdirTemp(c.Dir,".release-import-");if e!=nil{return m,e};defer os.RemoveAll(stage)
 file,e:=os.OpenFile(filepath.Join(stage,m.Archive),os.O_CREATE|os.O_EXCL|os.O_RDWR,0600);if e!=nil{return m,e}
 defer file.Close()
 hash:=sha256.New()
 n,e:=io.Copy(io.MultiWriter(file,hash),io.LimitReader(releaseContextReader{ctx,input},m.Size+1))
 if e!=nil||n!=m.Size||hex.EncodeToString(hash.Sum(nil))!=m.SHA256{return m,ErrReleaseInvalid}
 if _,e=file.Seek(0,io.SeekStart);e!=nil{return m,e}
 items,e:=ScanReleaseArchive(ctx,file,"",nil);if e!=nil||ValidateReleaseAgents(m,items)!=nil{return m,ErrReleaseInvalid}
 if e=file.Sync();e!=nil{return m,e}
 if e=file.Close();e!=nil{return m,e}
 f,e:=os.OpenFile(filepath.Join(stage,ReleaseManifestName),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return m,e}
 _,e=f.Write(raw);if e==nil{e=f.Sync()};ce:=f.Close();if e!=nil{return m,e};if ce!=nil{return m,ce}
 if e=syncReleaseDir(stage);e!=nil{return m,e}
 dest:=filepath.Join(c.Dir,m.SHA256)
 if _,e=os.Lstat(dest);!os.IsNotExist(e){return m,ErrReleaseInvalid}
 if ctx.Err()!=nil{return m,ctx.Err()}
 if e=os.Rename(stage,dest);e!=nil{return m,e}
 return m,syncReleaseDir(c.Dir)
}
// StageAgent never trusts a file name or digest supplied by the HTTP caller.
// Revalidate the stored signed manifest and the selected bytes before use.
func(c ReleaseCache) StageAgent(ctx context.Context,id,arch string)(ReleaseManifest,ReleaseAgentArtifact,string,error){
 m,_,f,e:=c.OpenVerifiedBundle(ctx,id);if e!=nil{return m,ReleaseAgentArtifact{},"",e};defer f.Close()
 a,e:=m.Agent(arch);if e!=nil{return m,a,"",e}
 tmp,e:=os.CreateTemp(c.Dir,".release-agent-");if e!=nil{return m,a,"",e}
 name:=tmp.Name();success:=false
 defer func(){tmp.Close();if !success{os.Remove(name)}}()
 items,e:=ScanReleaseArchive(ctx,f,"fleet-agent-linux-"+arch,tmp)
 if e!=nil||ValidateReleaseAgents(m,items)!=nil{return m,a,"",ErrReleaseInvalid}
 if e=tmp.Sync();e!=nil{return m,a,"",e}
 if e=tmp.Close();e!=nil{return m,a,"",e}
 actual,e:=AgentArtifactArchitecture(name);if e!=nil||actual!=arch{return m,a,"",ErrReleaseInvalid}
 success=true;return m,a,name,nil
}


// OpenVerifiedBundle checks the protected archive against the independently
// authenticated full digest, not just the selected Agent binary. It returns
// the exact verified manifest and a seeked descriptor, not an external path.
func(c ReleaseCache) OpenVerifiedBundle(ctx context.Context,id string)(ReleaseManifest,[]byte,*os.File,error){
 m,e:=c.manifest(id);if e!=nil{return m,nil,nil,e}
 dir:=filepath.Join(c.Dir,id)
 mf,e:=openReleaseFile(filepath.Join(dir,ReleaseManifestName),MaxReleaseManifest);if e!=nil{return m,nil,nil,e}
 raw,e:=io.ReadAll(io.LimitReader(mf,MaxReleaseManifest+1));mf.Close()
 if e!=nil{return m,nil,nil,e}
 again,e:=VerifyReleaseManifest(raw,c.PublicKey)
 if e!=nil||again.SHA256!=id||again.Version!=m.Version||again.Revision!=m.Revision{return m,nil,nil,ErrReleaseInvalid}
 f,e:=openReleaseFile(filepath.Join(dir,m.Archive),MaxReleaseArchive);if e!=nil{return m,nil,nil,e}
 h:=sha256.New()
 n,e:=io.Copy(h,io.LimitReader(releaseContextReader{ctx,f},m.Size+1))
 if e!=nil||n!=m.Size||hex.EncodeToString(h.Sum(nil))!=m.SHA256{f.Close();return m,nil,nil,ErrReleaseInvalid}
 if _,e=f.Seek(0,io.SeekStart);e!=nil{f.Close();return m,nil,nil,e}
 return m,raw,f,nil
}
