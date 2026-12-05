package v2

import (
	"context"
	"net/http"
	"time"
	"github.com/1Panel-dev/1Panel/agent/app/api/v2/helper"
	"github.com/1Panel-dev/1Panel/agent/app/dto"
	"github.com/1Panel-dev/1Panel/agent/app/service"
	"github.com/gin-gonic/gin"
)
func(b *BaseApi) PreviewFirewallRollback(c *gin.Context){
	c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,16<<10)
	var req dto.FirewallRuleUpdate
	if helper.CheckBindAndValidate(&req,c)!=nil{return}
	ctx,cancel:=context.WithTimeout(c.Request.Context(),30*time.Second);defer cancel()
	report,err:=service.PreviewFirewallRollback(ctx,req)
	if err!=nil{handleFirewallRuleError(c,err);return}
	helper.SuccessWithData(c,report)
}
