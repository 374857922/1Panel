//go:build linux

package fleet

import (
 "bytes"
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "syscall"
 "time"
)

const ReleaseResumePath="/fleet/v1/releases/resume"
const ReleaseChunkSize int64=1<<20
const maxPartialReleases=2

type ReleaseTransferStatus struct{
 Digest string `json:"digest"`
 Size int64 `json:"size"`
 Offset int64 `json:"offset"`
 Complete bool `json:"complete"`
}
type releasePartial struct{Manifest []byte}
func(c ReleaseCache) partialDir(id string)string{return filepath.Join(c.Dir,".resume-"+id)}
func releaseLock(dir string)(*os.File,error){
 if e:=checkCADirectory(dir);e!=nil{return nil,e}
 f,e:=os.Open(dir);if e!=nil{return nil,e}
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{f.Close();return nil,e}
 return f,nil
}
func(c ReleaseCache) BeginResume(ctx context.Context,raw []byte)(ReleaseTransferStatus,error){
 m,e:=VerifyReleaseManifest(raw,c.PublicKey);if e!=nil{return ReleaseTransferStatus{},e}
 if e=c.check();e!=nil{return ReleaseTransferStatus{},e}
 if old,_,f,e:=c.OpenVerifiedBundle(ctx,m.SHA256);e==nil{f.Close();if old.Version!=m.Version||old.Revision!=m.Revision||old.Size!=m.Size{return ReleaseTransferStatus{},ErrReleaseInvalid};return ReleaseTransferStatus{m.SHA256,m.Size,m.Size,true},nil}
 root,e:=releaseLock(c.Dir);if e!=nil{return ReleaseTransferStatus{},e};defer root.Close()
 dir:=c.partialDir(m.SHA256)
 if _,e=os.Lstat(dir);os.IsNotExist(e){
  entries,e:=os.ReadDir(c.Dir);if e!=nil{return ReleaseTransferStatus{},e}
  count:=0;for _,f:=range entries{if strings.HasPrefix(f.Name(),".resume-"){count++}}
  if count>=maxPartialReleases{return ReleaseTransferStatus{},ErrReleaseInvalid}
  // A new session may temporarily occupy both partial and verified copies.
  // This is advisory admission, not a reservation against other disk writers.
  if e=releaseFreeSpace(c.Dir,2*m.Size);e!=nil{return ReleaseTransferStatus{},e}
  stage,e:=os.MkdirTemp(c.Dir,".partial-init-");if e!=nil{return ReleaseTransferStatus{},e};defer os.RemoveAll(stage)
  if e=writeFleetJSON(stage,"manifest.json",releasePartial{raw});e!=nil{return ReleaseTransferStatus{},e}
  if e=os.Rename(stage,dir);e!=nil{return ReleaseTransferStatus{},e}
  if e=syncReleaseDir(c.Dir);e!=nil{return ReleaseTransferStatus{},e}
 }else if e!=nil{return ReleaseTransferStatus{},e}
 lock,e:=releaseLock(dir);if e!=nil{return ReleaseTransferStatus{},e};defer lock.Close()
 old,_,e:=c.resumeManifest(m.SHA256);if e!=nil||old.Version!=m.Version||old.Revision!=m.Revision||old.Size!=m.Size{return ReleaseTransferStatus{},ErrReleaseInvalid}
 return c.resumeStatus(old)
}
func(c ReleaseCache) resumeManifest(id string)(ReleaseManifest,[]byte,error){
 var p releasePartial
 if !validLeaseHex(id)||c.check()!=nil{return ReleaseManifest{},nil,ErrReleaseInvalid}
 if e:=readFleetJSON(c.partialDir(id),"manifest.json",&p);e!=nil{return ReleaseManifest{},nil,e}
 m,e:=VerifyReleaseManifest(p.Manifest,c.PublicKey)
 if e!=nil||m.SHA256!=id{return ReleaseManifest{},nil,ErrReleaseInvalid}
 return m,p.Manifest,nil
}
func chunkName(offset int64)string{return fmt.Sprintf("chunk-%012d",offset)}
func chunkLength(m ReleaseManifest,offset int64)int64{return min(ReleaseChunkSize,m.Size-offset)}
func(c ReleaseCache) resumeStatus(m ReleaseManifest)(ReleaseTransferStatus,error){
 s:=ReleaseTransferStatus{Digest:m.SHA256,Size:m.Size}
 for s.Offset<m.Size{
  f,e:=openReleaseFile(filepath.Join(c.partialDir(m.SHA256),chunkName(s.Offset)),ReleaseChunkSize)
  if os.IsNotExist(e){break};if e!=nil{return s,e}
  st,e:=f.Stat();f.Close()
  if e!=nil||st.Size()!=chunkLength(m,s.Offset){return s,ErrReleaseInvalid}
  s.Offset+=st.Size()
 }
 return s,nil
}
func(c ReleaseCache) PutResumeChunk(ctx context.Context,id string,offset int64,digest string,body io.Reader)(ReleaseTransferStatus,error){
 var zero ReleaseTransferStatus
 if !validLeaseHex(id)||!validLeaseHex(digest)||offset<0||offset%ReleaseChunkSize!=0||c.check()!=nil{return zero,ErrReleaseInvalid}
 dir:=c.partialDir(id)
 lock,e:=releaseLock(dir);if e!=nil{return zero,e};defer lock.Close()
 m,_,e:=c.resumeManifest(id);if e!=nil||offset>=m.Size{return zero,ErrReleaseInvalid}
 s,e:=c.resumeStatus(m);if e!=nil||offset>s.Offset{return zero,ErrReleaseInvalid}
 size:=chunkLength(m,offset)
 data,e:=io.ReadAll(io.LimitReader(releaseContextReader{ctx,body},size+1))
 sum:=sha256.Sum256(data)
 if e!=nil||int64(len(data))!=size||hex.EncodeToString(sum[:])!=digest{return zero,ErrReleaseInvalid}
 path:=filepath.Join(dir,chunkName(offset))
 if offset<s.Offset{
  f,e:=openReleaseFile(path,ReleaseChunkSize);if e!=nil{return zero,e}
  old,e:=io.ReadAll(f);f.Close()
  if e!=nil||!bytes.Equal(data,old){return zero,ErrReleaseInvalid}
  return s,nil
 }
 tmp,e:=os.CreateTemp(dir,".chunk-");if e!=nil{return zero,e};defer os.Remove(tmp.Name());defer tmp.Close()
 if _,e=tmp.Write(data);e!=nil{return zero,e}
 if e=tmp.Sync();e!=nil{return zero,e}
 if e=tmp.Close();e!=nil{return zero,e}
 if ctx.Err()!=nil{return zero,ctx.Err()}
 if e=os.Link(tmp.Name(),path);e!=nil{return zero,e}
 if e=syncReleaseDir(dir);e!=nil{return zero,e}
 s.Offset+=size
 return s,nil
}
type releaseChunkReader struct{dir string;size,offset int64;f *os.File}
func(r *releaseChunkReader)Close(){if r.f!=nil{r.f.Close();r.f=nil}}
func(r *releaseChunkReader)Read(p []byte)(int,error){
 for{
  if r.f==nil{
   if r.offset>=r.size{return 0,io.EOF}
   f,e:=openReleaseFile(filepath.Join(r.dir,chunkName(r.offset)),ReleaseChunkSize);if e!=nil{return 0,e}
   r.f=f;r.offset+=min(ReleaseChunkSize,r.size-r.offset)
  }
  n,e:=r.f.Read(p)
  if e==io.EOF{r.Close();if n>0{return n,nil};continue}
  return n,e
 }
}
func(c ReleaseCache) FinishResume(ctx context.Context,id string)(ReleaseTransferStatus,error){
 var zero ReleaseTransferStatus
 if !validLeaseHex(id)||c.check()!=nil{return zero,ErrReleaseInvalid}
 if m,_,f,e:=c.OpenVerifiedBundle(ctx,id);e==nil{f.Close();return ReleaseTransferStatus{id,m.Size,m.Size,true},nil}
 dir:=c.partialDir(id);lock,e:=releaseLock(dir);if e!=nil{return zero,e};defer lock.Close()
 m,raw,e:=c.resumeManifest(id);if e!=nil{return zero,e}
 s,e:=c.resumeStatus(m);if e!=nil||s.Offset!=m.Size{return zero,ErrReleaseInvalid}
 if e=releaseFreeSpace(c.Dir,m.Size);e!=nil{return zero,e}
 reader:=&releaseChunkReader{dir:dir,size:m.Size};defer reader.Close()
 if _,e=c.Import(ctx,raw,reader);e!=nil{return zero,e}
 s.Complete=true
 // Only remove our authenticated, completed partial directory, never a
 // verified cache entry. A failed cleanup does not invalidate publication.
 _=os.RemoveAll(dir);_=syncReleaseDir(c.Dir)
 return s,nil
}

