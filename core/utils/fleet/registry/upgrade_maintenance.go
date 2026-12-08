package registry
import ("context";"encoding/json")

// Read-only early check; the independent runner repeats it with Core stopped.
func(m *Management) UpgradeSchedulerIdle(ctx context.Context)error{
 db:=m.store.db.WithContext(ctx)
 var count int64
 if e:=db.Model(&ScheduledTask{}).Where("state IN ? OR (state = ? AND acknowledged = ?)",[]string{"queued","claimed","dispatching"},"unknown",false).Count(&count).Error;e!=nil{return e}
 if count!=0{return ErrStateConflict}
 if db.Migrator().HasTable(&FileJob{}){
  if e:=db.Model(&FileJob{}).Where("state IN ?",[]string{"queued","running","unknown"}).Count(&count).Error;e!=nil{return e}
  if count!=0{return ErrStateConflict}
 }
 return nil
}


// Keep all unresolved distribution/install references, including acknowledged
// unknown outcomes. No reliance on SQL JSON extensions or untrusted paths.
func(m *Management) ReleaseTaskReferences(ctx context.Context)(map[string]bool,error){
 var rows []ScheduledTask
 e:=m.store.db.WithContext(ctx).Where("action IN ? AND state IN ?",[]string{"release.distribute","release.install"},[]string{"queued","claimed","dispatching","unknown"}).Limit(4097).Find(&rows).Error
 if e!=nil{return nil,e};if len(rows)>4096{return nil,ErrStateConflict}
 refs:=map[string]bool{}
 for _,t:=range rows{
  var p NativeTaskReference
  if _,e=CanonicalNativeTaskReference(t.Action,t.Body);e!=nil||json.Unmarshal(t.Body,&p)!=nil{return nil,ErrInvalidInput}
  refs[p.Digest]=true
 }
 db:=m.store.db.WithContext(ctx)
 if db.Migrator().HasTable(&SSHEnrollmentTransaction{}){
  var digests []string
  if e:=db.Model(&SSHEnrollmentTransaction{}).Where("state = ? AND release_digest <> ?","open","").Distinct().Limit(4097).Pluck("release_digest",&digests).Error;e!=nil{return nil,e}
  if len(digests)>4096{return nil,ErrStateConflict}
  for _,digest:=range digests{refs[digest]=true}
 }
 return refs,nil
}
