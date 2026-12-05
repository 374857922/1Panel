package fleet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

const (
	DefaultPanelAgentSocket = "/etc/1panel/agent.sock"
	maxPanelProxyBody int64 = 4 << 30
)

var ErrPanelProxyUnavailable = errors.New("remote 1Panel Agent proxy unavailable")

var panelAgentPrefixes = []string{
	"/api/v2/files", "/api/v2/containers", "/api/v2/hosts",
	"/api/v2/websites", "/api/v2/databases", "/api/v2/cronjobs",
	"/api/v2/toolbox", "/api/v2/apps", "/api/v2/settings",
	"/api/v2/backup", "/api/v2/logs",
}

func PanelAgentPathAllowed(method string,u *url.URL)bool{
	if u==nil||u.IsAbs()||u.Opaque!=""||u.Host!=""||u.RawPath!=""||u.User!=nil||u.Fragment!=""||len(u.RawQuery)>16<<10{return false}
	switch method{case http.MethodGet,http.MethodHead,http.MethodPost,http.MethodPut,http.MethodPatch,http.MethodDelete:default:return false}
	if _,err:=url.ParseQuery(u.RawQuery);err!=nil{return false}
	p:=u.Path
	if p==""||strings.Contains(p,"\\")||strings.ContainsRune(p,0)||strings.Contains(p,"//"){return false}
	clean:=path.Clean(p)
	if clean!=p&&clean!=strings.TrimSuffix(p,"/"){return false}
	if strings.HasPrefix(clean,"/api/v2/hosts/terminal")||strings.HasPrefix(clean,"/api/v2/terminal")||strings.HasPrefix(clean,"/api/v2/internal/"){return false}
	for _,prefix:=range panelAgentPrefixes{if clean==prefix||strings.HasPrefix(clean,prefix+"/"){return true}}
	return false
}

var panelRequestHeaders=[]string{"Accept","Accept-Encoding","Content-Type","Content-Encoding","Range","If-Range","If-Modified-Since","If-None-Match","If-Match","If-Unmodified-Since","X-Panel-User","X-Need-Op-Resolve"}
var panelResponseHeaders=[]string{"Accept-Ranges","Cache-Control","Content-Disposition","Content-Encoding","Content-Length","Content-Range","Content-Type","ETag","Last-Modified","X-Op-Resolved"}

func copyAllowedHeaders(dst,src http.Header,names []string){
	for _,name:=range names{for _,value:=range src.Values(name){dst.Add(name,value)}}
}

func ProxyPanelRequest(w http.ResponseWriter,r *http.Request,client *http.Client,endpoint AgentEndpoint)error{
	if client==nil||endpoint.URL()==""||!PanelAgentPathAllowed(r.Method,r.URL){http.Error(w,"remote panel route denied",http.StatusForbidden);return ErrPeerDenied}
	if r.ContentLength>maxPanelProxyBody{http.Error(w,"request body too large",http.StatusRequestEntityTooLarge);return ErrPanelProxyUnavailable}
	query,err:=url.ParseQuery(r.URL.RawQuery)
	if err!=nil{http.Error(w,"invalid query",http.StatusBadRequest);return err}
	query.Del("operateNode")
	target:=endpoint.URL()+r.URL.EscapedPath()
	if encoded:=query.Encode();encoded!=""{target+="?"+encoded}
	var body io.Reader
	if r.Body!=nil{body=http.MaxBytesReader(w,r.Body,maxPanelProxyBody)}
	out,err:=http.NewRequestWithContext(r.Context(),r.Method,target,body)
	if err!=nil{http.Error(w,"invalid remote request",http.StatusBadRequest);return err}
	out.ContentLength=r.ContentLength
	copyAllowedHeaders(out.Header,r.Header,panelRequestHeaders)
	out.Header.Set("User-Agent","1Panel-Fleet-Proxy/1")
	resp,err:=client.Do(out)
	if err!=nil{
		var maxErr *http.MaxBytesError
		if errors.As(err,&maxErr){http.Error(w,"request body too large",http.StatusRequestEntityTooLarge);return err}
		http.Error(w,"remote panel unavailable",http.StatusBadGateway)
		return ErrPanelProxyUnavailable
	}
	defer resp.Body.Close()
	copyAllowedHeaders(w.Header(),resp.Header,panelResponseHeaders)
	w.WriteHeader(resp.StatusCode)
	_,copyErr:=io.Copy(w,resp.Body)
	if copyErr!=nil{return ErrPanelProxyUnavailable}
	return nil
}

func NewLocalPanelProxy(socketPath string)http.Handler{
	dialer:=&net.Dialer{Timeout:3*time.Second}
	transport:=&http.Transport{
		DisableKeepAlives:true,DisableCompression:true,MaxResponseHeaderBytes:64<<10,ResponseHeaderTimeout:60*time.Second,
		DialContext:func(ctx context.Context,network,address string)(net.Conn,error){
			if address!="unix:80"{return nil,ErrPanelProxyUnavailable}
			st,err:=os.Lstat(socketPath)
			if err!=nil||st.Mode()&os.ModeSocket==0{return nil,ErrPanelProxyUnavailable}
			return dialer.DialContext(ctx,"unix",socketPath)
		},
	}
	client:=&http.Client{Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if !PanelAgentPathAllowed(r.Method,r.URL){http.NotFound(w,r);return}
		u:=&url.URL{Scheme:"http",Host:"unix",Path:r.URL.Path,RawQuery:r.URL.RawQuery}
		var body io.Reader
		if r.Body!=nil{body=http.MaxBytesReader(w,r.Body,maxPanelProxyBody)}
		req,err:=http.NewRequestWithContext(r.Context(),r.Method,u.String(),body)
		if err!=nil{http.Error(w,"invalid request",400);return}
		req.ContentLength=r.ContentLength
		copyAllowedHeaders(req.Header,r.Header,panelRequestHeaders)
		req.Header.Set("User-Agent","1Panel-Fleet-Agent/1")
		resp,err:=client.Do(req)
		if err!=nil{
			var maxErr *http.MaxBytesError
			if errors.As(err,&maxErr){http.Error(w,"request body too large",413);return}
			http.Error(w,"local 1Panel Agent unavailable",503);return
		}
		defer resp.Body.Close()
		copyAllowedHeaders(w.Header(),resp.Header,panelResponseHeaders)
		w.WriteHeader(resp.StatusCode)
		_,_=io.Copy(w,resp.Body)
	})
}
