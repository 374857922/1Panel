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

type guardedFirewallUpdateRequest struct {
	Token  string                 `json:"token" validate:"required"`
	Update dto.FirewallRuleUpdate `json:"update" validate:"required"`
}

func (b *BaseApi) PreviewFirewallRollback(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var req dto.FirewallRuleUpdate
	if helper.CheckBindAndValidate(&req, c) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	report, err := service.PreviewFirewallRollback(ctx, req)
	if err != nil {
		handleFirewallRuleError(c, err)
		return
	}
	helper.SuccessWithData(c, report)
}

func (b *BaseApi) GuardedUpdateFirewallRule(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var req guardedFirewallUpdateRequest
	if helper.CheckBindAndValidate(&req, c) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	report, err := service.ApplyFirewallRuleGuarded(ctx, req.Update, req.Token)
	if err != nil {
		handleFirewallRuleError(c, err)
		return
	}
	helper.SuccessWithData(c, report)
}

func (b *BaseApi) ConfirmFirewallGuard(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var req struct {
		Token string `json:"token" validate:"required"`
	}
	if helper.CheckBindAndValidate(&req, c) != nil {
		return
	}
	if err := service.ConfirmFirewallGuard(req.Token); err != nil {
		helper.InternalServer(c, err)
		return
	}
	helper.Success(c)
}
