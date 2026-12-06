package registry

import (
 "bytes"
 "context"
 "encoding/json"
 "io"
 "regexp"
 "strings"
 "time"

 "gorm.io/gorm"
)

// Persist references, not inline compose YAML, application params, backup
// encryption secrets or arbitrary native request bodies. The target's
// existing files, app store and backup accounts provide execution inputs.
type NativeTaskReference struct {
 Digest string `json:"digest,omitempty"`
 Name string `json:"name,omitempty"`
 From string `json:"from,omitempty"`
 Path string `json:"path,omitempty"`
 Template uint64 `json:"template,omitempty"`
 Operation string `json:"operation,omitempty"`
 InstallID uint64 `json:"installId,omitempty"`
 Operate string `json:"operate,omitempty"`
 ExpectedName string `json:"expectedName,omitempty"`
 ExpectedAppKey string `json:"expectedAppKey,omitempty"`
 ExpectedVersion string `json:"expectedVersion,omitempty"`
 TargetVersion string `json:"targetVersion,omitempty"`
 Type string `json:"type,omitempty"`
 DetailName string `json:"detailName,omitempty"`
 DownloadAccountID uint64 `json:"downloadAccountID,omitempty"`
 File string `json:"file,omitempty"`
 BackupRecordID uint64 `json:"backupRecordID,omitempty"`
 AppKey string `json:"appKey,omitempty"`
 Version string `json:"version,omitempty"`
}
func nativeRefText(s string,max int)bool{return len(s)>0&&len(s)<=max&&strings.TrimSpace(s)==s&&!strings.ContainsAny(s,"\x00\r\n")}
func nativeRefPath(s string)bool{
 if !nativeRefText(s,4096)||!strings.HasPrefix(s,"/"){return false}
 for _,p:=range strings.Split(s,"/"){if p==".."||p=="."{return false}}
 return true
}
func NativeScheduledResource(action string)string{
 switch action{
 case "compose.create","compose.deploy","compose.operate":return "compose"
 case "app.install","app.operate":return "app"
 case "backup.create","backup.restore":return "backup"
 case "release.distribute","release.install":return "release"
 default:return ""
 }
}
// Strict per-action field selection rejects unexpected or secret-bearing
// fields even if the original native API would ignore them.
var releaseTaskDigest=regexp.MustCompile("^[0-9a-f]{64}$")
func CanonicalNativeTaskReference(action string,raw json.RawMessage)(json.RawMessage,error){
 if len(raw)==0||len(raw)>8192||NativeScheduledResource(action)==""{return nil,ErrInvalidInput}
 var p NativeTaskReference
 d:=json.NewDecoder(bytes.NewReader(raw));d.DisallowUnknownFields()
 if d.Decode(&p)!=nil{return nil,ErrInvalidInput}
 var extra any;if d.Decode(&extra)!=io.EOF{return nil,ErrInvalidInput}
 var keys map[string]json.RawMessage
 if json.Unmarshal(raw,&keys)!=nil||keys==nil{return nil,ErrInvalidInput}
 var allowed string
 switch action{
 case "release.distribute","release.install":
  allowed="digest"
  if !releaseTaskDigest.MatchString(p.Digest){return nil,ErrInvalidInput}
 case "compose.create","compose.deploy":
  allowed="name from path template"
  if !nativeRefText(p.Name,128)||!(p.From=="path"&&nativeRefPath(p.Path)&&p.Template==0||p.From=="template"&&p.Template>0&&p.Path==""){return nil,ErrInvalidInput}
 case "compose.operate":
  allowed="name path operation"
  if !nativeRefText(p.Name,128)||!nativeRefPath(p.Path){return nil,ErrInvalidInput}
  switch p.Operation{case "up","start","stop","restart","down","rebuild":default:return nil,ErrInvalidInput}
 case "app.install":
  allowed="name appKey version"
  if !nativeRefText(p.Name,128)||!nativeRefText(p.AppKey,128)||!nativeRefText(p.Version,128){return nil,ErrInvalidInput}
 case "app.operate":
  allowed="installId operate expectedName expectedAppKey expectedVersion targetVersion"
  if p.InstallID==0||!nativeRefText(p.ExpectedName,128)||!nativeRefText(p.ExpectedAppKey,128)||!nativeRefText(p.ExpectedVersion,128){return nil,ErrInvalidInput}
  switch p.Operate{
  case "start","stop","restart","sync","rebuild","delete":if p.TargetVersion!=""{return nil,ErrInvalidInput}
  case "upgrade":if !nativeRefText(p.TargetVersion,128){return nil,ErrInvalidInput}
  default:return nil,ErrInvalidInput
  }
 case "backup.create","backup.restore":
  allowed="type name detailName"
  switch p.Type{case "app","mysql","mariadb","mongodb","postgresql","website","redis","container","compose","mysql-cluster","postgresql-cluster","redis-cluster":default:return nil,ErrInvalidInput}
  if !nativeRefText(p.Name,256)||(p.DetailName!=""&&!nativeRefText(p.DetailName,256)){return nil,ErrInvalidInput}
  if action=="backup.restore"{
   allowed+=" downloadAccountID file backupRecordID"
   if p.DownloadAccountID==0||p.BackupRecordID==0||!nativeRefText(p.File,4096){return nil,ErrInvalidInput}
  }
 }
 for k:=range keys{if !strings.Contains(" "+allowed+" "," "+k+" "){return nil,ErrInvalidInput}}
 return json.Marshal(p)
}

func(m *Management) ReconcileNativeScheduledProof(ctx context.Context,t ScheduledTask,state string)error{
 if NativeScheduledResource(t.Action)==""||(state!="confirmed"&&state!="rejected"){return ErrInvalidInput}
 now:=m.store.now().UTC()
 return m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  if e:=transition(tx.Model(&Node{}).Where("id = ? AND state = ? AND probe_generation = ?",t.NodeID,Approved,t.Generation).UpdateColumn("probe_generation",gorm.Expr("probe_generation")));e!=nil{return e}
  if e:=transition(tx.Model(&ScheduledTask{}).Where("id = ? AND node_id = ? AND action = ? AND generation = ? AND state = ? AND acknowledged = ?",t.ID,t.NodeID,t.Action,t.Generation,"unknown",false).Updates(map[string]any{"state":state,"code":"NATIVE_TASK_PROOF","finished_at":now}));e!=nil{return e}
  if e:=transition(tx.Model(&Operation{}).Where("id = ? AND resource_id = ? AND state = ?",t.ID,t.ID,"unknown").Updates(map[string]any{"state":state,"finished_at":now}));e!=nil{return e}
  return schedulerAudit(tx,t,"fleet-task-reconcile","native_"+state,now)
 })
}

func scheduledResource(t ScheduledTask)(string,string,string){
 if resource:=NativeScheduledResource(t.Action);resource!=""{return resource,t.ID,strings.TrimPrefix(t.Action,resource+".")}
 return "container",t.ContainerID,t.Action
}
func MigrateScheduledNativeReferences(db *gorm.DB)error{return MigrateTaskScheduler(db)}

// native tasks may run up to 30 minutes; the existing one-hour task deadline
// and heartbeat fence remain the outer bounds.
const NativeScheduledBudget=35*time.Minute
