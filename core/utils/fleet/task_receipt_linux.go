//go:build linux

package fleet

import(
 "context"
 "encoding/json"
 "errors"
 "io"
 "net/http"
 "os"
 "strings"
 "sync"
 "syscall"
 "time"
)

const maxTaskReceipts=10000
var errTaskConflict=errors.New("Fleet task conflict")

// Separate state directory; the pairing and key remain read-only.
// Hold a process-wide directory flock for the entire listener lifetime.
type DockerTaskJournal struct{
 dir,cp,node string
 lock *os.File
 mu sync.Mutex
 count int
 closed bool
 backend DockerBackend
}
func OpenDockerTaskJournal(dir string,p Pairing,backend DockerBackend)(*DockerTaskJournal,error){
 if backend==nil||!isFleetUUID(p.ControlPlaneID)||!isFleetUUID(p.NodeID){return nil,ErrTaskReceiptUnavailable}
 if err:=checkCADirectory(dir);err!=nil{return nil,err}
 f,err:=os.Open(dir);if err!=nil{return nil,err}
 if err=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{f.Close();return nil,err}
 j:=&DockerTaskJournal{dir:dir,cp:p.ControlPlaneID,node:p.NodeID,lock:f,backend:backend}
 entries,err:=os.ReadDir(dir);if err!=nil{f.Close();return nil,err}
 for _,entry:=range entries{
  name:=entry.Name()
  if strings.HasPrefix(name,".fleet-"){continue} // abandoned temporary publication, never an execution receipt
  id:=strings.TrimSuffix(name,".json")
  if name!=id+".json"||!isFleetUUID(id){f.Close();return nil,ErrTaskReceiptUnavailable}
  r,e:=j.read(id);if e!=nil{f.Close();return nil,e}
  j.count++
  // A crash between intent and outcome cannot prove whether Docker ran.
  // Persist unknown, never automatically execute it again.
  if r.State=="started"{
   now:=time.Now().UTC();if now.Before(r.StartedAt){now=r.StartedAt}
   r.State="unknown";r.FinishedAt=&now
   if e=replaceFleetJSON(dir,name,r);e!=nil{f.Close();return nil,e}
  }
 }
 return j,nil
}
func(j *DockerTaskJournal) Close()error{
 j.mu.Lock();defer j.mu.Unlock()
 if j.closed{return nil};j.closed=true
 return j.lock.Close()
}
func(j *DockerTaskJournal) read(id string)(DockerTaskReceipt,error){
 var r DockerTaskReceipt
 if !isFleetUUID(id){return r,ErrTaskReceiptUnavailable}
 if e:=readFleetJSON(j.dir,id+".json",&r);e!=nil{return r,e}
 if !r.Valid()||r.Intent.ID!=id||r.ControlPlaneID!=j.cp||r.NodeID!=j.node{return r,ErrTaskReceiptUnavailable}
 return r,nil
}
func(j *DockerTaskJournal) Query(id string)(DockerTaskReceipt,error){return j.read(id)}

// Legacy direct Docker writes and scheduled writes share the same local
// mutation mutex. The native panel proxy remains a separate execution path.
func(j *DockerTaskJournal) List(ctx context.Context)([]ContainerSummary,error){return j.backend.List(ctx)}
func(j *DockerTaskJournal) Operate(ctx context.Context,a ContainerAction)error{
 if !j.mu.TryLock(){return ErrDockerUnavailable};defer j.mu.Unlock()
 if j.closed{return ErrTaskReceiptUnavailable}
 if ctx.Err()!=nil{return ctx.Err()}
 return j.backend.Operate(ctx,a)
}
func(j *DockerTaskJournal) Execute(ctx context.Context,t DockerTaskIntent)(DockerTaskReceipt,error){
 var zero DockerTaskReceipt
 if !t.Valid(){return zero,ErrTaskReceiptUnavailable}
 // Existing receipt can be returned even while another operation runs.
 if r,e:=j.read(t.ID);e==nil{if r.Intent!=t{return zero,errTaskConflict};return r,nil}else if !os.IsNotExist(e){return zero,e}
 if !j.mu.TryLock(){return zero,errTaskConflict};defer j.mu.Unlock()
 if r,e:=j.read(t.ID);e==nil{if r.Intent!=t{return zero,errTaskConflict};return r,nil}else if !os.IsNotExist(e){return zero,e}
 if j.closed||ctx.Err()!=nil||j.count>=maxTaskReceipts{return zero,ErrTaskReceiptUnavailable}
 r:=DockerTaskReceipt{Intent:t,ControlPlaneID:j.cp,NodeID:j.node,State:"started",StartedAt:time.Now().UTC()}
 // Exclusive durable publication before any call to Docker. A failed fsync
 // may have published a receipt; count conservatively and never execute.
 j.count++
 if e:=writeFleetJSON(j.dir,t.ID+".json",r);e!=nil{return zero,e}
 call,cancel:=context.WithTimeout(ctx,30*time.Second);defer cancel()
 r.State="unknown"
 if call.Err()==nil&&j.backend.Operate(call,t.Action)==nil{r.State="confirmed"}
 now:=time.Now().UTC();if now.Before(r.StartedAt){now=r.StartedAt}
 r.FinishedAt=&now
 if e:=replaceFleetJSON(j.dir,t.ID+".json",r);e!=nil{return zero,e}
 return r,nil
}

