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
	"/api/v2/backup", "/api/v2/backups", "/api/v2/logs",
	"/api/v2/commands", "/api/v2/groups", "/api/v2/script",
}

func PanelAgentPathAllowed(method string,u *url.URL)bool{
	if u==nil||u.IsAbs()||u.Opaque!=""||u.Host!=""||u.RawPath!=""||u.User!=nil||u.Fragment!=""||len(u.RawQuery)>16<<10{return false}
	switch method{case http.MethodGet,http.MethodHead,http.MethodPost,http.MethodPut,http.MethodPatch,http.MethodDelete:default:return false}
	if _,err:=url.ParseQuery(u.RawQuery);err!=nil{return false}
	p:=u.Path
	if p==""||strings.Contains(p,"\\")||strings.ContainsRune(p,0)||strings.Contains(p,"//"){return false}
	clean:=path.Clean(p)
	if clean!=p&&clean!=strings.TrimSuffix(p,"/"){return false}
	for _,blocked:=range []string{"/api/v2/hosts/terminal","/api/v2/terminal","/api/v2/containers/terminal","/api/v2/containers/exec","/api/v2/containers/console","/api/v2/internal/"}{if clean==blocked||strings.HasPrefix(clean,blocked+"/"){return false}}
	// The native dashboard and OpenResty pages use separate Agent route
	// groups. Allow their registered HTTP endpoints explicitly, not all
	// future routes (in particular, do not expose system restart here).
	if strings.HasPrefix(clean,"/api/v2/hosts/network/")||clean=="/api/v2/hosts/network"{
		if method==http.MethodGet||method==http.MethodHead{return clean=="/api/v2/hosts/network"}
		if method!=http.MethodPost{return false}
		switch clean{
		case "/api/v2/hosts/network/routes/check","/api/v2/hosts/network/routes/check/batch","/api/v2/hosts/network/guarded/address","/api/v2/hosts/network/guarded/routes","/api/v2/hosts/network/guarded/confirm":return true
		default:return false
		}
	}
	// Direct firewall lifecycle/rule/forwarding writes remain denied; remote
	// rule edits must use the guarded lease apply + fresh-connection confirm path.
	if clean=="/api/v2/hosts/firewall"||strings.HasPrefix(clean,"/api/v2/hosts/firewall/"){
		switch method{
		case http.MethodGet,http.MethodHead:
			switch clean{case "/api/v2/hosts/firewall/settings","/api/v2/hosts/firewall/rules/backups","/api/v2/hosts/firewall/docker/ports","/api/v2/hosts/firewall/docker/endpoints":return true}
		case http.MethodPost:
			switch clean{case "/api/v2/hosts/firewall/base","/api/v2/hosts/firewall/forward/base","/api/v2/hosts/firewall/forward/search","/api/v2/hosts/firewall/rules/search","/api/v2/hosts/firewall/rules/native/detail","/api/v2/hosts/firewall/rules/rollback-preview","/api/v2/hosts/firewall/rules/guarded/update","/api/v2/hosts/firewall/rules/guarded/confirm":return true}
		}
		return false
	}
	if nativeDashboardRoute(method,clean)||nativeOpenRestyRoute(method,clean)||nativeRuntimeRoute(method,clean)||nativeProcessRoute(method,clean){return true}
	for _,prefix:=range panelAgentPrefixes{if clean==prefix||strings.HasPrefix(clean,prefix+"/"){return true}}
	return false
}

