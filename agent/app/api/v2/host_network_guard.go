package v2

import (
	"github.com/1Panel-dev/1Panel/agent/app/api/v2/helper"
	"github.com/1Panel-dev/1Panel/agent/app/dto"
	"github.com/gin-gonic/gin"
)

type guardedAddress struct{
	Token string `json:"token" validate:"required"`
	Remove bool `json:"remove"`
	Change dto.HostNetworkAddressChange `json:"change"`
}
type guardedRoute struct{
	Token string `json:"token" validate:"required"`
	Remove bool `json:"remove"`
	Change dto.HostNetworkRouteChange `json:"change"`
}
func(b *BaseApi) GuardedHostNetworkAddress(c *gin.Context){
	var req guardedAddress
	if helper.CheckBindAndValidate(&req,c)!=nil{return}
	if err:=hostNetworkService.UpdateAddressGuarded(req.Change,req.Remove,req.Token);err!=nil{helper.InternalServer(c,err);return}
	helper.Success(c)
}
func(b *BaseApi) GuardedHostNetworkRoute(c *gin.Context){
	var req guardedRoute
	if helper.CheckBindAndValidate(&req,c)!=nil{return}
	if err:=hostNetworkService.UpdateRouteGuarded(req.Change,req.Remove,req.Token);err!=nil{helper.InternalServer(c,err);return}
	helper.Success(c)
}
func(b *BaseApi) ConfirmHostNetworkGuard(c *gin.Context){
	var req struct{Token string `json:"token" validate:"required"`}
	if helper.CheckBindAndValidate(&req,c)!=nil{return}
	if err:=hostNetworkService.ConfirmNetworkGuard(req.Token);err!=nil{helper.InternalServer(c,err);return}
	helper.Success(c)
}
