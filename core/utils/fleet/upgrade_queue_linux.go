//go:build linux

package fleet

import(
 "bytes"
 "context"
 "encoding/json"
 "io"
 "net/http"
 "os"

 "strings"
 "syscall"
 "time"
)

const UpgradeJobPath="/fleet/v1/releases/install"
const updaterConfigPath="/etc/1panel/fleet-updater.json"
const maxUpgradeJobs=128

type UpgradeJobRequest struct{
 ID string `json:"id"`
 Digest string `json:"digest"`
 Confirm bool `json:"confirm"`
}
type UpgradeJob struct{
 ID string `json:"id"`
 Digest string `json:"digest"`
 State string `json:"state"`
 Code string `json:"code,omitempty"`
 Version string `json:"version,omitempty"`
 Revision string `json:"revision,omitempty"`
 CreatedAt int64 `json:"createdAt"`
 UpdatedAt int64 `json:"updatedAt"`
}
func(j UpgradeJob) valid()bool{
 if !isFleetUUID(j.ID)||!validLeaseHex(j.Digest)||j.CreatedAt<=0||j.UpdatedAt<=0||len(j.Code)>128{return false}
 if j.Version!=""&&!ValidReleaseTag(j.Version)||j.Revision!=""&&!revisionPattern.MatchString(j.Revision){return false}
 switch j.State{case "queued","preparing","stopping","snapshotting","applying","starting","verifying","rolling_back","confirmed","rolled_back","rejected","unknown":return true}
 return false
}
func(j UpgradeJob) terminal()bool{return j.State=="confirmed"||j.State=="rolled_back"||j.State=="rejected"}
type upgradeConfig struct{
 Role string `json:"role"`
 BaseDir string `json:"baseDir"`
 CacheDir string `json:"cacheDir"`
 JobDir string `json:"jobDir"`
 WorkDir string `json:"workDir"`
 PublicKeyFile string `json:"publicKeyFile"`
 InitialVersion string `json:"initialVersion"`
 CorePort int `json:"corePort"`
 TrustedBaseOwner uint32 `json:"trustedBaseOwner,omitempty"`
}
type UpgradeQueue struct{Dir string;Cache ReleaseCache;WorkDir string;InitialVersion string}
func LoadUpgradeQueue(role string,cache ReleaseCache)(UpgradeQueue,error){
 var q UpgradeQueue
 if os.Geteuid()!=0||cache.check()!=nil{return q,ErrReleaseInvalid}
 // Only locally provisioned root configuration can enable service stopping.
 f,e:=openReleaseFile(updaterConfigPath,MaxReleaseManifest);if e!=nil{return q,e};defer f.Close()
 raw,e:=io.ReadAll(io.LimitReader(f,MaxReleaseManifest+1));if e!=nil{return q,e}
 var cfg upgradeConfig
 if decodeReleaseJSON(raw,&cfg)!=nil||cfg.Role!=role||cfg.CacheDir!=cache.Dir||!ValidReleaseTag(cfg.InitialVersion)||cfg.JobDir==cfg.CacheDir||cfg.JobDir==cfg.WorkDir||cfg.WorkDir==cfg.CacheDir{return q,ErrReleaseInvalid}
 if checkCADirectory(cfg.JobDir)!=nil||checkCADirectory(cfg.WorkDir)!=nil{return q,ErrReleaseInvalid}
 pub,e:=LoadUpdatePublicKey(cfg.PublicKeyFile)
 if e!=nil||!bytes.Equal(pub,cache.PublicKey){return q,ErrReleaseInvalid}
 return UpgradeQueue{Dir:cfg.JobDir,Cache:cache,WorkDir:cfg.WorkDir,InitialVersion:cfg.InitialVersion},nil
}
func(q UpgradeQueue) Get(id string)(UpgradeJob,error){
 var j UpgradeJob
 if !isFleetUUID(id){return j,ErrReleaseInvalid}
 if e:=readFleetJSON(q.Dir,id+".json",&j);e!=nil{return j,e}
 if !j.valid()||j.ID!=id{return UpgradeJob{},ErrReleaseInvalid}
 return j,nil
}
func(q UpgradeQueue) List()([]UpgradeJob,error){
 if e:=checkCADirectory(q.Dir);e!=nil{return nil,e}
 files,e:=os.ReadDir(q.Dir);if e!=nil{return nil,e}
 out:=make([]UpgradeJob,0)
 for _,f:=range files{
  if !strings.HasSuffix(f.Name(),".json"){continue}
  if len(out)>=maxUpgradeJobs{return nil,ErrReleaseInvalid}
  j,e:=q.Get(strings.TrimSuffix(f.Name(),".json"));if e!=nil{return nil,e}
  out=append(out,j)
 }
 return out,nil
}
// UpdaterGenerationState reports only the local root-owned self-update receipt.
// Missing receipt means an independently provisioned legacy generation.
func(q UpgradeQueue) UpdaterGenerationState()(string,string,error){
 var j struct{
  ID string `json:"id"`
  Previous string `json:"previous"`
  Target string `json:"target"`
  Digest string `json:"digest"`
  State string `json:"state"`
  Old map[string]struct{SHA256 string `json:"sha256"`; Mode uint32 `json:"mode"`} `json:"old"`
  New map[string]string `json:"new"`
 }
 e:=readFleetJSON(q.WorkDir,"updater-self-update.json",&j)
 if os.IsNotExist(e){return "provisioned","",nil}
 if e!=nil||!isFleetUUID(j.ID)||!ValidReleaseTag(j.Previous)||!ValidReleaseTag(j.Target)||!validLeaseHex(j.Digest){return "unknown","",ErrReleaseInvalid}
 n,e:=CompareReleaseTags(j.Target,j.Previous);if e!=nil||n<=0{return "unknown","",ErrReleaseInvalid}
 switch j.State{
 case "confirmed":return j.State,j.Target,nil
 case "rolled_back":return j.State,j.Previous,nil
 case "prepared","applying","unknown","rolling_back":return j.State,"",nil
 default:return "unknown","",ErrReleaseInvalid
 }
}
func(q UpgradeQueue) generationIdle()error{
 state,_,e:=q.UpdaterGenerationState()
 if e!=nil||(state!="provisioned"&&state!="confirmed"&&state!="rolled_back"){return ErrReleaseInvalid};return nil
}
func(q UpgradeQueue) Enqueue(ctx context.Context,req UpgradeJobRequest)(UpgradeJob,error){
 var zero UpgradeJob
 if !req.Confirm||!isFleetUUID(req.ID)||!validLeaseHex(req.Digest){return zero,ErrReleaseInvalid}
 if existing,e:=q.Get(req.ID);e==nil{
  if existing.Digest!=req.Digest{return zero,ErrReleaseInvalid};return existing,nil
 }else if !os.IsNotExist(e){return zero,e}
 if e:=checkCADirectory(q.Dir);e!=nil{return zero,e}
 lock,e:=os.Open(q.Dir);if e!=nil{return zero,e};defer lock.Close()
 if e=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{return zero,e}
 if existing,e:=q.Get(req.ID);e==nil{
  if existing.Digest!=req.Digest{return zero,ErrReleaseInvalid};return existing,nil
 }else if !os.IsNotExist(e){return zero,e}
 if e=q.generationIdle();e!=nil{return zero,e}
 rows,e:=q.List();if e!=nil||len(rows)>=maxUpgradeJobs{return zero,ErrReleaseInvalid}
 for _,j:=range rows{if !j.terminal(){return zero,ErrReleaseInvalid}}
 m,_,f,e:=q.Cache.OpenVerifiedBundle(ctx,req.Digest);if e!=nil{return zero,e};f.Close()
 current,e:=q.InstalledVersion();if e!=nil||CheckReleaseUpgrade(current,m.Version)!=nil{return zero,ErrReleaseInvalid}
 if ctx.Err()!=nil{return zero,ctx.Err()}
 now:=time.Now().Unix()
 j:=UpgradeJob{ID:req.ID,Digest:req.Digest,Version:m.Version,Revision:m.Revision,State:"queued",CreatedAt:now,UpdatedAt:now}
 if e=writeFleetJSON(q.Dir,req.ID+".json",j);e!=nil{return zero,e}
 return j,nil
}

