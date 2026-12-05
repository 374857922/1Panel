package helper

import (
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/1Panel-dev/1Panel/core/init/session/psession"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	terminalsession "github.com/1Panel-dev/1Panel/core/utils/terminal_session"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/init/proxy"
	"github.com/1Panel-dev/1Panel/core/utils/ssh"
	"github.com/gin-gonic/gin"
)

type multiNodeHelper struct{}

func NewIMultiNodeProvider() *multiNodeHelper {
	return &multiNodeHelper{}
}

func (m *multiNodeHelper) Proxy(c *gin.Context, currentNode string) {
	if currentNode != "local" && currentNode != "" {
		m.proxyFleetNode(c,currentNode)
		return
	}
	defer func() {
		if err := recover(); err != nil && err != http.ErrAbortHandler {
			global.LOG.Debug(err)
		}
	}()
	proxy.LocalAgentProxy.ServeHTTP(c.Writer, c.Request)
	c.Abort()
}

func (m *multiNodeHelper) proxyFleetNode(c *gin.Context,nodeName string){
	deny:=func(status int,message string){c.AbortWithStatusJSON(status,gin.H{"code":status,"message":message})}
	if c.Request.TLS==nil||global.CONF.Base.IsDemo||c.GetHeader("Authorization")!=""||c.GetBool("API_AUTH")||c.GetBool("MCP_API_AUTH"){deny(http.StatusForbidden,"remote Fleet access requires an interactive administrator session");return}
	value,ok:=c.Get(psession.GinContextSessionUserKey)
	user,valid:=value.(psession.SessionUser)
	if !ok||!valid||user.ID!=psession.SuperAdminSessionUserID{deny(http.StatusForbidden,"Fleet administrator session required");return}
	if global.DB==nil{deny(http.StatusServiceUnavailable,"Fleet registry unavailable");return}
	ctx:=c.Request.Context()
	store:=registry.NewManagement(global.DB)
	node,err:=store.GetApprovedByName(ctx,nodeName)
	if err!=nil{deny(http.StatusForbidden,"Fleet node is not approved");return}
	cp:=os.Getenv("1PANEL_FLEET_CONTROL_PLANE_ID")
	dir:=os.Getenv("1PANEL_FLEET_CA_DIR")
	ca,err:=fleet.LoadStoredCA(dir,cp,time.Now())
	if err!=nil||ca==nil{deny(http.StatusServiceUnavailable,"Fleet CA unavailable");return}
	credential,err:=store.GetCertificate(ctx,node.ID)
	if err!=nil{deny(http.StatusConflict,"Fleet node certificate unavailable");return}
	endpoint,err:=fleet.ParseAgentEndpoint(node.Endpoint)
	if err!=nil||endpoint.URL()!=node.Endpoint||fleet.VerifyAgentCertificate(credential.Certificate,ca.CertificatePEM(),cp,node.ID,endpoint.Address(),time.Now())!=nil{deny(http.StatusConflict,"Fleet node certificate invalid");return}
	fingerprint,err:=fleet.CertificateFingerprint(credential.Certificate)
	if err!=nil||fingerprint!=credential.Fingerprint||store.AuthorizeAgentPeer(ctx,node.ID,fingerprint)!=nil{deny(http.StatusConflict,"Fleet node is disabled or revoked");return}
	if _,err=fleet.PrepareCoreClient(dir,cp,node.ID,ca,time.Now().UTC().Truncate(time.Second));err!=nil{deny(http.StatusServiceUnavailable,"Fleet client credential unavailable");return}
	cert,key,err:=fleet.LoadCoreClient(dir,cp,node.ID,ca.CertificatePEM(),time.Now())
	if err!=nil{deny(http.StatusServiceUnavailable,"Fleet client credential unavailable");return}
	client,err:=fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(),cert,key,cp,node.ID,endpoint,store.AuthorizeAgentPeer)
	if err!=nil{deny(http.StatusBadGateway,"Fleet transport unavailable");return}
	defer client.CloseIdleConnections()
	if fleet.TerminalRoute(c.Request.Method,c.Request.URL){
		// Identity comes only from the verified browser session, never from
		// client-supplied forwarded headers. The native Agent renews its
		// 90-second lease on the existing 60-second revalidation cycle.
		identity,ok:=terminalsession.FromContext(c)
		terminalsession.ClearForwardedHeaders(c)
		if !ok{deny(http.StatusForbidden,"Fleet terminal session required");return}
		identity.AuthLeaseUntil=time.Now().Add(90*time.Second)
		terminalsession.SetForwardedHeaders(c,identity)
		fleet.ProxyTerminalRequest(c.Writer,c.Request,client,endpoint)
		c.Abort()
		return
	}
	if err=fleet.ProxyPanelRequest(c.Writer,c.Request,client,endpoint);err!=nil{global.LOG.Warnf("Fleet panel proxy failed for node %s: %v",node.Name,err)}
	c.Abort()
}

func (m *multiNodeHelper) ProxyDocker(proxyURL string) error { return nil }

func (m *multiNodeHelper) UpdateGroup(name string, group, newGroup uint) error { return nil }

func (m *multiNodeHelper) CheckBackupUsed(name string) error { return nil }

func (m *multiNodeHelper) LoadRequestTransport() *http.Transport {
	return &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: (&net.Dialer{
			Timeout:   60 * time.Second,
			KeepAlive: 60 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		IdleConnTimeout:       15 * time.Second,
	}
}

func (m *multiNodeHelper) LoadNodeInfo(currentNode string) (*ssh.ConnInfo, string, error) {
	return nil, "", nil
}

func (m *multiNodeHelper) Sync(dataType string) error { return nil }

func (m *multiNodeHelper) AutoUpgradeWithMaster() {}
