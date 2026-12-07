// Package adminapi exposes the administrator-mediated Fleet management API.
// No anonymous registration or Agent transport endpoints are installed here.
package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

type Authorize func(*gin.Context) (string,error)
type LoadCA func() (string,*fleet.CertificateAuthority,error)

type API struct {
	Store *registry.Management
	FileJobsEnabled bool
	TaskSchedulerEnabled bool
	ReleaseOffline bool
	Authorize Authorize
	LoadCA LoadCA
	LoadCandidateCA LoadCA
	PrepareCandidateClient func(string,string,*fleet.CertificateAuthority)([]byte,error)
	LoadCandidateClient func(string,string,[]byte)([]byte,[]byte,error)
	OnHealthEvent func(string,string,time.Time)
	PrepareClient func(string,string,*fleet.CertificateAuthority)([]byte,error)
	LoadClient func(string,string,[]byte)([]byte,[]byte,error)
}

func (a API) Register(g *gin.RouterGroup){
	g.Use(a.guard)
	g.POST("/enrollments",a.issue)
	g.GET("/enrollments",a.invitations)
	g.POST("/enrollments/consume",a.consume)
	g.POST("/enrollments/ssh",a.quickEnrollSSH)
	g.GET("/enrollments/ssh/transactions",a.sshTransactions)
	g.POST("/enrollments/ssh/transactions/:id/abandon",a.abandonSSHTransaction)
	g.POST("/enrollments/:id/revoke",a.revokeInvitation)
	g.GET("/summary",a.summary)
	g.GET("/groups",a.groups)
	g.GET("/nodes",a.list)
	g.POST("/batch",a.batchNodes)
	g.GET("/nodes/:id",a.detail)
	g.POST("/nodes/:id/approve",a.approve)
	g.PATCH("/nodes/:id",a.metadata)
	g.POST("/nodes/:id/disable",a.disable)
	g.POST("/nodes/:id/enable",a.enable)
	g.POST("/nodes/:id/revoke",a.revoke)
	g.DELETE("/nodes/:id",a.remove)
	g.POST("/nodes/:id/certificate",a.issueCert)
	g.POST("/nodes/:id/certificate/rotate",a.rotateCert)
	g.POST("/nodes/:id/certificate/rotate/commit",a.commitCertRotation)
	g.GET("/nodes/:id/certificate",a.certificate)
	g.GET("/audit",a.audit)
	g.GET("/health/alerts",a.healthAlerts)
	g.GET("/operations",a.operationPage)
	g.POST("/tasks",a.enqueueScheduledTasks)
	g.POST("/task-policies",a.createTaskPolicy)
	g.GET("/task-policies",a.taskPolicies)
	g.POST("/task-policies/:id/stop",a.stopTaskPolicy)
	g.GET("/tasks",a.scheduledTasks)
	g.GET("/tasks/:id/release-events",a.releaseTaskEvents)
	g.POST("/tasks/:id/cancel",a.cancelScheduledTask)
	g.POST("/tasks/:id/acknowledge",a.acknowledgeScheduledTask)
	g.POST("/nodes/:id/pairing",a.pairing)
	g.POST("/nodes/:id/probe",a.probe)
	g.GET("/nodes/:id/health",a.healthStatus)
	g.GET("/nodes/:id/docker/containers",a.containers)
	g.POST("/nodes/:id/docker/action",a.containerAction)
	g.GET("/nodes/:id/operations",a.operations)
	g.POST("/nodes/:id/operations/:operation/reconcile",a.reconcileNativeTask)
	g.GET("/nodes/:id/metrics",a.metrics)
	g.POST("/nodes/:id/network/change",a.guardedNetworkChange)
	g.POST("/nodes/:id/firewall/rule",a.guardedFirewallRuleUpdate)
	g.GET("/inventory/containers",a.containerInventory)
	g.GET("/inventory/apps",a.appInventory)
	g.GET("/inventory/backups",a.backupInventory)
	g.GET("/nodes/:id/backups/policies/:policy/runs",a.backupRuns)
	g.POST("/nodes/:id/backups/policies/:policy/status",a.updateBackupPolicyStatus)
	g.POST("/nodes/:id/backups/policies/:policy/update",a.updateBackupPolicy)
	g.POST("/nodes/:id/backups/policies/:policy/delete",a.deleteBackupPolicy)
	g.GET("/inventory/resources",a.resourceInventory)
	g.GET("/inventory/metrics",a.metricSeries)
	g.GET("/inventory/certificates", a.certificateInventory)
	g.GET("/ca/rollouts",a.caRollouts)
	g.POST("/ca/rollouts",a.beginCARollout)
	g.GET("/ca/rollouts/:id/nodes",a.caRolloutNodes)
	g.GET("/ca/rollouts/:id/readiness",a.caRolloutReadiness)
	g.POST("/ca/rollouts/:id/cancel",a.cancelCARollout)
	g.POST("/ca/rollouts/:id/nodes/:node/stage",a.stageCARollout)
	g.POST("/ca/rollouts/:id/nodes/:node/probe",a.probeCARollout)
	g.POST("/batch/docker/action",a.batchDockerAction)
	g.POST("/batch/docker/platform",a.imagePlatformCheck)
	g.POST("/batch/native",a.batchNative)
	g.POST("/batch/agent/upgrade",a.batchAgentUpgrade)
	g.GET("/releases",a.releaseStatus)
	g.GET("/releases/retention",a.releaseRetention)
	g.POST("/releases/:digest/retire",a.retireRelease)
	g.GET("/releases/online",a.onlineReleases)
	g.POST("/releases/upload",a.uploadRelease)
	g.GET("/releases/partials",a.releasePartials)
	g.POST("/releases/resume",a.beginReleaseUpload)
	g.POST("/releases/resume/:digest/chunk/:offset",a.releaseUploadChunk)
	g.POST("/releases/resume/:digest/finish",a.finishReleaseUpload)
	g.POST("/releases/resume/:digest/discard",a.discardReleaseUpload)
	g.POST("/releases/download",a.downloadRelease)
	g.POST("/releases/:digest/agent-upgrade",a.cachedAgentUpgrade)
	g.POST("/releases/:digest/distribute",a.distributeRelease)
	g.POST("/releases/:digest/queue-distribution",a.queueReleaseDistribution)
	g.POST("/releases/:digest/queue-install",a.queueReleaseInstall)
	g.POST("/releases/:digest/local-install",a.queueLocalReleaseInstall)
	g.GET("/releases/local-jobs",a.localReleaseJobs)
	g.GET("/releases/alerts",a.releaseAlerts)
	g.GET("/releases/local-jobs/:id/events",a.localReleaseEvents)
	g.POST("/transfer/file",a.transferFile)
	g.GET("/transfer/file/jobs/:id",a.fileJob)
	g.POST("/transfer/file/jobs/:id/cancel",a.cancelFileJob)
	g.POST("/transfer/file/jobs/:id/resume",a.resumeFileJob)
}