func WrapReleaseResume(p Pairing,check PeerAuthorizer,next http.Handler,cache ReleaseCache)http.Handler{
 route:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store")
  if r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
  if r.URL.Path==ReleaseResumePath&&r.Method==http.MethodGet&&r.ContentLength==0&&len(r.TransferEncoding)==0{w.WriteHeader(204);return}
  var s ReleaseTransferStatus;var e error
  parts:=strings.Split(strings.TrimPrefix(r.URL.Path,ReleaseResumePath+"/"),"/")
  switch{
  case r.URL.Path==ReleaseResumePath&&r.Method==http.MethodPost:
   raw,err:=io.ReadAll(http.MaxBytesReader(w,r.Body,MaxReleaseManifest));if err!=nil{http.Error(w,"invalid manifest",400);return}
   s,e=cache.BeginResume(r.Context(),raw)
  case len(parts)==2&&parts[1]=="finish"&&r.Method==http.MethodPost&&r.ContentLength==0&&len(r.TransferEncoding)==0:
   s,e=cache.FinishResume(r.Context(),parts[0])
  case len(parts)==2&&r.Method==http.MethodPut:
   offset,err:=strconv.ParseInt(parts[1],10,64);if err!=nil||strconv.FormatInt(offset,10)!=parts[1]{http.Error(w,"invalid offset",400);return}
   s,e=cache.PutResumeChunk(r.Context(),parts[0],offset,r.Header.Get("X-Fleet-Chunk-SHA256"),http.MaxBytesReader(w,r.Body,ReleaseChunkSize))
  default:http.NotFound(w,r);return
  }
  if e!=nil{http.Error(w,"release transfer refused",409);return}
  w.Header().Set("Content-Type","application/json");_=json.NewEncoder(w).Encode(s)
 }),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path==ReleaseResumePath||strings.HasPrefix(r.URL.Path,ReleaseResumePath+"/"){route.ServeHTTP(w,r);return};next.ServeHTTP(w,r)
 })
}
// Resume uses a content-addressed, independently signed manifest. Each retry
// starts by asking the receiver for its durable contiguous offset. No install
// or arbitrary file operation is available on this route.
func RemoteResumeSupported(ctx context.Context,c *http.Client,ep AgentEndpoint)(bool,error){
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+ReleaseResumePath,nil);if e!=nil{return false,e}
 resp,e:=c.Do(req);if e!=nil{return false,e};defer resp.Body.Close()
 if resp.StatusCode==204{return true,nil};if resp.StatusCode==404{return false,nil};return false,ErrReleaseInvalid
}
func RemoteResumeRelease(ctx context.Context,c *http.Client,ep AgentEndpoint,m ReleaseManifest,raw []byte,archive io.ReaderAt,progress func(int64,int64)error)error{
 // Avoid mutating the shared HTTP client; chunk requests still use pinned
 // transport and a bounded per-request context.
 call:=func(method,path string,data []byte,digest string)(ReleaseTransferStatus,error){
  var s ReleaseTransferStatus
  reqCtx,cancel:=context.WithTimeout(ctx,45*time.Second);defer cancel()
  req,e:=http.NewRequestWithContext(reqCtx,method,ep.URL()+path,bytes.NewReader(data));if e!=nil{return s,e}
  if digest!=""{req.Header.Set("X-Fleet-Chunk-SHA256",digest)}
  resp,e:=c.Do(req);if e!=nil{return s,e};defer resp.Body.Close()
  b,e:=io.ReadAll(io.LimitReader(resp.Body,4097))
  if e!=nil||resp.StatusCode!=200||len(b)>4096||decodeReleaseJSON(b,&s)!=nil||s.Digest!=m.SHA256||s.Size!=m.Size||s.Offset<0||s.Offset>m.Size||(s.Offset!=m.Size&&s.Offset%ReleaseChunkSize!=0)||(s.Complete&&s.Offset!=m.Size){return s,ErrReleaseInvalid}
  return s,nil
 }
 s,e:=call(http.MethodPost,ReleaseResumePath,raw,"");if e!=nil{return e}
 if progress!=nil{if e=progress(s.Offset,m.Size);e!=nil{return e}}
 if s.Complete{return nil}
 for s.Offset<m.Size{
  offset:=s.Offset;data:=make([]byte,chunkLength(m,offset))
  if _,e=archive.ReadAt(data,offset);e!=nil{return e}
  sum:=sha256.Sum256(data)
  s,e=call(http.MethodPut,ReleaseResumePath+"/"+m.SHA256+"/"+strconv.FormatInt(offset,10),data,hex.EncodeToString(sum[:]))
  if e!=nil||s.Offset!=offset+int64(len(data)){return ErrReleaseInvalid}
  if progress!=nil{if e=progress(s.Offset,m.Size);e!=nil{return e}}
 }
 s,e=call(http.MethodPost,ReleaseResumePath+"/"+m.SHA256+"/finish",nil,"")
 if e!=nil||!s.Complete{return ErrReleaseInvalid};return nil
}


