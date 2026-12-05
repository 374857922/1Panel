//go:build linux && !xpack && !enterprise

package helper

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"path"
	"time"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/init/session/psession"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	terminalsession "github.com/1Panel-dev/1Panel/core/utils/terminal_session"
	"github.com/gin-gonic/gin"
)

func (m *multiNodeHelper) proxyFleetNode(c *gin.Context, nodeName string) {
	deny := func(status int, message string) {
		c.AbortWithStatusJSON(status, gin.H{"code": status, "message": message})
	}
	if c.Request.TLS == nil || global.CONF.Base.IsDemo || c.GetHeader("Authorization") != "" || c.GetBool("API_AUTH") || c.GetBool("MCP_API_AUTH") {
		deny(http.StatusForbidden, "remote Fleet access requires an interactive administrator session")
		return
	}
	value, ok := c.Get(psession.GinContextSessionUserKey)
	user, valid := value.(psession.SessionUser)
	if !ok || !valid || user.ID != psession.SuperAdminSessionUserID {
		deny(http.StatusForbidden, "Fleet administrator session required")
		return
	}
	if global.DB == nil {
		deny(http.StatusServiceUnavailable, "Fleet registry unavailable")
		return
	}
	// These endpoints are reserved for the typed Core guard workflow;
	// a browser must not be able to apply or confirm a lease directly.
	clean:=path.Clean(c.Request.URL.Path)
	if clean=="/api/v2/hosts/network/guarded"||strings.HasPrefix(clean,"/api/v2/hosts/network/guarded/"){
		deny(http.StatusForbidden,"use the Fleet guarded network workflow")
		return
	}
	entry, err := fleetProxyClients.client(c.Request.Context(), global.DB, nodeName)
	if err != nil {
		deny(err.status, err.message)
		return
	}
	store := registry.NewManagement(entry.key.db)
	expectedID, valid := fleet.NativeRequestIdentity(c.Request)
	if !valid || store.CheckNativeProxyIdentity(c.Request.Context(), nodeName, entry.key.target, expectedID) != nil {
		deny(http.StatusConflict, "Fleet node identity changed; reselect the target node")
		return
	}
	watch, stop := fleet.WatchAuthorization(c.Request.Context(), 5*time.Second, func(ctx context.Context) error {
		current, err := store.GetNativeProxyTarget(ctx, nodeName)
		if err != nil || current != entry.key.target {
			return fleet.ErrPeerDenied
		}
		return nil
	})
	defer stop()
	request := c.Request.WithContext(watch)
	if fleet.TerminalRoute(c.Request.Method, c.Request.URL) {
		// Identity comes only from the verified browser session, never from
		// client-supplied forwarded headers. The native Agent renews its
		// 90-second lease on the existing 60-second revalidation cycle.
		identity, ok := terminalsession.FromContext(c)
		terminalsession.ClearForwardedHeaders(c)
		if !ok {
			deny(http.StatusForbidden, "Fleet terminal session required")
			return
		}
		identity.AuthLeaseUntil = time.Now().Add(90 * time.Second)
		terminalsession.SetForwardedHeaders(c, identity)
		fleet.ProxyTerminalRequest(c.Writer, request, entry.client, entry.endpoint)
		c.Abort()
		return
	}
	if err := fleet.ProxyPanelRequest(c.Writer, request, entry.client, entry.endpoint); err != nil && !errors.Is(err, fleet.ErrCircuitOpen) && watch.Err() == nil {
		global.LOG.Warnf("Fleet panel proxy failed for node %s: %v", nodeName, err)
	}
	c.Abort()
}