func (a API) guard(c *gin.Context){
	c.Header("Cache-Control","no-store")
	c.Header("X-Content-Type-Options","nosniff")
	if a.Authorize==nil || a.Store==nil{fail(c,503,"FLEET_UNAVAILABLE");return}
	actor,err:=a.Authorize(c)
	if err!=nil||actor==""{fail(c,403,"FLEET_PERMISSION_DENIED");return}
	// All Fleet requests require actual TLS
	// at Core. Untrusted forwarded-proto headers do not establish TLS.
	if c.Request.TLS==nil{
		fail(c,403,"FLEET_HTTPS_REQUIRED");return
	}
	if c.Request.Method!=http.MethodGet && c.Request.URL.RawQuery!=""{fail(c,400,"FLEET_INVALID_INPUT");return}
	c.Set("fleet.actor",actor)
	// Local installation is exclusive with managed writes and workers.
	// Read-only Fleet views (including job status) remain accessible.
	if c.Request.Method!=http.MethodGet{
		if strings.HasSuffix(c.FullPath(),"/:digest/local-install")||strings.HasSuffix(c.FullPath(),"/:digest/retire"){
			if !coreMaintenanceGate.TryLock(){fail(c,409,"FLEET_MANAGEMENT_BUSY");return}
			defer coreMaintenanceGate.Unlock()
		}else{
			release,e:=enterFleetWork();if e!=nil{fail(c,503,"FLEET_MAINTENANCE_PENDING");return}
			defer release()
		}
	}
	budget:=10*time.Second
	if strings.HasSuffix(c.FullPath(),"/inventory/apps")||strings.HasSuffix(c.FullPath(),"/inventory/backups"){budget=45*time.Second}
	if strings.Contains(c.FullPath(),"/backups/policies/:policy/"){budget=45*time.Second}
	if strings.HasSuffix(c.FullPath(),"/network/change")||strings.HasSuffix(c.FullPath(),"/firewall/rule"){budget=3*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/enrollments/ssh"){budget=5*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/docker/action")||strings.HasSuffix(c.FullPath(),"/batch/docker/action"){budget=90*time.Second}
	if strings.HasSuffix(c.FullPath(),"/batch/native")||strings.HasSuffix(c.FullPath(),"/transfer/file"){budget=30*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/batch/agent/upgrade")||strings.HasSuffix(c.FullPath(),"/:digest/agent-upgrade"){budget=90*time.Minute}
	if strings.Contains(c.FullPath(),"/releases/resume"){budget=2*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/releases/upload")||strings.HasSuffix(c.FullPath(),"/releases/download"){budget=20*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/:digest/distribute"){budget=90*time.Minute}
	if strings.HasSuffix(c.FullPath(),"/batch/docker/platform"){budget=3*time.Minute}
	ctx,cancel:=context.WithTimeout(c.Request.Context(),budget)
	defer cancel()
	c.Request=c.Request.WithContext(ctx)
	c.Next()
}

func actor(c *gin.Context)string{return c.GetString("fleet.actor")}
func ok(c *gin.Context,data any){c.JSON(200,gin.H{"code":200,"data":data})}
func fail(c *gin.Context,status int,code string){c.AbortWithStatusJSON(status,gin.H{"code":status,"message":code})}
func result(c *gin.Context,data any,err error){
	switch {
	case err==nil:ok(c,data)
	case errors.Is(err,registry.ErrInvalidInput),errors.Is(err,fleet.ErrInvalidCSR),errors.Is(err,fleet.ErrInvalidCertificate):fail(c,400,"FLEET_INVALID_INPUT")
	case errors.Is(err,registry.ErrInvitationUnavailable):fail(c,409,"FLEET_INVITATION_UNAVAILABLE")
	case errors.Is(err,registry.ErrStateConflict):fail(c,409,"FLEET_STATE_CONFLICT")
	case errors.Is(err,registry.ErrNotFound):fail(c,404,"FLEET_NOT_FOUND")
	default:fail(c,500,"FLEET_INTERNAL_ERROR")
	}
}

func read(c *gin.Context,dst any)bool{
	mt,_,err:=mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err!=nil||mt!="application/json"{fail(c,415,"FLEET_JSON_REQUIRED");return false}
	c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,96<<10)
	data,err:=io.ReadAll(c.Request.Body)
	if err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return false}
	data=bytes.TrimSpace(data)
	if len(data)==0||data[0]!='{'{fail(c,400,"FLEET_INVALID_INPUT");return false}
	dec:=json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err:=dec.Decode(dst);err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return false}
	var extra any
	if err:=dec.Decode(&extra);err!=io.EOF{fail(c,400,"FLEET_INVALID_INPUT");return false}
	return true
}
func limit(c *gin.Context)(int,bool){
	s:=c.DefaultQuery("limit","50")
	n,err:=strconv.Atoi(s)
	if err!=nil||n<1||n>100{fail(c,400,"FLEET_INVALID_INPUT");return 0,false}
	return n,true
}

