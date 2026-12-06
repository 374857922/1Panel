package adminapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"slices"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

// One rolling upgrade lane per Core process; never run two administrator
// batches concurrently against a potentially overlapping set of nodes.
var fleetUpgradeMu sync.Mutex

type upgradeBaseline struct {
	Health fleet.Health
	NativeVersion string
}
func(a API) liveUpgradeBaseline(ctx context.Context,n registry.Node,who,arch string)(upgradeBaseline,error){
	var out upgradeBaseline
	client,endpoint,err:=a.clientForNode(ctx,n)
	if err!=nil{return out,err};defer client.CloseIdleConnections()
	watch,stop:=client.watch(ctx);defer stop()
	probe,cancel:=context.WithTimeout(watch,12*time.Second);defer cancel()
	out.Health,err=fleet.ProbeHealth(probe,client.Client,endpoint,n.ID)
	if err!=nil||out.Health.OS!="linux"||out.Health.Arch!=arch||!slices.Contains(out.Health.Capabilities,"agent-upgrade"){return out,errors.New("live Fleet upgrade platform unavailable")}
	if slices.Contains(out.Health.Capabilities,"panel-proxy"){
		out.NativeVersion,err=readUpgradeNativeVersion(watch,client.Client,endpoint,who)
		if err!=nil{return out,err}
	}
	return out,nil
}
func readUpgradeNativeVersion(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,who string)(string,error){
	q,cancel:=context.WithTimeout(ctx,12*time.Second);defer cancel()
	var settings struct{SystemVersion string `json:"systemVersion"`}
	if err:=nativeJSON(q,client,endpoint,who,http.MethodPost,"/api/v2/settings/search",[]byte("{}"),&settings);err!=nil{return "",err}
	if strings.TrimSpace(settings.SystemVersion)==""||len(settings.SystemVersion)>128{return "",errors.New("native Agent version unavailable")}
	return settings.SystemVersion,nil
}
func upgradeHealthMatches(h fleet.Health,before upgradeBaseline,version string)bool{
	if h.OS!=before.Health.OS||h.Arch!=before.Health.Arch||h.NodeID!=before.Health.NodeID||(h.Version!=version&&h.BuildRevision!=version){return false}
	for _,capability:=range before.Health.Capabilities{
		if !slices.Contains(h.Capabilities,capability){return false}
	}
	return true
}
func(a API)batchAgentUpgrade(c *gin.Context){
 if fleet.Env("UPDATER_ENABLED")=="true"{fail(c,409,"FLEET_USE_MANAGED_UPDATER");return}
	if c.Request.ContentLength>fleet.MaxAgentUpdateSize+(1<<20){fail(c,413,"FLEET_UPDATE_TOO_LARGE");return}
	c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,fleet.MaxAgentUpdateSize+(1<<20))
	if err:=c.Request.ParseMultipartForm(32<<20);err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
	if c.Request.MultipartForm!=nil{defer c.Request.MultipartForm.RemoveAll()}
	version:=c.PostForm("version");signature:=c.PostForm("signature")
	var targets []string
	if json.Unmarshal([]byte(c.PostForm("targets")),&targets)!=nil||len(targets)==0||len(targets)>registry.MaxBatchNodes{fail(c,400,"FLEET_INVALID_INPUT");return}
	dryRun,_:=strconv.ParseBool(c.PostForm("dryRun"));confirm,_:=strconv.ParseBool(c.PostForm("confirm"))
	if !dryRun&&!confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
	if !dryRun{if !fleetUpgradeMu.TryLock(){fail(c,409,"FLEET_UPGRADE_ALREADY_RUNNING");return};defer fleetUpgradeMu.Unlock()}
	pub,err:=fleet.ParseUpdatePublicKey(fleet.Env("UPDATE_PUBKEY"));if err!=nil{fail(c,503,"FLEET_UPDATE_KEY_UNAVAILABLE");return}
	file,header,err:=c.Request.FormFile("artifact");if err!=nil{fail(c,400,"FLEET_UPDATE_ARTIFACT_REQUIRED");return};defer file.Close()
	if header.Size<=0||header.Size>fleet.MaxAgentUpdateSize{fail(c,413,"FLEET_UPDATE_TOO_LARGE");return}
	tmp,err:=os.CreateTemp("","fleet-agent-update-*");if err!=nil{fail(c,500,"FLEET_UPDATE_STAGING_FAILED");return};tmpName:=tmp.Name();defer os.Remove(tmpName)
	hash:=sha256.New();size,copyErr:=io.Copy(io.MultiWriter(tmp,hash),io.LimitReader(file,fleet.MaxAgentUpdateSize+1))
	if copyErr!=nil||size!=header.Size||size>fleet.MaxAgentUpdateSize{tmp.Close();fail(c,400,"FLEET_UPDATE_ARTIFACT_INVALID");return}
	if err=tmp.Sync();err!=nil{tmp.Close();fail(c,500,"FLEET_UPDATE_STAGING_FAILED");return}
	if err=tmp.Close();err!=nil{fail(c,500,"FLEET_UPDATE_STAGING_FAILED");return}
	digest:=hex.EncodeToString(hash.Sum(nil))
	artifactArch,err:=fleet.AgentArtifactArchitecture(tmpName);if err!=nil{fail(c,400,"FLEET_UPDATE_ARTIFACT_INVALID");return}
	if !fleet.VerifyUpdateSignatureForPlatform(pub,version,digest,signature,"linux",artifactArch){fail(c,403,"FLEET_UPDATE_SIGNATURE_INVALID");return}
	a.runAgentUpgrade(c,targets,dryRun,version,signature,tmpName,digest,size,artifactArch)
}

