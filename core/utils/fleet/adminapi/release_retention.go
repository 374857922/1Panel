package adminapi
import(
 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/gin-gonic/gin"
)
func(a API)retentionContext(c *gin.Context)(fleet.UpgradeQueue,string,map[string]bool,func(),error){
 q,e:=localUpgradeQueue();if e!=nil{return q,"",nil,nil,e}
 current,refs,release,e:=q.RetentionReferences();if e!=nil{return q,"",nil,nil,e}
 tasks,e:=a.Store.ReleaseTaskReferences(c.Request.Context())
 if e!=nil{release();return q,"",nil,nil,e}
 for id:=range tasks{refs[id]=true}
 return q,current,refs,release,nil
}
func(a API)releaseRetention(c *gin.Context){
 if !coreMaintenanceGate.TryLock(){fail(c,409,"FLEET_MANAGEMENT_BUSY");return};defer coreMaintenanceGate.Unlock()
 q,current,refs,release,e:=a.retentionContext(c);if e!=nil{fail(c,409,"FLEET_RELEASE_RETENTION_UNAVAILABLE");return};defer release()
 rows,e:=q.Cache.RetentionPlan(current,refs);if e!=nil{fail(c,409,"FLEET_RELEASE_RETENTION_UNAVAILABLE");return};ok(c,rows)
}
func(a API)retireRelease(c *gin.Context){
 var req struct{Confirm bool `json:"confirm"`}
 if !read(c,&req){return};if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 q,current,refs,release,e:=a.retentionContext(c);if e!=nil{fail(c,409,"FLEET_RELEASE_RETENTION_UNAVAILABLE");return};defer release()
 if e=q.Cache.Retire(c.Request.Context(),c.Param("digest"),current,refs);e!=nil{fail(c,409,"FLEET_RELEASE_PROTECTED_OR_RETIRE_FAILED");return};ok(c,nil)
}
