//go:build linux

package fleet

import(
 "context"
 "crypto/sha256"
 "encoding/hex"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "sort"
 "strings"

 "golang.org/x/sys/unix"
)

// StageUpdaterRelease extracts only the allowlisted executable and matching
// runner/helper generation, from a fully verified signed universal archive.
// It neither installs nor executes the extracted files.
func(c ReleaseCache) StageUpdaterRelease(ctx context.Context,id,arch,dest string)(ReleaseManifest,error){
 m,raw,archive,e:=c.OpenVerifiedBundle(ctx,id);if e!=nil{return m,e};defer archive.Close()
 if (arch!="amd64"&&arch!="arm64")||!filepath.IsAbs(dest)||filepath.Clean(dest)!=dest||checkCADirectory(filepath.Dir(dest))!=nil{return m,ErrReleaseInvalid}
 stage,e:=os.MkdirTemp(filepath.Dir(dest),".updater-stage-");if e!=nil{return m,e};defer os.RemoveAll(stage)
 names:=map[string]string{"fleet-updater-linux-"+arch:"fleet-updater","fleet-updater-runner.py":"fleet-updater-runner.py","native-upgrade-snapshot.py":"native-upgrade-snapshot.py","native-upgrade-transaction.py":"native-upgrade-transaction.py"}
 outputs:=map[string]io.Writer{};opened:=map[string]*os.File{};hashes:=map[string]interface{Sum([]byte)[]byte}{}
 defer func(){for _,f:=range opened{f.Close()}}()
 for name,target:=range names{
  f,e:=os.OpenFile(filepath.Join(stage,target),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return m,e}
  h:=sha256.New();opened[target]=f;hashes[target]=h;outputs[name]=io.MultiWriter(f,h)
 }
 items,e:=scanReleaseArchive(ctx,archive,outputs);if e!=nil||ValidateReleaseAgents(m,items)!=nil{return m,ErrReleaseInvalid}
 var lines []string
 for name,f:=range opened{
  st,e:=f.Stat();if e!=nil||st.Size()==0{return m,ErrReleaseInvalid}
  if e=f.Sync();e!=nil{return m,e};if e=f.Close();e!=nil{return m,e}
  lines=append(lines,fmt.Sprintf("%s  %s",hex.EncodeToString(hashes[name].Sum(nil)),name))
 }
 sort.Strings(lines)
 write:=func(name string,b []byte)error{
  f,e:=os.OpenFile(filepath.Join(stage,name),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return e}
  _,e=f.Write(b);if e==nil{e=f.Sync()};ce:=f.Close();if e!=nil{return e};return ce
 }
 if e=write("SHA256SUMS",[]byte(strings.Join(lines,"\n")+"\n"));e!=nil{return m,e}
 if e=write(ReleaseManifestName,raw);e!=nil{return m,e}
 if e=syncReleaseDir(stage);e!=nil{return m,e}
 if ctx.Err()!=nil{return m,ctx.Err()}
 if e=unix.Renameat2(unix.AT_FDCWD,stage,unix.AT_FDCWD,dest,unix.RENAME_NOREPLACE);e!=nil{return m,e}
 return m,syncReleaseDir(filepath.Dir(dest))
}