// ExecuteAsync persists intent before returning acceptance. A single local
// mutation slot is reserved until the background execution settles. It never
// resumes a started receipt after a process crash. The authorization callback
// must verify the original client certificate and its current live lease.
func(j *DockerTaskJournal) ExecuteAsync(parent,request context.Context,t DockerTaskIntent,validate func(context.Context)error)(DockerTaskReceipt,error){
 var zero DockerTaskReceipt
 if !t.Valid()||validate==nil||parent.Err()!=nil||request.Err()!=nil{return zero,ErrTaskReceiptUnavailable}
 if r,e:=j.read(t.ID);e==nil{if r.Intent!=t{return zero,errTaskConflict};return r,nil}else if !os.IsNotExist(e){return zero,e}
 if !j.mu.TryLock(){return zero,errTaskConflict}
 handedOff:=false
 defer func(){if !handedOff{j.mu.Unlock()}}()
 if r,e:=j.read(t.ID);e==nil{if r.Intent!=t{return zero,errTaskConflict};return r,nil}else if !os.IsNotExist(e){return zero,e}
 if j.closed||j.count>=maxTaskReceipts||parent.Err()!=nil||request.Err()!=nil||validate(request)!=nil{return zero,ErrTaskReceiptUnavailable}
 r:=DockerTaskReceipt{Intent:t,ControlPlaneID:j.cp,NodeID:j.node,State:"started",StartedAt:time.Now().UTC()}
 j.count++
 if e:=writeFleetJSON(j.dir,t.ID+".json",r);e!=nil{return zero,e}
 handedOff=true
 go func(receipt DockerTaskReceipt){
  defer j.mu.Unlock()
  ctx,cancel:=context.WithTimeout(parent,30*time.Second);defer cancel()
  watch,stop:=WatchAuthorization(ctx,5*time.Second,validate);defer stop()
  receipt.State="unknown"
  if watch.Err()==nil&&validate(watch)==nil&&j.backend.Operate(watch,t.Action)==nil{receipt.State="confirmed"}
  now:=time.Now().UTC();if now.Before(receipt.StartedAt){now=receipt.StartedAt}
  receipt.FinishedAt=&now
  // On storage failure leave started on disk. Core cannot infer success.
  _=replaceFleetJSON(j.dir,t.ID+".json",receipt)
 }(r)
 return r,nil
}

func WrapDockerTaskJournal(p Pairing,check PeerAuthorizer,next http.Handler,j *DockerTaskJournal)http.Handler{
 return wrapDockerTaskJournal(p,check,next,j,nil,nil)
}

// Asynchronous mode requires the live short-lived authorization gate. It
// does not keep the HTTP request context or bypass revocation on disconnect.
func WrapAsyncDockerTaskJournal(parent context.Context,p Pairing,check PeerAuthorizer,next http.Handler,j *DockerTaskJournal,gate *AuthorizationLeaseGate)http.Handler{
 if parent==nil||gate==nil{return WrapDockerTaskJournal(p,check,next,j)}
 return wrapDockerTaskJournal(p,check,next,j,parent,gate)
}
func wrapDockerTaskJournal(p Pairing,check PeerAuthorizer,next http.Handler,j *DockerTaskJournal,parent context.Context,gate *AuthorizationLeaseGate)http.Handler{
 if j==nil{return next}
 handler:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store")
  if r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
  var out DockerTaskReceipt
  var err error
  switch{
  case r.Method==http.MethodGet&&r.ContentLength==0&&len(r.TransferEncoding)==0:
   if r.URL.Path==TaskReceiptPath{w.WriteHeader(204);return}
   out,err=j.Query(strings.TrimPrefix(r.URL.Path,TaskReceiptPath+"/"))
  case r.Method==http.MethodPost&&r.URL.Path==TaskReceiptPath:
   var t DockerTaskIntent
   dec:=json.NewDecoder(http.MaxBytesReader(w,r.Body,2048));dec.DisallowUnknownFields()
   var extra any
   if dec.Decode(&t)!=nil||!t.Valid()||dec.Decode(&extra)!=io.EOF{http.Error(w,"invalid task",400);return}
   if gate==nil{out,err=j.Execute(r.Context(),t)}else{
    if r.TLS==nil{http.Error(w,"forbidden",403);return}
    leaf:=peerLeaf(*r.TLS)
    if leaf==nil{http.Error(w,"forbidden",403);return}
    cert:=leafPEM(leaf)
    fp,e:=CertificateFingerprint(cert)
    if e!=nil{http.Error(w,"forbidden",403);return}
    validate:=func(ctx context.Context)error{
     if ctx.Err()!=nil||check==nil||VerifyControlPlaneClientCertificate(cert,[]byte(p.CA),p.ControlPlaneID,p.NodeID,time.Now())!=nil{return ErrPeerDenied}
     if e:=check(ctx,p.NodeID,fp);e!=nil{return e}
     return gate.Authorize(ctx,p.NodeID,fp)
    }
    out,err=j.ExecuteAsync(parent,r.Context(),t,validate)
   }
  default:http.NotFound(w,r);return
  }
  if err!=nil{
   status:=502;if os.IsNotExist(err){status=404}else if errors.Is(err,errTaskConflict){status=409}
   http.Error(w,"task receipt unavailable",status);return
  }
  w.Header().Set("Content-Type","application/json")
  _=json.NewEncoder(w).Encode(out)
 }),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path==TaskReceiptPath||strings.HasPrefix(r.URL.Path,TaskReceiptPath+"/"){handler.ServeHTTP(w,r);return}
  next.ServeHTTP(w,r)
 })
}