func (a API) issue(c *gin.Context){
	var v struct{Name string `json:"name"`;Endpoint string `json:"endpoint"`;ExpiresInSeconds int `json:"expiresInSeconds"`}
	if !read(c,&v){return}
	if v.ExpiresInSeconds<60||v.ExpiresInSeconds>900{fail(c,400,"FLEET_INVALID_INPUT");return}
	i,err:=a.Store.Issue(c.Request.Context(),actor(c),v.Name,v.Endpoint,time.Duration(v.ExpiresInSeconds)*time.Second)
	result(c,i,err)
}
func (a API) invitations(c *gin.Context){
	n,yes:=limit(c);if !yes{return}
	v,err:=a.Store.ListInvitations(c.Request.Context(),c.Query("after"),n)
	result(c,v,err)
}
func (a API) consume(c *gin.Context){
	var v struct{Token string `json:"token"`;CSR string `json:"csr"`}
	if !read(c,&v){return}
	n,err:=a.Store.Consume(c.Request.Context(),actor(c),v.Token,[]byte(v.CSR))
	result(c,n,err)
}
func (a API) revokeInvitation(c *gin.Context){result(c,nil,a.Store.RevokeInvitation(c.Request.Context(),actor(c),c.Param("id")))}
func (a API) list(c *gin.Context) {
	n, yes := limit(c)
	if !yes {
		return
	}
	v, err := a.Store.List(c.Request.Context(), registry.Search{
		After: c.Query("after"), State: c.Query("state"), Group: c.Query("group"),
		Query: c.Query("q"), Connectivity: c.Query("connectivity"), Limit: n,
	})
	result(c, v, err)
}
func (a API) groups(c *gin.Context) {
	v, err := a.Store.Groups(c.Request.Context())
	result(c, v, err)
}
func (a API) summary(c *gin.Context) {
	v, err := a.Store.Summary(c.Request.Context())
	result(c, v, err)
}
func (a API) detail(c *gin.Context) {
	v, err := a.Store.Get(c.Request.Context(), c.Param("id"))
	if err == nil {
		v.Connectivity = registry.Connectivity(v, time.Now())
	}
	result(c, v, err)
}
func (a API) approve(c *gin.Context){
	var v struct{Fingerprint string `json:"fingerprint"`}
	if !read(c,&v){return}
	result(c,nil,a.Store.Approve(c.Request.Context(),actor(c),c.Param("id"),v.Fingerprint))
}
func (a API) metadata(c *gin.Context){
	var v struct{
		DisplayName *string `json:"displayName"`
		Group *string `json:"group"`
		Remark *string `json:"remark"`
	}
	if !read(c,&v){return}
	if v.DisplayName==nil||v.Group==nil||v.Remark==nil{fail(c,400,"FLEET_INVALID_INPUT");return}
	result(c,nil,a.Store.UpdateMetadata(c.Request.Context(),actor(c),c.Param("id"),registry.Metadata{DisplayName:*v.DisplayName,Group:*v.Group,Remark:*v.Remark}))
}
func (a API) disable(c *gin.Context){result(c,nil,a.Store.SetEnabled(c.Request.Context(),actor(c),c.Param("id"),false))}
func (a API) enable(c *gin.Context){result(c,nil,a.Store.SetEnabled(c.Request.Context(),actor(c),c.Param("id"),true))}
func (a API) revoke(c *gin.Context){result(c,nil,a.Store.Revoke(c.Request.Context(),actor(c),c.Param("id")))}
func (a API) remove(c *gin.Context){result(c,nil,a.Store.DeleteRevoked(c.Request.Context(),actor(c),c.Param("id")))}
func (a API) issueCert(c *gin.Context){
	if a.LoadCA==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	id,ca,err:=a.LoadCA()
	if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	cert,err:=a.Store.IssueCertificate(c.Request.Context(),actor(c),c.Param("id"),id,ca,90*24*time.Hour)
	if err!=nil{result(c,nil,err);return}
	ok(c,gin.H{"certificate":string(cert),"ca":string(ca.CertificatePEM()),"controlPlaneId":id})
}
func (a API) certificate(c *gin.Context){
	if a.LoadCA==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	id,ca,err:=a.LoadCA()
	if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	v,err:=a.Store.GetCertificate(c.Request.Context(),c.Param("id"))
	if err!=nil{result(c,nil,err);return}
	node,err:=a.Store.Get(c.Request.Context(),c.Param("id"))
	if err!=nil{result(c,nil,err);return}
	target, err := fleet.ParseAgentEndpoint(node.Endpoint)
	if err != nil || target.URL() != node.Endpoint {
		fail(c, 409, "FLEET_CERTIFICATE_INVALID")
		return
	}
	verifyAt := time.Now()
	expired := !verifyAt.Before(v.NotAfter)
	if expired {
		// Inspect the installed pin at the end of its signed lifetime. Only
		// this metadata endpoint accepts expired leaves for rotation recovery.
		verifyAt = v.NotAfter.Add(-time.Nanosecond)
	}
	fingerprint, err := fleet.CertificateFingerprint(v.Certificate)
	if err != nil || fingerprint != v.Fingerprint ||
		fleet.VerifyAgentCertificate(v.Certificate, ca.CertificatePEM(), id, node.ID, target.Address(), verifyAt) != nil {
		fail(c, 409, "FLEET_CERTIFICATE_INVALID")
		return
	}
	ok(c, gin.H{"certificate": string(v.Certificate), "ca": string(ca.CertificatePEM()), "controlPlaneId": id,
		"fingerprint": v.Fingerprint, "notAfter": v.NotAfter, "expired": expired})
}
func (a API) audit(c *gin.Context) {
	n, yes := limit(c)
	if !yes {
		return
	}
	switch c.Query("order") {
	case "desc":
		before, err := strconv.ParseUint(c.DefaultQuery("before", "0"), 10, 63)
		if err != nil || c.Query("after") != "" {
			fail(c, 400, "FLEET_INVALID_INPUT")
			return
		}
		items, err := a.Store.RecentAudit(c.Request.Context(), before, n)
		result(c, items, err)
	case "", "asc":
		after, err := strconv.ParseUint(c.DefaultQuery("after", "0"), 10, 63)
		if err != nil || c.Query("before") != "" {
			fail(c, 400, "FLEET_INVALID_INPUT")
			return
		}
		items, err := a.Store.Audit(c.Request.Context(), after, n)
		result(c, items, err)
	default:
		fail(c, 400, "FLEET_INVALID_INPUT")
	}
}

