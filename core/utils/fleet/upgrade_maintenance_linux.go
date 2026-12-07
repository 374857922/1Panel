//go:build linux

package fleet

import(
 "net/http"
 "strings"
 "sync"
)

// Reject Fleet management operations during an accepted local upgrade.
// The lock drains in-flight HTTP handlers before admission. The async
// Docker journal has its own mutation lock, held during upgrade admission.
func WrapUpgradeMaintenance(next http.Handler,cache ReleaseCache,journal *DockerTaskJournal)http.Handler{
 var gate sync.RWMutex
 pending:=func()bool{
  q,e:=LoadUpgradeQueue("agent",cache);if e!=nil{return true}
  active,e:=q.MaintenancePending();return active||e!=nil
 }
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  path:=r.URL.Path
  if path==HealthPath||path==AuthorizationLeasePath||(r.Method==http.MethodGet&&(path==UpgradeJobPath||strings.HasPrefix(path,UpgradeJobPath+"/"))){
   next.ServeHTTP(w,r);return
  }
  if path==UpgradeJobPath&&r.Method==http.MethodPost{
   if !gate.TryLock(){http.Error(w,"management operations active",409);return};defer gate.Unlock()
   if journal!=nil{if !journal.mu.TryLock(){http.Error(w,"Docker task active",409);return};defer journal.mu.Unlock()}
   // The queue itself checks durable state and idempotency.
   next.ServeHTTP(w,r);return
  }
  if !gate.TryRLock(){http.Error(w,"maintenance admission active",409);return};defer gate.RUnlock()
  if pending(){http.Error(w,"maintenance pending",503);return}
  next.ServeHTTP(w,r)
 })
}
