//go:build linux

package fleet

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPanelAgentPathAllowlist(t *testing.T){
	for _,tc:=range []struct{method,path string;want bool}{
		{"GET","/api/v2/files/search",true},{"POST","/api/v2/containers/operate",true},{"GET","/api/v2/backups/list",true},{"GET","/api/v2/commands/list",true},
		{"GET","/api/v2/hosts/monitor/search",true},{"GET","/api/v2/core/fleet/nodes",false},
		{"POST","/api/v2/auth/login",false},{"POST","/api/v2/internal/terminal/sessions/revoke",false},
		{"GET","/api/v2/hosts/terminal/local",false},{"GET","/api/v2/containers/terminal",false},{"GET","/api/v2/files/%2e%2e/core/settings",false},
		{"GET","/api/v2/dashboard/base/os",true},{"GET","/api/v2/dashboard/base/all/all",true},{"GET","/api/v2/dashboard/current/all/all",true},
		{"GET","/api/v2/dashboard/current/top/cpu",true},{"POST","/api/v2/dashboard/app/launcher/option",true},
		{"POST","/api/v2/dashboard/system/restart/reboot",false},{"POST","/api/v2/dashboard/base/os",false},{"GET","/api/v2/dashboard/internal",false},
		{"GET","/api/v2/openresty/status",true},{"POST","/api/v2/openresty/scope",true},{"POST","/api/v2/openresty/update",true},
		{"POST","/api/v2/openresty/unknown",false},{"DELETE","/api/v2/openresty/status",false},
		{"POST","/api/v2/runtimes/search",true},{"GET","/api/v2/runtimes/7",true},{"GET","/api/v2/runtimes/php/7/extensions",true},{"GET","/api/v2/runtimes/php/fpm/status/7",true},{"GET","/api/v2/runtimes/installed/delete/check/7",true},{"POST","/api/v2/runtimes/php/extensions/push",false},{"POST","/api/v2/runtimes/unknown",false},{"GET","/api/v2/runtimes/0",false},
		{"POST","/api/v2/process/snapshot",true},{"POST","/api/v2/process/stop",true},{"POST","/api/v2/process/listening",true},{"GET","/api/v2/process/123",true},{"GET","/api/v2/process/ws",false},{"GET","/api/v2/process/123/extra",false},
		{"GET","/api/v2/hosts/network",true},{"POST","/api/v2/hosts/network/address",false},{"POST","/api/v2/hosts/network/routes/del",false},{"POST","/api/v2/hosts/network/routes/check",true},{"POST","/api/v2/hosts/network/guarded/address",true},{"POST","/api/v2/hosts/network/guarded/confirm",true},
		{"POST","/api/v2/hosts/firewall/rules/search",true},{"POST","/api/v2/hosts/firewall/rules/rollback-preview",true},{"POST","/api/v2/hosts/firewall/rules/guarded/update",true},{"POST","/api/v2/hosts/firewall/rules/guarded/confirm",true},{"POST","/api/v2/hosts/firewall/rules",false},{"POST","/api/v2/hosts/firewall/rules/update",false},{"POST","/api/v2/hosts/firewall/operate",false},{"POST","/api/v2/hosts/firewall/settings/whitelist/delete",false},{"GET","/api/v2/hosts/firewall/settings",true},{"POST","/api/v2/hosts/firewall/future",false},
		{"CONNECT","/api/v2/files/search",false},{"GET","/api/v2/files//search",false},
	}{
		u,err:=url.Parse(tc.path);if err!=nil{t.Fatal(err)}
		if got:=PanelAgentPathAllowed(tc.method,u);got!=tc.want{t.Errorf("%s %s got %v want %v",tc.method,tc.path,got,tc.want)}
	}
}

func TestPanelAgentRejectsWebSocketUpgrade(t *testing.T){
	u,_:=url.Parse("/api/v2/containers/list")
	h:=make(http.Header);h.Set("Connection","keep-alive, Upgrade");h.Set("Upgrade","websocket")
	if PanelAgentRequestAllowed(http.MethodGet,u,h){t.Fatal("websocket upgrade accepted")}
}

func TestLocalPanelProxyHeaderBoundaryAndBody(t *testing.T){
	socket:=filepath.Join(t.TempDir(),"agent.sock")
	listener,err:=net.Listen("unix",socket);if err!=nil{t.Fatal(err)}
	defer listener.Close()
	server:=&http.Server{Handler:http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.URL.Path!="/api/v2/files/upload"||r.URL.Query().Get("q")!="x"||r.URL.Query().Get("operateNode")!=""{t.Errorf("unexpected target: %s",r.URL)}
		if r.Header.Get("Cookie")!=""||r.Header.Get("Authorization")!=""||r.Header.Get("X-CSRF-Token")!=""{t.Error("credential header crossed the Agent boundary")}
		if r.Header.Get("X-Panel-User")!="admin"{t.Error("audit identity missing")}
		body,_:=io.ReadAll(r.Body);if string(body)!="payload"{t.Errorf("body: %q",body)}
		w.Header().Set("Cache-Control","public, max-age=3600")
		w.Header().Set("X-Op-Resolved","eyJvayI6dHJ1ZX0")
		w.Header().Set("Content-Type","application/json")
		w.WriteHeader(201);_,_=w.Write([]byte("ok"))
	})}
	go server.Serve(listener);defer server.Close()
	proxy:=NewLocalPanelProxy(socket)
	req:=httptest.NewRequest("POST","/api/v2/files/upload?q=x&operateNode=evil",strings.NewReader("payload"))
	req.Header.Set("Connection","keep-alive");req.Header.Set("Cookie","session=secret");req.Header.Set("Authorization","Bearer secret");req.Header.Set("X-CSRF-Token","secret");req.Header.Set("X-Panel-User","admin")
	w:=httptest.NewRecorder();proxy.ServeHTTP(w,req)
	if w.Code!=201||w.Body.String()!="ok"||w.Header().Get("X-Op-Resolved")==""||w.Header().Get("Cache-Control")!="no-store"{t.Fatalf("proxy response %d %s",w.Code,w.Body.String())}
}

func TestProxyPanelRequestRejectsUnapprovedRoute(t *testing.T){
	w:=httptest.NewRecorder()
	req:=httptest.NewRequest("GET","/api/v2/core/settings/search",nil)
	err:=ProxyPanelRequest(w,req,&http.Client{},AgentEndpoint{})
	if err==nil||w.Code!=403{t.Fatalf("got %d %v",w.Code,err)}
}

func TestLocalPanelProxyRejectsNonSocket(t *testing.T){
	file:=filepath.Join(t.TempDir(),"not-socket")
	if err:=os.WriteFile(file,[]byte("x"),0600);err!=nil{t.Fatal(err)}
	h:=NewLocalPanelProxy(file)
	w:=httptest.NewRecorder();h.ServeHTTP(w,httptest.NewRequest("GET","/api/v2/files/search",nil))
	if w.Code!=503{t.Fatalf("got %d",w.Code)}
}
