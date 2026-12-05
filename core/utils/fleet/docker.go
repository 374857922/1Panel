package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"
)

const DockerListPath="/fleet/v1/docker/containers"
const DockerActionPath="/fleet/v1/docker/action"
const maxDockerResponse=2<<20
var ErrDockerUnavailable=errors.New("Fleet Docker operation unavailable")
var containerIDPattern=regexp.MustCompile("^[a-f0-9]{64}$")

type ContainerSummary struct {
	ID string `json:"id"`
	Names []string `json:"names"`
	Image string `json:"image"`
	State string `json:"state"`
	Status string `json:"status"`
}
type ContainerAction struct {
	ID string `json:"id"`
	Action string `json:"action"`
}
func (a ContainerAction) Valid()bool{
	return containerIDPattern.MatchString(a.ID)&&(a.Action=="start"||a.Action=="stop"||a.Action=="restart")
}
type DockerBackend interface{
	List(context.Context)([]ContainerSummary,error)
	Operate(context.Context,ContainerAction)error
}
type dockerEngine struct{client *http.Client}

// dockerEngine uses only typed Docker Engine requests; no shell, arbitrary
// Docker URLs, environment-selected endpoints, exec, creation or deletion.
func (d dockerEngine) List(ctx context.Context)([]ContainerSummary,error){
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,"http://docker/containers/json?all=1",nil)
	if err!=nil{return nil,err}
	resp,err:=d.client.Do(req)
	if err!=nil{return nil,ErrDockerUnavailable}
	defer resp.Body.Close()
	if resp.StatusCode!=200{return nil,ErrDockerUnavailable}
	var raw []struct{ID string `json:"Id"`;Names []string;Image,State,Status string}
	if err=decodeBounded(resp.Body,maxDockerResponse,&raw);err!=nil{return nil,ErrDockerUnavailable}
	if len(raw)>1000{return nil,ErrDockerUnavailable}
	out:=make([]ContainerSummary,0,len(raw))
	for _,c:=range raw{
		if !containerIDPattern.MatchString(c.ID){return nil,ErrDockerUnavailable}
		out=append(out,ContainerSummary{ID:c.ID,Names:c.Names,Image:c.Image,State:c.State,Status:c.Status})
	}
	return out,nil
}
func (d dockerEngine) Operate(ctx context.Context,a ContainerAction)error{
	if !a.Valid(){return ErrDockerUnavailable}
	target:="http://docker/containers/"+a.ID+"/"+a.Action
	// Preserve the container configured stop timeout; never force a short grace period.
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,target,nil)
	if err!=nil{return ErrDockerUnavailable}
	resp,err:=d.client.Do(req)
	if err!=nil{return ErrDockerUnavailable}
	defer resp.Body.Close()
	if resp.StatusCode!=204&&!(resp.StatusCode==304&&a.Action!="restart"){return ErrDockerUnavailable}
	return nil
}

func decodeBounded(r io.Reader,limit int64,v any)error{
	b,err:=io.ReadAll(io.LimitReader(r,limit+1))
	if err!=nil||int64(len(b))>limit{return ErrDockerUnavailable}
	return json.Unmarshal(b,v)
}

// AgentHandler preserves the original health endpoint and installs only
// explicit Docker operations when enabled by the local host administrator.
func AgentHandler(p Pairing,check PeerAuthorizer,backend DockerBackend)http.Handler{return AgentHandlerWithPanelProxy(p,check,backend,nil)}

func AgentHandlerWithPanelProxy(p Pairing,check PeerAuthorizer,backend DockerBackend,panelProxy http.Handler,upgrades ...http.Handler)http.Handler{
	capabilities:=make([]string,0,4)
	if backend!=nil{capabilities=append(capabilities,"docker")}
	if panelProxy!=nil{capabilities=append(capabilities,"panel-proxy","terminal-proxy")}
	var upgrade http.Handler
	if len(upgrades)>0&&upgrades[0]!=nil{capabilities=append(capabilities,"agent-upgrade");upgrade=GuardAgentRequests(upgrades[0],[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)}
	health:=HealthHandlerWithCapabilities(p,check,capabilities)
	var panel http.Handler
	if panelProxy!=nil{panel=GuardAgentRequests(panelProxy,[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)}
	sem:=make(chan struct{},1)
	ops:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.Header().Set("Cache-Control","no-store")
		w.Header().Set("Content-Type","application/json")
		if backend==nil||r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
		select{case sem<-struct{}{}:defer func(){<-sem}();default:http.Error(w,"busy",429);return}
		ctx,cancel:=context.WithTimeout(r.Context(),30*time.Second)
		defer cancel()
		switch {
		case r.Method==http.MethodGet&&r.URL.Path==DockerListPath&&r.ContentLength==0&&len(r.TransferEncoding)==0:
			items,err:=backend.List(ctx)
			if err!=nil{http.Error(w,"docker unavailable",502);return}
			data,err:=json.Marshal(items)
			if err!=nil||len(data)>maxDockerResponse{http.Error(w,"response too large",502);return}
			_,_=w.Write(data)
		case r.Method==http.MethodPost&&r.URL.Path==DockerActionPath:
			var action ContainerAction
			body:=http.MaxBytesReader(w,r.Body,2048)
			dec:=json.NewDecoder(body);dec.DisallowUnknownFields()
			if dec.Decode(&action)!=nil||!action.Valid(){http.Error(w,"invalid action",400);return}
			var extra any
			if dec.Decode(&extra)!=io.EOF{http.Error(w,"invalid action",400);return}
			if err:=backend.Operate(ctx,action);err!=nil{http.Error(w,"operation outcome unconfirmed",502);return}
			w.WriteHeader(http.StatusNoContent)
		default:http.NotFound(w,r)
		}
	}),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.URL.Path==HealthPath{health.ServeHTTP(w,r);return}
		if r.URL.Path==AgentUpgradePath{if upgrade!=nil&&r.Method==http.MethodPost{upgrade.ServeHTTP(w,r)}else{http.NotFound(w,r)};return}
		if panel!=nil&&(PanelAgentRequestAllowed(r.Method,r.URL,r.Header)||TerminalRoute(r.Method,r.URL)){panel.ServeHTTP(w,r);return}
		ops.ServeHTTP(w,r)
	})
}

func RemoteDockerList(ctx context.Context,client *http.Client,endpoint AgentEndpoint)([]ContainerSummary,error){
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint.URL()+DockerListPath,nil)
	if err!=nil{return nil,err}
	resp,err:=client.Do(req)
	if err!=nil{return nil,err}
	defer resp.Body.Close()
	if resp.StatusCode!=200{return nil,ErrDockerUnavailable}
	var items []ContainerSummary
	if err=decodeBounded(resp.Body,maxDockerResponse,&items);err!=nil||len(items)>1000{return nil,ErrDockerUnavailable}
	for _,v:=range items{if !containerIDPattern.MatchString(v.ID){return nil,ErrDockerUnavailable}}
	return items,nil
}
func RemoteDockerAction(ctx context.Context,client *http.Client,endpoint AgentEndpoint,a ContainerAction)error{
	if !a.Valid(){return ErrDockerUnavailable}
	b,err:=json.Marshal(a)
	if err!=nil{return err}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,endpoint.URL()+DockerActionPath,bytes.NewReader(b))
	if err!=nil{return err}
	req.Header.Set("Content-Type","application/json")
	resp,err:=client.Do(req)
	if err!=nil{return err}
	defer resp.Body.Close()
	if resp.StatusCode!=204{return ErrDockerUnavailable}
	return nil
}
