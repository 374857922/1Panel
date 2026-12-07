package adminapi

import(
 "sync"
 "net/http"
 "strings"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

// Shared within Core by Fleet mutation admission and both worker loops.
// The independent Updater repeats the DB drain check after stopping Core.
var coreMaintenanceGate sync.RWMutex
func enterFleetWork()(func(),error){
 if !coreMaintenanceGate.TryRLock(){return nil,registry.ErrStateConflict}
 if fleet.Env("UPDATER_ENABLED")=="true"{
  q,e:=localUpgradeQueue()
  if e!=nil{coreMaintenanceGate.RUnlock();return nil,e}
  unlock,e:=q.AcquireManagementRead()
  if e!=nil{coreMaintenanceGate.RUnlock();return nil,registry.ErrStateConflict}
  return func(){unlock();coreMaintenanceGate.RUnlock()},nil
 }
 return coreMaintenanceGate.RUnlock,nil
}


// Gate original native HTTP routes, including proxied operations and MCP.
// Fleet endpoints already have their own admission and authentication;
// do not hold a shared lock over the exclusive local-install endpoint.
func WrapNativeCoreMaintenance(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  p:=r.URL.Path
  if strings.HasPrefix(p,"/api/v2/core/fleet/")||(r.Method==http.MethodGet&&(strings.HasPrefix(p,"/assets/")||strings.HasPrefix(p,"/public/")||p=="/favicon.ico")){
   next.ServeHTTP(w,r);return
  }
  release,e:=enterFleetWork();if e!=nil{
   w.Header().Set("Content-Type","application/json");w.Header().Set("Cache-Control","no-store")
   w.WriteHeader(http.StatusServiceUnavailable);_,_=w.Write([]byte("{\"code\":503,\"message\":\"FLEET_MAINTENANCE_PENDING\"}"));return
  }
  defer release();next.ServeHTTP(w,r)
 })
}