func(a API)runAgentUpgrade(c *gin.Context,targets []string,dryRun bool,version,signature,tmpName,digest string,size int64,artifactArch string){
	seen:=map[string]bool{};nodes:=make([]registry.Node,len(targets))
	for i,id:=range targets{if seen[id]{fail(c,400,"FLEET_INVALID_INPUT");return};seen[id]=true;n,h,e:=a.eligibleNode(c.Request.Context(),id,"agent-upgrade");if e!=nil||h.Health==nil||h.Health.OS!="linux"||h.Health.Arch!=artifactArch{fail(c,409,"FLEET_AGENT_UPGRADE_UNAVAILABLE_OR_ARCH_MISMATCH");return};nodes[i]=n}
	// A cached heartbeat is insufficient: verify the actual Fleet binary
	// and native panel response of every target before touching any server.
	baselines:=make([]upgradeBaseline,len(nodes))
	for i,n:=range nodes{
		v,e:=a.liveUpgradeBaseline(c.Request.Context(),n,actor(c),artifactArch)
		if e!=nil{fail(c,409,"FLEET_LIVE_UPGRADE_PREFLIGHT_FAILED");return}
		baselines[i]=v
	}
	if dryRun{ready:=make([]batchActionResult,len(nodes));for i,n:=range nodes{ready[i]=batchActionResult{NodeID:n.ID,State:"ready",Code:"LIVE_SIGNATURE_ARCH_AND_NATIVE_VERIFIED"}};ok(c,ready);return}
	results:=make([]batchActionResult,len(nodes))
	for i, n := range nodes {
		results[i] = batchActionResult{NodeID: n.ID, State: "not_attempted", Code: "ROLLING_UPGRADE_STOPPED"}
	}
	for i,n:=range nodes{
		res:=batchActionResult{NodeID:n.ID,State:"not_attempted"}
		before,e:=a.liveUpgradeBaseline(c.Request.Context(),n,actor(c),artifactArch)
		if e!=nil||before.NativeVersion!=baselines[i].NativeVersion||before.Health.Version!=baselines[i].Health.Version||before.Health.BuildRevision!=baselines[i].Health.BuildRevision{
			res.Code="FLEET_UPGRADE_BASELINE_CHANGED";results[i]=res;break
		}
		if upgradeHealthMatches(before.Health,before,version){
			res.State="confirmed";res.Code="ALREADY_CURRENT_NO_MUTATION";results[i]=res;continue
		}
		op,e:=a.Store.BeginNativeOperation(c.Request.Context(),actor(c),n,"agent","upgrade","")
		if e!=nil{res.Code="OPERATION_NOT_RECORDED";results[i]=res;for j:=i+1;j<len(results);j++{results[j]=batchActionResult{NodeID:nodes[j].ID,State:"not_attempted",Code:"ROLLING_UPGRADE_STOPPED"}};break}
		res.OperationID=op.ID
		client,endpoint,e:=a.clientForNode(c.Request.Context(),n)
		if e!=nil{res.State="unknown";res.Code="FLEET_CLIENT_UNAVAILABLE";finishOperation(a.Store,c,op.ID,"unknown");results[i]=res;break}
		watch,stop:=client.watch(c.Request.Context())
		upgradeCtx,cancel:=context.WithTimeout(watch,3*time.Minute)
		artifact,e:=os.Open(tmpName)
		if e==nil{
			req,reqErr:=http.NewRequestWithContext(upgradeCtx,http.MethodPost,endpoint.URL()+fleet.AgentUpgradePath,artifact)
			if reqErr!=nil{e=reqErr}else{
				req.ContentLength=size;req.Header.Set("Content-Type","application/octet-stream");req.Header.Set("X-Fleet-Update-Version",version);req.Header.Set("X-Fleet-Update-SHA256",digest);req.Header.Set("X-Fleet-Update-Signature",signature);req.Header.Set("User-Agent","1Panel-Fleet-Upgrader/1")
				resp,callErr:=client.Do(req);e=callErr
				if resp!=nil{raw,_:=io.ReadAll(io.LimitReader(resp.Body,4097));resp.Body.Close();if resp.StatusCode>=400&&resp.StatusCode<500{e=agentHTTPError{status:resp.StatusCode}};if resp.StatusCode==200{var envelope struct{Code int `json:"code"`};if json.Unmarshal(raw,&envelope)!=nil||envelope.Code!=200{e=errors.New("Agent update response invalid")}}}
			}
			_ = artifact.Close()
		}
		rejected:=false
		if respStatus,ok:=resStatusFromError(e);ok&&respStatus>=400&&respStatus<500{rejected=true}
		// The Agent may restart before its HTTP response reaches Core. For
		// transport errors or 5xx, verify the version rather than guessing.
		state:="unknown"
		if rejected{state="rejected";res.Code="AGENT_REJECTED_SIGNED_UPDATE"}else if waitErr:=waitForCoordinatedAgentVersion(upgradeCtx,client.Client,endpoint,n.ID,version,actor(c),before);waitErr==nil{state="confirmed"}else{res.Code="AGENT_VERSION_NOT_CONFIRMED"}
		cancel();stop();client.CloseIdleConnections();res.State=state
		finishOperation(a.Store,c,op.ID,state);results[i]=res
		if state!="confirmed"{break}
	}
	ok(c,results)
}

