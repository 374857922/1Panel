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
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

func(a API)batchAgentUpgrade(c *gin.Context){
	if c.Request.ContentLength>fleet.MaxAgentUpdateSize+(1<<20){fail(c,413,"FLEET_UPDATE_TOO_LARGE");return}
	c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,fleet.MaxAgentUpdateSize+(1<<20))
	if err:=c.Request.ParseMultipartForm(32<<20);err!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
	if c.Request.MultipartForm!=nil{defer c.Request.MultipartForm.RemoveAll()}
	version:=c.PostForm("version");signature:=c.PostForm("signature")
	var targets []string
	if json.Unmarshal([]byte(c.PostForm("targets")),&targets)!=nil||len(targets)==0||len(targets)>registry.MaxBatchNodes{fail(c,400,"FLEET_INVALID_INPUT");return}
	dryRun,_:=strconv.ParseBool(c.PostForm("dryRun"));confirm,_:=strconv.ParseBool(c.PostForm("confirm"))
	if !dryRun&&!confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
	pub,err:=fleet.ParseUpdatePublicKey(os.Getenv("1PANEL_FLEET_UPDATE_PUBKEY"));if err!=nil{fail(c,503,"FLEET_UPDATE_KEY_UNAVAILABLE");return}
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
	seen:=map[string]bool{};nodes:=make([]registry.Node,len(targets))
	for i,id:=range targets{if seen[id]{fail(c,400,"FLEET_INVALID_INPUT");return};seen[id]=true;n,h,e:=a.eligibleNode(c.Request.Context(),id,"agent-upgrade");if e!=nil||h.Health==nil||h.Health.OS!="linux"||h.Health.Arch!=artifactArch{fail(c,409,"FLEET_AGENT_UPGRADE_UNAVAILABLE_OR_ARCH_MISMATCH");return};nodes[i]=n}
	if dryRun{ready:=make([]batchActionResult,len(nodes));for i,n:=range nodes{ready[i]=batchActionResult{NodeID:n.ID,State:"ready",Code:"SIGNATURE_AND_ARCH_VERIFIED"}};ok(c,ready);return}
	results:=make([]batchActionResult,len(nodes))
	for i, n := range nodes {
		results[i] = batchActionResult{NodeID: n.ID, State: "not_attempted", Code: "ROLLING_UPGRADE_STOPPED"}
	}
	for i,n:=range nodes{
		res:=batchActionResult{NodeID:n.ID,State:"not_attempted"}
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
		if rejected{state="rejected";res.Code="AGENT_REJECTED_SIGNED_UPDATE"}else if waitErr:=waitForAgentVersion(upgradeCtx,client.Client,endpoint,n.ID,version);waitErr==nil{state="confirmed"}else{res.Code="AGENT_VERSION_NOT_CONFIRMED"}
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
