package adminapi

import (
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "strings"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

// Reuse the native API and its existing durable TaskID, not a parallel
// privileged shell executor. Unknown results are read-only reconciled.
func(a API) executeNativeScheduledTask(parent context.Context,t registry.ScheduledTask)(err error){
 state,code:="queued","NATIVE_PREFLIGHT_UNAVAILABLE"
 defer func(){
  ctx,cancel:=context.WithTimeout(context.WithoutCancel(parent),5*time.Second);defer cancel()
  err=errors.Join(err,a.Store.FinishScheduledTask(ctx,t,state,code))
 }()
 spec,valid:=nativeActionSpec(t.Action)
 if !valid{state,code="rejected","NATIVE_ACTION_INVALID";return nil}
 canonical,e:=registry.CanonicalNativeTaskReference(t.Action,t.Body)
 if e!=nil{state,code="rejected","NATIVE_REFERENCE_INVALID";return nil}
 body,e:=prepareNativeBody(t.Action,canonical,true)
 if e!=nil{state,code="rejected","NATIVE_REFERENCE_INVALID";return nil}
 var payload map[string]json.RawMessage
 if json.Unmarshal(body,&payload)!=nil{state,code="rejected","NATIVE_REFERENCE_INVALID";return nil}
 ctx,cancel:=context.WithTimeout(parent,registry.NativeScheduledBudget);defer cancel()
 preflight,done:=context.WithTimeout(ctx,45*time.Second);defer done()
 n,_,e:=a.eligibleNode(preflight,t.NodeID,"panel-proxy")
 if e!=nil{return nil}
 if n.ProbeGeneration!=t.Generation{state,code="rejected","NODE_IDENTITY_CHANGED";return nil}
 client,ep,e:=a.clientForNode(preflight,n);if e!=nil{return nil}
 defer client.CloseIdleConnections()
 watch,stop:=client.watch(ctx);defer stop()
 check,end:=context.WithTimeout(watch,25*time.Second)
 switch t.Action{
 case "compose.create","compose.deploy":
  status,raw,e:=fleet.RemotePanelRequest(check,client.Client,ep,t.Actor,http.MethodPost,"/api/v2/containers/compose/test",body)
  var validation struct{Code int;Data bool}
  if e!=nil||status!=200||json.Unmarshal(raw,&validation)!=nil||validation.Code!=200||!validation.Data{end();code="COMPOSE_PREFLIGHT_FAILED";return nil}
 case "app.install","app.operate":
  if e:=resolveAppPayload(check,client.Client,ep,t.Actor,t.Action,payload);e!=nil{end();code="APP_PREFLIGHT_FAILED";return nil}
  if t.Action=="app.install"{payload["params"]=json.RawMessage("{}")}
  if t.Action=="app.operate"&&stringField(payload,"operate")=="upgrade"{payload["backup"]=json.RawMessage("true");payload["pullImage"]=json.RawMessage("true")}
 case "backup.restore":
  var opts []nativeBackupOption
  if e:=nativeJSON(check,client.Client,ep,t.Actor,http.MethodGet,"/api/v2/backups/options",nil,&opts);e!=nil{end();return nil}
  var account uint64;_ = json.Unmarshal(payload["downloadAccountID"],&account)
  found:=false;for _,o:=range opts{if o.ID==account{found=true}}
  if !found{end();state,code="rejected","BACKUP_ACCOUNT_NOT_FOUND";return nil}
  // Bind the requested file to a real record on this node before restore.
  // Bounded search; an old record outside the window requires direct review.
  var recordID uint64
  _=json.Unmarshal(payload["backupRecordID"],&recordID)
  matched:=false
  for page:=1;page<=5&&!matched;page++{
   query,_:=json.Marshal(map[string]any{"page":page,"pageSize":100,"type":stringField(payload,"type"),"name":stringField(payload,"name"),"detailName":stringField(payload,"detailName")})
   var records struct{Total int;Items []struct{ID uint64;DownloadAccountID uint64;FileDir string;FileName string;Status string}}
   if e:=nativeJSON(check,client.Client,ep,t.Actor,http.MethodPost,"/api/v2/backups/record/search",query,&records);e!=nil{end();return nil}
   for _,record:=range records.Items{
    file:=strings.TrimRight(record.FileDir,"/")+"/"+record.FileName
    if record.ID==recordID&&record.DownloadAccountID==account&&(file==stringField(payload,"file")||strings.TrimPrefix(file,"/")==stringField(payload,"file"))&&record.Status=="Success"{matched=true;break}
   }
   if len(records.Items)<100||page*100>=records.Total{break}
  }
  if !matched{end();state,code="rejected","BACKUP_RECORD_NOT_VERIFIED";return nil}
 }
 end()
 tracked:=nativeTaskExpected(t.Action,payload)
 payload["taskID"],_=json.Marshal(t.ID)
 body,e=json.Marshal(payload);if e!=nil{state,code="rejected","NATIVE_REFERENCE_INVALID";return nil}
 if e=a.Store.DispatchScheduledTask(watch,t);e!=nil{return e}
 t.State="dispatching";state,code="unknown","NATIVE_DISPATCH_UNCONFIRMED"
 poll,stopPoll:=context.WithCancel(watch)
 owned:=t
 hb:=make(chan struct{})
 go func(){
  defer close(hb)
  ticker:=time.NewTicker(20*time.Second);defer ticker.Stop()
  for{select{
  case <-poll.Done():return
  case <-ticker.C:
   beat,end:=context.WithTimeout(poll,5*time.Second)
   e:=a.Store.RenewScheduledClaim(beat,owned);end()
   if e!=nil{stopPoll();return}
  }}
 }()
 defer func(){stopPoll();<-hb}()
 call,end:=context.WithTimeout(poll,spec.timeout)
 status,raw,callErr:=fleet.RemotePanelRequest(call,client.Client,ep,t.Actor,spec.method,spec.path,body)
 end()
 outcome,reason:=nativeResponseState(status,raw,callErr)
 // Only an exact native task's terminal state can prove a tracked
 // operation. An HTTP rejection does not prove no side effect happened.
 if !tracked&&outcome=="confirmed"{state,code="confirmed","";return nil}
 if !tracked{code=reason;return nil}
 for poll.Err()==nil{
  query,end:=context.WithTimeout(poll,8*time.Second)
  native,e:=nativeTaskState(query,client.Client,ep,t.Actor,t.ID);end()
  if e==nil{
   if native=="Success"{state,code="confirmed","";return nil}
   if native=="Failed"{state,code="rejected","NATIVE_TASK_FAILED";return nil}
  }
  // When submission itself was not confirmed, let the background
  // reconciler handle any late task record without consuming a worker.
  if outcome!="confirmed"{return nil}
  timer:=time.NewTimer(5*time.Second)
  select{case <-poll.Done():timer.Stop();return nil;case <-timer.C:}
 }
 return nil
}
func(a API) reconcileNativeScheduledProof(parent context.Context,t registry.ScheduledTask)error{
 ctx,cancel:=context.WithTimeout(parent,8*time.Second);defer cancel()
 n,_,e:=a.eligibleNode(ctx,t.NodeID,"panel-proxy");if e!=nil||n.ProbeGeneration!=t.Generation{return nil}
 c,ep,e:=a.clientForNode(ctx,n);if e!=nil{return nil}
 defer c.CloseIdleConnections()
 watch,stop:=c.watch(ctx);defer stop()
 status,e:=nativeTaskState(watch,c.Client,ep,t.Actor,t.ID)
 if e!=nil||watch.Err()!=nil{return nil}
 switch status{case "Success":return a.Store.ReconcileNativeScheduledProof(watch,t,"confirmed");case "Failed":return a.Store.ReconcileNativeScheduledProof(watch,t,"rejected")}
 return nil
}
