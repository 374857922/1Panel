package fleet

import (
	"context"
	"errors"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const terminalUserHeader = "X-Panel-User-ID"
const terminalSessionHeader = "X-Panel-Auth-Session-ID"
const terminalLeaseHeader = "X-Panel-Auth-Lease-Until"

// Only existing local/container terminals and their session management APIs.
// SSH host management and arbitrary WebSocket upgrades remain excluded.
func TerminalRoute(method string, u *url.URL) bool {
	if u == nil || u.IsAbs() || u.Opaque != "" || u.Host != "" || u.RawPath != "" || u.User != nil || u.Fragment != "" || len(u.RawQuery) > 16<<10 {
		return false
	}
	if _, err := url.ParseQuery(u.RawQuery); err != nil { return false }
	switch u.Path {
	case "/api/v2/hosts/terminal/local", "/api/v2/hosts/terminal/container":
		return method == http.MethodGet
	case "/api/v2/hosts/terminal/sessions/search", "/api/v2/hosts/terminal/sessions/close", "/api/v2/hosts/terminal/sessions/closeAll":
		return method == http.MethodPost
	}
	return false
}

func TerminalRequestAllowed(r *http.Request) bool {
	if r == nil || !TerminalRoute(r.Method,r.URL) || r.ContentLength > 64<<10 { return false }
	if r.Method == http.MethodGet && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) { return false }
	if websocket.IsWebSocketUpgrade(r) {
		return r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"),"websocket")
	}
	if r.Header.Get("Upgrade") != "" { return false }
	for _, value := range r.Header.Values("Connection") {
		for _, token := range strings.Split(value,",") {
			if strings.EqualFold(strings.TrimSpace(token),"upgrade") { return false }
		}
	}
	return true
}

func validTerminalIdentity(h http.Header, now time.Time) bool {
	user,session := h.Get(terminalUserHeader),h.Get(terminalSessionHeader)
	if len(user)==0 || len(user)>128 || len(session)!=64 { return false }
	if _,err:=hex.DecodeString(session);err!=nil{return false}
	ms,err:=strconv.ParseInt(h.Get(terminalLeaseHeader),10,64)
	if err!=nil{return false}
	until:=time.UnixMilli(ms)
	return until.After(now)&&!until.After(now.Add(95*time.Second))
}

func terminalOriginAllowed(r *http.Request) bool {
	if !websocket.IsWebSocketUpgrade(r) { return true }
	if r.Header.Get("Sec-Fetch-Site")!="" && r.Header.Get("Sec-Fetch-Site")!="same-origin" { return false }
	values:=r.Header.Values("Origin")
	if len(values)!=1{return false}
	u,err:=url.Parse(values[0])
	return err==nil&&u.Scheme=="https"&&strings.EqualFold(u.Host,r.Host)&&u.User==nil&&u.Path==""&&u.RawQuery==""&&!u.ForceQuery&&u.Fragment==""
}

// ProxyTerminalRequest is separate from the ordinary HTTP bridge. The caller
// must authenticate the interactive session and set its short-lived identity.
func ProxyTerminalRequest(w http.ResponseWriter,r *http.Request,client *http.Client,endpoint AgentEndpoint){
	if client==nil||client.Transport==nil||endpoint.URL()==""||r.TLS==nil||!TerminalRequestAllowed(r)||!terminalOriginAllowed(r)||!validTerminalIdentity(r.Header,time.Now()){
		http.Error(w,"remote terminal denied",403);return
	}
	target,err:=url.Parse(endpoint.URL())
	if err!=nil{http.Error(w,"remote terminal unavailable",502);return}
	proxyTerminal(w,r,client.Transport,target,false)
}

func proxyTerminal(w http.ResponseWriter,r *http.Request,transport http.RoundTripper,target *url.URL,local bool){
	ms,_:=strconv.ParseInt(r.Header.Get(terminalLeaseHeader),10,64)
	ctx,cancel:=context.WithDeadline(r.Context(),time.UnixMilli(ms))
	defer cancel()
	r=r.WithContext(ctx)
	if r.Body!=nil&&r.Body!=http.NoBody{r.Body=http.MaxBytesReader(w,r.Body,64<<10)}
	proxy:=&httputil.ReverseProxy{
		Transport:transport,
		Rewrite:func(pr *httputil.ProxyRequest){
			pr.SetURL(target)
			q:=pr.In.URL.Query();q.Del("operateNode");q.Del("fleetNodeId")
			pr.Out.URL.RawQuery=q.Encode()
			// Keep only the native handshake and trusted identity fields.
			pr.Out.Header=make(http.Header)
			copyAllowedHeaders(pr.Out.Header,pr.In.Header,panelRequestHeaders)
			copyAllowedHeaders(pr.Out.Header,pr.In.Header,[]string{terminalUserHeader,terminalSessionHeader,terminalLeaseHeader,"Origin","Accept-Language","Sec-WebSocket-Key","Sec-WebSocket-Version","Sec-WebSocket-Protocol","Sec-WebSocket-Extensions"})
			if websocket.IsWebSocketUpgrade(pr.In){pr.Out.Header.Set("Connection","Upgrade");pr.Out.Header.Set("Upgrade","websocket")}
			if local {
				pr.Out.Host=pr.In.Header.Get("X-Forwarded-Host")
			}else{
				pr.Out.Host=target.Host
				for _,name:=range []string{"X-Forwarded-For","X-Forwarded-Host","X-Forwarded-Proto"}{pr.Out.Header.Del(name)}
				pr.SetXForwarded()
				pr.Out.Header.Set("X-Forwarded-Host",pr.In.Host)
			}
		},
		ModifyResponse:func(resp *http.Response)error{
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Location")
			return nil
		},
		ErrorHandler:func(w http.ResponseWriter,_ *http.Request,err error){
			if errors.Is(err, ErrCircuitOpen) {
				w.Header().Set("Retry-After", "15")
				http.Error(w, "remote node temporarily unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Error(w,"remote terminal unavailable",502)
		},
	}
	proxy.ServeHTTP(w,r)
}

// Query only the fixed internal Unix-socket endpoint; never expose it through
// the remote allowlist. Older Agents that ignore leases must fail closed.
func supportsNativeTerminalLease(ctx context.Context,client *http.Client)bool{
	ctx,cancel:=context.WithTimeout(ctx,3*time.Second);defer cancel()
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,"http://unix/api/v2/internal/terminal/capabilities",nil)
	if err!=nil{return false}
	resp,err:=client.Do(req)
	if err!=nil{return false}
	defer resp.Body.Close()
	if resp.StatusCode!=200{return false}
	raw,err:=io.ReadAll(io.LimitReader(resp.Body,4097))
	if err!=nil||len(raw)>4096{return false}
	var body struct{Code int `json:"code"`;Data struct{APIKeyLeaseVersion int `json:"apiKeyLeaseVersion"`} `json:"data"`}
	return json.Unmarshal(raw,&body)==nil&&body.Code==200&&body.Data.APIKeyLeaseVersion>=1
}