// Explicit runtime routes; cross-node push and unknown future routes are excluded.
func nativeRuntimeRoute(method,p string)bool{
	if method==http.MethodPost{
		switch p{
		case "/api/v2/runtimes","/api/v2/runtimes/search","/api/v2/runtimes/del","/api/v2/runtimes/update","/api/v2/runtimes/sync","/api/v2/runtimes/operate","/api/v2/runtimes/node/package","/api/v2/runtimes/node/modules","/api/v2/runtimes/node/modules/operate","/api/v2/runtimes/php/extensions/search","/api/v2/runtimes/php/extensions/detail","/api/v2/runtimes/php/extensions/import","/api/v2/runtimes/php/extensions","/api/v2/runtimes/php/extensions/update","/api/v2/runtimes/php/extensions/del","/api/v2/runtimes/php/extensions/install","/api/v2/runtimes/php/extensions/uninstall","/api/v2/runtimes/php/config","/api/v2/runtimes/php/update","/api/v2/runtimes/php/file","/api/v2/runtimes/php/fpm/config","/api/v2/runtimes/php/container/update","/api/v2/runtimes/supervisor/process","/api/v2/runtimes/supervisor/process/file","/api/v2/runtimes/remark":return true
		}
	}
	if method!=http.MethodGet&&method!=http.MethodHead{return false}
	if !strings.HasPrefix(p,"/api/v2/runtimes/"){return false}
	parts:=strings.Split(strings.TrimPrefix(p,"/api/v2/runtimes/"),"/")
	switch len(parts){
	case 1:return positivePathID(parts[0])
	case 3:return (parts[0]=="php"&&((parts[1]=="config"||parts[1]=="container")&&positivePathID(parts[2])||positivePathID(parts[1])&&parts[2]=="extensions"))||(parts[0]=="supervisor"&&parts[1]=="process"&&positivePathID(parts[2]))
	case 4:return positivePathID(parts[3])&&((parts[0]=="php"&&parts[1]=="fpm"&&(parts[2]=="config"||parts[2]=="status"))||(parts[0]=="installed"&&parts[1]=="delete"&&parts[2]=="check"))
	}
	return false
}
func positivePathID(v string)bool{
	if len(v)==0||len(v)>20||v[0]=='0'{return false}
	for _,r:=range v{if r<'0'||r>'9'{return false}}
	return true
}
func nativeProcessRoute(method,p string)bool{
	if method==http.MethodPost{return p=="/api/v2/process/snapshot"||p=="/api/v2/process/stop"||p=="/api/v2/process/listening"}
	return (method==http.MethodGet||method==http.MethodHead)&&strings.HasPrefix(p,"/api/v2/process/")&&positivePathID(strings.TrimPrefix(p,"/api/v2/process/"))
}

func nativeDashboardRoute(method,p string)bool{
	switch method{
	case http.MethodGet,http.MethodHead:
		switch p{
		case "/api/v2/dashboard/base/os","/api/v2/dashboard/quick/option","/api/v2/dashboard/quick/directory","/api/v2/dashboard/app/launcher","/api/v2/dashboard/current/node","/api/v2/dashboard/current/top/cpu","/api/v2/dashboard/current/top/mem":
			return true
		}
		parts:=strings.Split(strings.TrimPrefix(p,"/"),"/")
		return len(parts)==6&&parts[0]=="api"&&parts[1]=="v2"&&parts[2]=="dashboard"&&(parts[3]=="base"||parts[3]=="current")
	case http.MethodPost:
		switch p{
		case "/api/v2/dashboard/quick/change","/api/v2/dashboard/quick/directory","/api/v2/dashboard/quick/directory/update","/api/v2/dashboard/quick/directory/del","/api/v2/dashboard/app/launcher/show","/api/v2/dashboard/app/launcher/option":
			return true
		}
	}
	return false
}

func nativeOpenRestyRoute(method,p string)bool{
	switch method{
	case http.MethodGet,http.MethodHead:
		switch p{
		case "/api/v2/openresty","/api/v2/openresty/status","/api/v2/openresty/modules","/api/v2/openresty/https":
			return true
		}
	case http.MethodPost:
		switch p{
		case "/api/v2/openresty/scope","/api/v2/openresty/update","/api/v2/openresty/file","/api/v2/openresty/build","/api/v2/openresty/modules/update","/api/v2/openresty/https":
			return true
		}
	}
	return false
}