func (a API) batchNodes(c *gin.Context) {
	var v registry.BatchRequest
	if !read(c, &v) { return }
	items, err := a.Store.BatchNodes(c.Request.Context(), actor(c), v)
	result(c, items, err)
}

func(a API)operationPage(c *gin.Context){
	n,yes:=limit(c);if !yes{return}
	page,err:=a.Store.SearchOperations(c.Request.Context(),registry.OperationSearch{NodeID:c.Query("nodeId"),State:c.Query("state"),ResourceType:c.Query("resourceType"),Before:c.Query("before"),Limit:n})
	result(c,page,err)
}

func(a API)healthAlerts(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 before,err:=strconv.ParseUint(c.DefaultQuery("before","0"),10,63)
 if err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
 items,err:=a.Store.RecentHealthAlerts(c.Request.Context(),before,n);result(c,items,err)
}

func(a API)releaseTaskEvents(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 before,e:=strconv.ParseUint(c.DefaultQuery("before","0"),10,63);if e!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
 rows,e:=a.Store.ReleaseTaskEvents(c.Request.Context(),c.Param("id"),before,n);result(c,rows,e)
}

func(a API)releaseAlerts(c *gin.Context){
 n,yes:=limit(c);if !yes{return}
 rows,e:=a.Store.ReleaseAlerts(c.Request.Context(),n);result(c,rows,e)
}
