package fleet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const maxNativeJSONResponse=2<<20

// RemotePanelRequest forwards one fixed, allowlisted native Agent API request.
// Callers must select the path from a server-side operation enum, not user input.
func RemotePanelRequest(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,method,rawPath string,body []byte)(int,[]byte,error){
	var zero []byte
	if client==nil||endpoint.URL()==""||actor==""||len(actor)>128||strings.ContainsAny(actor,"\r\n\x00")||len(body)>96<<10{return 0,zero,ErrPeerDenied}
	u,err:=url.ParseRequestURI(rawPath)
	if err!=nil||u.RawPath!=""||u.IsAbs()||u.Host!=""||!PanelAgentRequestAllowed(method,u,http.Header{}){return 0,zero,ErrPeerDenied}
	var reader io.Reader
	if body!=nil{reader=strings.NewReader(string(body))}
	target:=endpoint.URL()+u.EscapedPath()
	if u.RawQuery!=""{target+="?"+u.RawQuery}
	req,err:=http.NewRequestWithContext(ctx,method,target,reader)
	if err!=nil{return 0,zero,err}
	if body!=nil{req.Header.Set("Content-Type","application/json")}
	req.Header.Set("Accept","application/json")
	req.Header.Set("X-Panel-User",actor)
	req.Header.Set("User-Agent","1Panel-Fleet-Orchestrator/1")
	resp,err:=client.Do(req)
	if err!=nil{return 0,zero,err}
	defer resp.Body.Close()
	data,err:=io.ReadAll(io.LimitReader(resp.Body,maxNativeJSONResponse+1))
	if err!=nil||len(data)>maxNativeJSONResponse{return resp.StatusCode,zero,errors.New("native Agent response exceeded limit")}
	return resp.StatusCode,data,nil
}
