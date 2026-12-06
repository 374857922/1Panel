package registry
import "context"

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