func PanelAgentRequestAllowed(method string,u *url.URL,headers http.Header)bool{
	if !PanelAgentPathAllowed(method,u)||headers.Get("Upgrade")!=""{return false}
	for _,value:=range headers.Values("Connection"){for _,token:=range strings.Split(value,","){if strings.EqualFold(strings.TrimSpace(token),"upgrade"){return false}}}
	return true
}

// NativeRequestIdentity accepts either the HTTP header or a browser
// WebSocket/query binding, never conflicting or repeated values.
func NativeRequestIdentity(r *http.Request)(string,bool){
	if r==nil||r.URL==nil{return "",false}
	query,err:=url.ParseQuery(r.URL.RawQuery)
	if err!=nil{return "",false}
	headers,params:=r.Header.Values("X-Fleet-Node-ID"),query["fleetNodeId"]
	if len(headers)>1||len(params)>1||len(query["operateNode"])>1{return "",false}
	var h,q string
	if len(headers)==1{h=headers[0];if h==""{return "",false}}
	if len(params)==1{q=params[0];if q==""{return "",false}}
	if h!=""&&q!=""&&h!=q{return "",false}
	if h!=""{return h,true}
	return q,true
}

var panelRequestHeaders=[]string{"Accept","Accept-Encoding","Content-Type","Content-Encoding","Range","If-Range","If-Modified-Since","If-None-Match","If-Match","If-Unmodified-Since","X-Panel-User","X-Need-Op-Resolve","X-Forwarded-For","X-Forwarded-Host","X-Forwarded-Proto"}
var panelResponseHeaders=[]string{"Accept-Ranges","Cache-Control","Content-Disposition","Content-Encoding","Content-Length","Content-Range","Content-Type","ETag","Last-Modified","X-Op-Resolved"}

func copyAllowedHeaders(dst,src http.Header,names []string){
	for _,name:=range names{for _,value:=range src.Values(name){dst.Add(name,value)}}
}

func ProxyPanelRequest(w http.ResponseWriter,r *http.Request,client *http.Client,endpoint AgentEndpoint)error{
	if client==nil||endpoint.URL()==""||!PanelAgentRequestAllowed(r.Method,r.URL,r.Header){http.Error(w,"remote panel route denied",http.StatusForbidden);return ErrPeerDenied}
	if r.ContentLength>maxPanelProxyBody{http.Error(w,"request body too large",http.StatusRequestEntityTooLarge);return ErrPanelProxyUnavailable}
	query,err:=url.ParseQuery(r.URL.RawQuery)
	if err!=nil{http.Error(w,"invalid query",http.StatusBadRequest);return err}
	query.Del("operateNode");query.Del("fleetNodeId")
	target:=endpoint.URL()+r.URL.EscapedPath()
	if encoded:=query.Encode();encoded!=""{target+="?"+encoded}
	var body io.Reader
	if r.Body!=nil&&r.Body!=http.NoBody&&r.ContentLength!=0{body=http.MaxBytesReader(w,r.Body,maxPanelProxyBody)}
	out,err:=http.NewRequestWithContext(r.Context(),r.Method,target,body)
	if err!=nil{http.Error(w,"invalid remote request",http.StatusBadRequest);return err}
	out.ContentLength=r.ContentLength
	copyAllowedHeaders(out.Header,r.Header,panelRequestHeaders)
	clientIP:=r.RemoteAddr
	if host,_,splitErr:=net.SplitHostPort(r.RemoteAddr);splitErr==nil{clientIP=host}
	if clientIP!=""{out.Header.Set("X-Forwarded-For",clientIP)}
	if r.Host!=""{out.Header.Set("X-Forwarded-Host",r.Host)}
	proto:="http";if r.TLS!=nil{proto="https"};out.Header.Set("X-Forwarded-Proto",proto)
	out.Header.Set("User-Agent","1Panel-Fleet-Proxy/1")
	resp,err:=client.Do(out)
	if err!=nil{
		if errors.Is(err, ErrCircuitOpen) {
			w.Header().Set("Retry-After", "15")
			http.Error(w, "remote node temporarily unavailable", http.StatusServiceUnavailable)
			return ErrCircuitOpen
		}
		var maxErr *http.MaxBytesError
		if errors.As(err,&maxErr){http.Error(w,"request body too large",http.StatusRequestEntityTooLarge);return err}
		http.Error(w,"remote panel unavailable",http.StatusBadGateway)
		return ErrPanelProxyUnavailable
	}
	defer resp.Body.Close()
	copyAllowedHeaders(w.Header(),resp.Header,panelResponseHeaders)
	// The same browser URL can refer to different nodes via CurrentNode.
	// Never allow a shared HTTP cache to reuse a remote response.
	w.Header().Set("Cache-Control","no-store")
	w.WriteHeader(resp.StatusCode)
	_,copyErr:=io.Copy(w,resp.Body)
	if copyErr!=nil{return ErrPanelProxyUnavailable}
	return nil
}

