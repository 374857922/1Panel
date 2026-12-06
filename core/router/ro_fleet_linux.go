//go:build linux && !xpack && !enterprise

package router

import (
	"errors"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/app/auth"
	"github.com/1Panel-dev/1Panel/core/constant"
	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/init/session/psession"
	"github.com/1Panel-dev/1Panel/core/middleware"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/adminapi"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/1Panel-dev/1Panel/core/utils/xpack/helper"
	"github.com/gin-gonic/gin"
)

type FleetRouter struct{}

func (FleetRouter) InitRouter(group *gin.RouterGroup){
	if global.DB==nil{return}
	r:=group.Group("fleet")
	r.Use(middleware.SessionAuth(),middleware.PasswordExpired())
	adminapi.API{Store:registry.NewManagement(global.DB),Authorize:fleetAdmin,LoadCA:loadFleetCA,OnHealthEvent:helper.ReportFleetHealth,ReleaseOffline:global.CONF.Base.IsOffline||fleet.Env("RELEASE_OFFLINE")=="true",FileJobsEnabled:fleet.Env("MONITOR")=="true",TaskSchedulerEnabled:fleet.Env("MONITOR")=="true"&&fleet.Env("TASK_SCHEDULER")=="true",
		LoadCandidateCA:func()(string,*fleet.CertificateAuthority,error){
			cp,dir:=fleet.Env("CONTROL_PLANE_ID"),fleet.Env("CA_NEXT_DIR")
			if dir==""||dir==fleet.Env("CA_DIR"){return cp,nil,fleet.ErrInvalidCA}
			ca,err:=fleet.LoadStoredCA(dir,cp,time.Now())
			return cp,ca,err
		},
		PrepareCandidateClient:func(cp,node string,ca *fleet.CertificateAuthority)([]byte,error){
			return fleet.PrepareCoreClient(fleet.Env("CA_NEXT_DIR"),cp,node,ca,time.Now().UTC().Truncate(time.Second))
		},
		LoadCandidateClient:func(cp,node string,roots []byte)([]byte,[]byte,error){
			return fleet.LoadCoreClient(fleet.Env("CA_NEXT_DIR"),cp,node,roots,time.Now())
		},
		PrepareClient:func(cp,node string,ca *fleet.CertificateAuthority)([]byte,error){
			return fleet.PrepareCoreClient(fleet.Env("CA_DIR"),cp,node,ca,time.Now().UTC().Truncate(time.Second))
		},
		LoadClient:func(cp,node string,roots []byte)([]byte,[]byte,error){
			_,ca,err:=loadFleetCA()
			if err!=nil{return nil,nil,err}
			if _,err=fleet.PrepareCoreClient(fleet.Env("CA_DIR"),cp,node,ca,time.Now().UTC().Truncate(time.Second));err!=nil{return nil,nil,err}
			return fleet.LoadCoreClient(fleet.Env("CA_DIR"),cp,node,roots,time.Now())
		},
	}.Register(r)
	nodeRoutes:=group.Group("nodes").Use(middleware.SessionAuth(),middleware.PasswordExpired())
	nodeRoutes.POST("list",listFleetNodeOptions)
}

func fleetAdmin(c *gin.Context)(string,error){
	denied:=errors.New("Fleet administrator session required")
	if c.Request.TLS==nil||global.CONF.Base.IsDemo||c.GetHeader("Authorization")!=""||c.GetBool("MCP_API_AUTH"){return "",denied}
	user,err:=auth.RequireAPIKeySession(c)
	if err!=nil||user.ID!=psession.SuperAdminSessionUserID{return "",denied}
	if c.Request.Method!=http.MethodGet && !global.SESSION.CheckCSRFToken(c,c.GetHeader(constant.CSRFHeaderName)){return "",denied}
	return user.Name,nil
}

func loadFleetCA()(string,*fleet.CertificateAuthority,error){
	id:=fleet.Env("CONTROL_PLANE_ID")
	dir:=fleet.Env("CA_DIR")
	ca,err:=fleet.LoadStoredCA(dir,id,time.Now())
	return id,ca,err
}

func fleetGroups() []CommonRouter{return []CommonRouter{&FleetRouter{}}}


// listFleetNodeOptions supplies the existing 1Panel node-selector contract
// for community Fleet nodes. Only the super-admin can enumerate remote hosts.
func listFleetNodeOptions(c *gin.Context){
	if _,err:=fleetAdmin(c);err!=nil{c.AbortWithStatusJSON(http.StatusForbidden,gin.H{"code":403,"message":"FLEET_PERMISSION_DENIED"});return}
	if global.DB==nil{c.AbortWithStatusJSON(http.StatusServiceUnavailable,gin.H{"code":503,"message":"FLEET_UNAVAILABLE"});return}
	store:=registry.NewManagement(global.DB)
	items:=make([]gin.H,0,16)
	items=append(items,gin.H{"id":"local","name":"local","addr":"127.0.0.1","status":"Healthy","version":"","isXpack":false,"isBound":true,"groupBelong":"local"})
	after:=""
	for page:=0;page<3;page++{
		nodes,err:=store.List(c.Request.Context(),registry.Search{After:after,State:registry.Approved,Limit:100})
		if err!=nil{c.AbortWithStatusJSON(500,gin.H{"code":500,"message":"FLEET_INTERNAL_ERROR"});return}
		for _,node:=range nodes{
			health,err:=store.Health(c.Request.Context(),node.ID)
			if err!=nil{continue}
			hasPanelProxy:=false
			if health.Health!=nil{for _,capability:=range health.Health.Capabilities{if capability=="panel-proxy"{hasPanelProxy=true}}}
			status:="Unhealthy"
			if health.Connectivity=="online"{status="Healthy"}
			items=append(items,gin.H{"id":node.ID,"name":node.Name,"addr":node.Endpoint,"status":status,"version":"","isXpack":false,"isBound":hasPanelProxy,"groupBelong":node.Group,"group":node.Group,"displayName":node.DisplayName,"remark":node.Remark,"isFavorite":false})
		}
		if len(nodes)<100{break}
		after=nodes[len(nodes)-1].ID
	}
	c.JSON(200,gin.H{"code":200,"data":items})
}