type agentHTTPError struct{status int}
func(e agentHTTPError)Error()string{return "Agent rejected signed update"}
func(e agentHTTPError)StatusCode()int{return e.status}
func resStatusFromError(err error)(int,bool){var v agentHTTPError;if errors.As(err,&v){return v.status,true};return 0,false}

func waitForAgentVersion(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,nodeID,version string)error{
	ticker:=time.NewTicker(3*time.Second);defer ticker.Stop()
	for{
		probeCtx,cancel:=context.WithTimeout(ctx,8*time.Second)
		h,err:=fleet.ProbeHealth(probeCtx,client,endpoint,nodeID);cancel()
		if err==nil&&(h.Version==version||h.BuildRevision==version){return nil}
		select{case <-ctx.Done():return ctx.Err();case <-ticker.C:}
	}
}

func waitForCoordinatedAgentVersion(ctx context.Context,client *http.Client,endpoint fleet.AgentEndpoint,nodeID,version,who string,before upgradeBaseline)error{
	ticker:=time.NewTicker(3*time.Second);defer ticker.Stop()
	for{
		probe,cancel:=context.WithTimeout(ctx,8*time.Second)
		h,err:=fleet.ProbeHealth(probe,client,endpoint,nodeID);cancel()
		if err==nil&&upgradeHealthMatches(h,before,version){
			if before.NativeVersion==""{return nil}
			nativeVersion,e:=readUpgradeNativeVersion(ctx,client,endpoint,who)
			if e==nil&&nativeVersion==before.NativeVersion{return nil}
		}
		select{case <-ctx.Done():return ctx.Err();case <-ticker.C:}
	}
}