// DiscardResume only removes an authenticated partial session, never a
// published archive or an upgrade snapshot. Both locks are nonblocking.
func(c ReleaseCache) DiscardResume(id string)error{
 if !validLeaseHex(id)||c.check()!=nil{return ErrReleaseInvalid}
 root,e:=releaseLock(c.Dir);if e!=nil{return e};defer root.Close()
 dir:=c.partialDir(id)
 lock,e:=releaseLock(dir);if e!=nil{return e};defer lock.Close()
 if _,_,e=c.resumeManifest(id);e!=nil{return e}
 if e=os.RemoveAll(dir);e!=nil{return e}
 return syncReleaseDir(c.Dir)
}


func releaseFreeSpace(dir string,needed int64)error{
 var fs syscall.Statfs_t
 if e:=syscall.Statfs(dir,&fs);e!=nil{return e}
 if fs.Bsize<=0||needed<0{return ErrReleaseInvalid}
 // Leave 64 MiB headroom; division avoids overflowing available-byte math.
 minBytes:=uint64(needed+(64<<20));block:=uint64(fs.Bsize)
 if uint64(fs.Bavail)<(minBytes+block-1)/block{return ErrReleaseInvalid}
 return nil
}
type ReleasePartialInfo struct{
 Digest string `json:"digest"`
 Version string `json:"version"`
 Size int64 `json:"size"`
 Offset int64 `json:"offset"`
 Busy bool `json:"busy"`
}
// Only report independently authenticated sessions. A busy session has
// no asserted checkpoint; the caller can refresh after the writer releases.
func(c ReleaseCache) ListResume()([]ReleasePartialInfo,error){
 if e:=c.check();e!=nil{return nil,e}
 entries,e:=os.ReadDir(c.Dir);if e!=nil{return nil,e}
 out:=make([]ReleasePartialInfo,0)
 for _,entry:=range entries{
  if !strings.HasPrefix(entry.Name(),".resume-"){continue}
  id:=strings.TrimPrefix(entry.Name(),".resume-")
  if !validLeaseHex(id)||len(out)>=maxPartialReleases{return nil,ErrReleaseInvalid}
  m,_,e:=c.resumeManifest(id);if os.IsNotExist(e){continue};if e!=nil{return nil,e}
  row:=ReleasePartialInfo{Digest:id,Version:m.Version,Size:m.Size}
  lock,e:=releaseLock(c.partialDir(id))
  if os.IsNotExist(e){continue}
  if e==syscall.EWOULDBLOCK{row.Busy=true;out=append(out,row);continue}
  if e!=nil{return nil,e}
  status,e:=c.resumeStatus(m);lock.Close();if e!=nil{return nil,e}
  row.Offset=status.Offset;out=append(out,row)
 }
 return out,nil
}