func NewLocalPanelProxy(socketPath string)http.Handler{
	sem:=make(chan struct{},16)
	dialer:=&net.Dialer{Timeout:3*time.Second}
	transport:=&http.Transport{
		DisableKeepAlives:true,DisableCompression:true,MaxResponseHeaderBytes:64<<10,ResponseHeaderTimeout:10*time.Minute,
		DialContext:func(ctx context.Context,network,address string)(net.Conn,error){
			if address!="unix:80"{return nil,ErrPanelProxyUnavailable}
			st,err:=os.Lstat(socketPath)
			if err!=nil||st.Mode()&os.ModeSocket==0{return nil,ErrPanelProxyUnavailable}
			return dialer.DialContext(ctx,"unix",socketPath)
		},
	}
	client:=&http.Client{Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		select{case sem<-struct{}{}:defer func(){<-sem}();default:http.Error(w,"panel proxy busy",http.StatusTooManyRequests);return}
		if TerminalRoute(r.Method,r.URL){
			if !TerminalRequestAllowed(r)||!validTerminalIdentity(r.Header,time.Now()){http.Error(w,"terminal authorization required",403);return}
			if !supportsNativeTerminalLease(r.Context(),client){http.Error(w,"native Agent terminal lease unavailable",503);return}
			proxyTerminal(w,r,transport,&url.URL{Scheme:"http",Host:"unix"},true)
			return
		}
		if !PanelAgentRequestAllowed(r.Method,r.URL,r.Header){http.NotFound(w,r);return}
		query,_:=url.ParseQuery(r.URL.RawQuery);query.Del("operateNode");query.Del("fleetNodeId")
		u:=&url.URL{Scheme:"http",Host:"unix",Path:r.URL.Path,RawQuery:query.Encode()}
		var body io.Reader
		if r.Body!=nil&&r.Body!=http.NoBody&&r.ContentLength!=0{body=http.MaxBytesReader(w,r.Body,maxPanelProxyBody)}
		req,err:=http.NewRequestWithContext(r.Context(),r.Method,u.String(),body)
		if err!=nil{http.Error(w,"invalid request",400);return}
		req.ContentLength=r.ContentLength
		copyAllowedHeaders(req.Header,r.Header,panelRequestHeaders)
		if forwardedHost:=r.Header.Get("X-Forwarded-Host");forwardedHost!=""{req.Host=forwardedHost}
		req.Header.Set("User-Agent","1Panel-Fleet-Agent/1")
		resp,err:=client.Do(req)
		if err!=nil{
			var maxErr *http.MaxBytesError
			if errors.As(err,&maxErr){http.Error(w,"request body too large",413);return}
			http.Error(w,"local 1Panel Agent unavailable",503);return
		}
		defer resp.Body.Close()
		copyAllowedHeaders(w.Header(),resp.Header,panelResponseHeaders)
		w.Header().Set("Cache-Control","no-store")
		w.WriteHeader(resp.StatusCode)
		_,_=io.Copy(w,resp.Body)
	})
}
