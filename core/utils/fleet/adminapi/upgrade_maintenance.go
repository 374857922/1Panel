package adminapi

import(
 "sync"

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
  active,e:=q.MaintenancePending()
  if active||e!=nil{coreMaintenanceGate.RUnlock();return nil,registry.ErrStateConflict}
 }
 return coreMaintenanceGate.RUnlock,nil
}
