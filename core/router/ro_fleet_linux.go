//go:build linux && !xpack && !enterprise

package router

import (
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/1Panel-dev/1Panel/core/app/auth"
	"github.com/1Panel-dev/1Panel/core/constant"
	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/init/session/psession"
	"github.com/1Panel-dev/1Panel/core/middleware"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/adminapi"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

type FleetRouter struct{}

func (FleetRouter) InitRouter(group *gin.RouterGroup){
	if global.DB==nil{return}
	r:=group.Group("fleet")
	r.Use(middleware.SessionAuth(),middleware.PasswordExpired())
	adminapi.API{Store:registry.NewManagement(global.DB),Authorize:fleetAdmin,LoadCA:loadFleetCA,
		PrepareClient:func(cp,node string,ca *fleet.CertificateAuthority)([]byte,error){
			return fleet.PrepareCoreClient(os.Getenv("1PANEL_FLEET_CA_DIR"),cp,node,ca,time.Now().UTC().Truncate(time.Second))
		},
		LoadClient:func(cp,node string,roots []byte)([]byte,[]byte,error){
			return fleet.LoadCoreClient(os.Getenv("1PANEL_FLEET_CA_DIR"),cp,node,roots,time.Now())
		},
	}.Register(r)
}

func fleetAdmin(c *gin.Context)(string,error){
	denied:=errors.New("Fleet administrator session required")
	if global.CONF.Base.IsDemo||c.GetHeader("Authorization")!=""||c.GetBool("MCP_API_AUTH"){return "",denied}
	user,err:=auth.RequireAPIKeySession(c)
	if err!=nil||user.ID!=psession.SuperAdminSessionUserID{return "",denied}
	if c.Request.Method!=http.MethodGet && !global.SESSION.CheckCSRFToken(c,c.GetHeader(constant.CSRFHeaderName)){return "",denied}
	return user.Name,nil
}

func loadFleetCA()(string,*fleet.CertificateAuthority,error){
	id:=os.Getenv("1PANEL_FLEET_CONTROL_PLANE_ID")
	dir:=os.Getenv("1PANEL_FLEET_CA_DIR")
	ca,err:=fleet.LoadStoredCA(dir,id,time.Now())
	return id,ca,err
}

func fleetGroups() []CommonRouter{return []CommonRouter{&FleetRouter{}}}