// The updater runs outside the Fleet service. A queued request is durable;
// no caller-controlled executable, configuration, path, role or service name.
func WrapUpgradeQueue(p Pairing,check PeerAuthorizer,next http.Handler,cache ReleaseCache)http.Handler{
 handler:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store")
  if r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
  q,e:=LoadUpgradeQueue("agent",cache);if e!=nil{http.Error(w,"updater unavailable",503);return}
  w.Header().Set("Content-Type","application/json")
  if r.Method==http.MethodGet&&r.ContentLength==0&&len(r.TransferEncoding)==0{
   if r.URL.Path==UpgradeJobPath{w.WriteHeader(204);return}
   j,e:=q.Get(strings.TrimPrefix(r.URL.Path,UpgradeJobPath+"/"))
   if e!=nil{http.Error(w,"job unavailable",404);return}
   _=json.NewEncoder(w).Encode(j);return
  }
  if r.Method!=http.MethodPost||r.URL.Path!=UpgradeJobPath{http.NotFound(w,r);return}
  raw,e:=io.ReadAll(http.MaxBytesReader(w,r.Body,4096))
  var req UpgradeJobRequest
  if e!=nil||decodeReleaseJSON(raw,&req)!=nil{http.Error(w,"invalid job",400);return}
  j,e:=q.Enqueue(r.Context(),req);if e!=nil{http.Error(w,"upgrade job refused",409);return}
  _=json.NewEncoder(w).Encode(j)
 }),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path==UpgradeJobPath||strings.HasPrefix(r.URL.Path,UpgradeJobPath+"/"){handler.ServeHTTP(w,r);return}
  next.ServeHTTP(w,r)
 })
}
func RemoteUpgradeReady(ctx context.Context,client *http.Client,ep AgentEndpoint)error{
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+UpgradeJobPath,nil);if e!=nil{return e}
 resp,e:=client.Do(req);if e!=nil{return e};defer resp.Body.Close()
 if resp.StatusCode!=204{return ErrReleaseInvalid};return nil
}
func RemoteUpgradeJob(ctx context.Context,client *http.Client,ep AgentEndpoint,req UpgradeJobRequest,submit bool)(UpgradeJob,error){
 var j UpgradeJob
 if !isFleetUUID(req.ID)||!validLeaseHex(req.Digest){return j,ErrReleaseInvalid}
 method,path:=http.MethodGet,UpgradeJobPath+"/"+req.ID
 var raw []byte
 if submit{method,path=http.MethodPost,UpgradeJobPath;raw,_=json.Marshal(req)}
 r,e:=http.NewRequestWithContext(ctx,method,ep.URL()+path,bytes.NewReader(raw));if e!=nil{return j,e}
 if submit{r.Header.Set("Content-Type","application/json")}
 resp,e:=client.Do(r);if e!=nil{return j,e};defer resp.Body.Close()
 if resp.StatusCode!=200{return j,ErrReleaseInvalid}
 body,e:=io.ReadAll(io.LimitReader(resp.Body,8193))
 if e!=nil||len(body)>8192||decodeReleaseJSON(body,&j)!=nil||!j.valid()||j.ID!=req.ID||j.Digest!=req.Digest{return UpgradeJob{},ErrReleaseInvalid}
 return j,nil
}


