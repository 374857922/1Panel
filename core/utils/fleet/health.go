package fleet

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"time"
)

const HealthPath="/fleet/v1/health"
const AgentUpgradePath="/fleet/v1/agent/upgrade"
const ProtocolVersion=1

type Health struct{
	Protocol int `json:"protocol"`
	NodeID string `json:"nodeId"`
	Hostname string `json:"hostname"`
	OS string `json:"os"`
	Arch string `json:"arch"`
	Distribution string `json:"distribution,omitempty"`
	DistributionVersion string `json:"distributionVersion,omitempty"`
	DistributionName string `json:"distributionName,omitempty"`
	Environment *Environment `json:"environment,omitempty"`
	CPUs int `json:"cpus"`
	UptimeSeconds int64 `json:"uptimeSeconds"`
	Resources *Resources `json:"resources,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Version string `json:"version,omitempty"`
	BuildRevision string `json:"buildRevision,omitempty"`
	ReleaseVersion string `json:"releaseVersion,omitempty"`
}

// PinnedCoreAuthorizer retains its public name for compatibility, but the
// trust anchor is the independently pinned Fleet CA plus the exact SPIFFE
// control-plane/node identity. Pinning the leaf fingerprint would prevent
// safe short-lived Core certificate renewal. The TLS layer verifies the
// presented certificate chain, EKU, validity and identity before this
// callback runs; this callback enforces the node binding.
func PinnedCoreAuthorizer(p Pairing)(PeerAuthorizer,error){
	if !isFleetUUID(p.ControlPlaneID)||!isFleetUUID(p.NodeID) {
		return nil,ErrPeerDenied
	}
	if err:=verifyControlPlaneClientCertificateLifetime([]byte(p.CoreCertificate),[]byte(p.CA),p.ControlPlaneID,p.NodeID);err!=nil {
		return nil,err
	}
	return func(ctx context.Context,node,actual string)error{
		if ctx.Err()!=nil||node!=p.NodeID||len(actual)!=64{return ErrPeerDenied}
		if _,err:=hex.DecodeString(actual);err!=nil{return ErrPeerDenied}
		return nil
	},nil
}

// HealthHandler deliberately exposes only a fixed read-only endpoint.
// It does not forward requests to the existing privileged 1Panel Agent.
func HealthHandler(p Pairing,check PeerAuthorizer)http.Handler{return HealthHandlerWithCapabilities(p,check,nil)}

func HealthHandlerWithCapabilities(p Pairing,check PeerAuthorizer,capabilities []string)http.Handler{
	start:=time.Now()
	return GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.Header().Set("Cache-Control","no-store")
		if r.Method!=http.MethodGet||r.URL.Path!=HealthPath||r.URL.RawPath!=""||r.URL.RawQuery!=""||r.ContentLength!=0||len(r.TransferEncoding)!=0{
			http.NotFound(w,r);return
		}
		host,_:=os.Hostname()
		platform:=CurrentPlatform()
		w.Header().Set("Content-Type","application/json")
		_ = json.NewEncoder(w).Encode(Health{Protocol:ProtocolVersion,NodeID:p.NodeID,Hostname:host,OS:platform.OS,Arch:platform.Arch,Distribution:platform.Distribution,DistributionVersion:platform.DistributionVersion,DistributionName:platform.DistributionName,Environment:CurrentEnvironment(),CPUs:runtime.NumCPU(),UptimeSeconds:int64(time.Since(start)/time.Second),Resources:collectResources(r.Context()),Capabilities:append([]string(nil),capabilities...),Version:buildVersion(),BuildRevision:buildRevision(),ReleaseVersion:FleetReleaseVersion})
	}),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
}

func ProbeHealth(ctx context.Context,client *http.Client,endpoint AgentEndpoint,nodeID string)(Health,error){
	var result Health
	if client==nil||endpoint.URL()==""||!isFleetUUID(nodeID){return result,ErrPeerDenied}
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint.URL()+HealthPath,nil)
	if err!=nil{return result,err}
	resp,err:=client.Do(req)
	if err!=nil{return result,err}
	defer resp.Body.Close()
	bad:=errors.New("invalid Fleet health response")
	if resp.StatusCode!=200{return result,bad}
	data,err:=io.ReadAll(io.LimitReader(resp.Body,16385))
	if err!=nil||len(data)>16384{return result,bad}
	if json.Unmarshal(data,&result)!=nil||result.NodeID!=nodeID||result.Protocol!=ProtocolVersion||result.CPUs<1||result.CPUs>65536||result.UptimeSeconds<0||len(result.Hostname)>255||len(result.OS)>32||len(result.Arch)>32||len(result.Version)>128||len(result.BuildRevision)>64||(result.ReleaseVersion!=""&&!ValidReleaseTag(result.ReleaseVersion)){return Health{},bad}
	if !(Platform{Distribution:result.Distribution,DistributionVersion:result.DistributionVersion,DistributionName:result.DistributionName}).validDistribution(){return Health{},bad}
	if result.Environment!=nil&&!result.Environment.valid(){return Health{},bad}
	if result.Resources!=nil&&!result.Resources.Valid(){return Health{},bad}
	if len(result.Capabilities)>8{return Health{},bad}
	seen:=make(map[string]bool,len(result.Capabilities))
	for _,capability:=range result.Capabilities{if (capability!="docker"&&capability!="panel-proxy"&&capability!="terminal-proxy"&&capability!="agent-upgrade")||seen[capability]{return Health{},bad};seen[capability]=true}
	return result,nil
}
 
var FleetBuildVersion = "devel"
var FleetBuildRevision = ""

func buildVersion() string { if FleetBuildVersion!=""&&FleetBuildVersion!="devel"{return FleetBuildVersion};if info,ok:=debug.ReadBuildInfo();ok&&info.Main.Version!=""&&info.Main.Version!="(devel)"{return info.Main.Version};return "devel" }
func buildRevision() string { if FleetBuildRevision!=""{return FleetBuildRevision};if info,ok:=debug.ReadBuildInfo();ok{for _,s:=range info.Settings{if s.Key=="vcs.revision"&&len(s.Value)>=7{return s.Value[:12]}}};return "" }