// Nonterminal jobs, including unknown, keep maintenance closed across
// process restart. Invalid/missing state is not interpreted as idle.
func(q UpgradeQueue) MaintenancePending()(bool,error){
 rows,e:=q.List();if e!=nil{return true,e}
 for _,j:=range rows{if !j.terminal(){return true,nil}}
 return false,nil
}


// AcquireManagementRead shares the independent runner's directory lock.
// Holding it until the handler/worker returns prevents the root CLI and
// timer from starting maintenance while that synchronous operation runs.
func(q UpgradeQueue) AcquireManagementRead()(func(),error){
 if e:=checkCADirectory(q.Dir);e!=nil{return nil,e}
 f,e:=os.Open(q.Dir);if e!=nil{return nil,e}
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_SH|syscall.LOCK_NB);e!=nil{f.Close();return nil,e}
 active,e:=q.MaintenancePending()
 if active||e!=nil{f.Close();return nil,ErrReleaseInvalid}
 return func(){f.Close()},nil
}


// The local ledger is authoritative after the runner commits an install.
// No ledger means the administrator-provisioned baseline is used.
func(q UpgradeQueue) InstalledVersion()(string,error){
 if !ValidReleaseTag(q.InitialVersion)||checkCADirectory(q.WorkDir)!=nil{return "",ErrReleaseInvalid}
 var ledger struct{
  Version string `json:"version"`
  Revision string `json:"revision"`
  Digest string `json:"digest"`
 }
 e:=readFleetJSON(q.WorkDir,"installed.json",&ledger)
 if os.IsNotExist(e){return q.InitialVersion,nil}
 if e!=nil||!ValidReleaseTag(ledger.Version)||!revisionPattern.MatchString(ledger.Revision)||!validLeaseHex(ledger.Digest){return "",ErrReleaseInvalid}
 n,e:=CompareReleaseTags(ledger.Version,q.InitialVersion);if e!=nil||n<0{return "",ErrReleaseInvalid}
 return ledger.Version,nil
}


// Retention shares the root runner's exclusive lock. Protect every local
// job digest, including terminal receipts; unknown jobs block cleanup.
func(q UpgradeQueue) RetentionReferences()(string,map[string]bool,func(),error){
 lock,e:=releaseLock(q.Dir);if e!=nil{return "",nil,nil,e}
 fail:=func(err error)(string,map[string]bool,func(),error){lock.Close();return "",nil,nil,err}
 current,e:=q.InstalledVersion();if e!=nil{return fail(e)}
 rows,e:=q.List();if e!=nil{return fail(e)}
 refs:=map[string]bool{}
 for _,j:=range rows{if !j.terminal(){return fail(ErrReleaseInvalid)};refs[j.Digest]=true}
 return current,refs,func(){lock.Close()},nil
}


type UpgradeLocalEvent struct{
 State string `json:"state"`
 Code string `json:"code"`
 At int64 `json:"at"`
}
func(q UpgradeQueue) Events(id string)([]UpgradeLocalEvent,error){
 j,e:=q.Get(id);if e!=nil{return nil,e}
 rows:=make([]UpgradeLocalEvent,0)
 e=readFleetJSON(q.Dir,id+".events",&rows)
 if os.IsNotExist(e){return rows,nil}
 if e!=nil||len(rows)>128{return nil,ErrReleaseInvalid}
 for _,r:=range rows{
  copy:=j;copy.State=r.State;copy.Code=r.Code
  if !copy.valid()||r.At<j.CreatedAt||r.At>j.UpdatedAt{return nil,ErrReleaseInvalid}
 }
 return rows,nil
}
