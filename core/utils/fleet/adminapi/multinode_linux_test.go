//go:build linux

package adminapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testDocker struct{id string;calls atomic.Int32}
func(d *testDocker)List(context.Context)([]fleet.ContainerSummary,error){
	return []fleet.ContainerSummary{{ID:d.id,Names:[]string{"/test"},Image:"test",State:"running"}},nil
}
func(d *testDocker)Operate(_ context.Context,a fleet.ContainerAction)error{
	if a.ID!=d.id{return fleet.ErrDockerUnavailable}
	d.calls.Add(1)
	return nil
}

// Two independent mTLS listeners and client keypairs, with distinct Docker
// backends. The request starts at the Core management HTTP API and traverses
// the actual registry, certificate pin and private TCP transport.
func TestTwoNodeDockerIsolation(t *testing.T){
	gin.SetMode(gin.TestMode)
	db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"fleet.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)})
	if err!=nil{t.Fatal(err)}
	raw,err:=db.DB();if err!=nil{t.Fatal(err)};raw.SetMaxOpenConns(1);defer raw.Close()
	for _,migrate:=range []func(*gorm.DB)error{registry.Migrate,registry.MigrateCredentials,registry.MigrateManagement,registry.MigrateHealth,registry.MigrateOperations}{
		if err=migrate(db);err!=nil{t.Fatal(err)}
	}
	m:=registry.NewManagement(db)
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	now:=time.Now().UTC().Truncate(time.Second)
	ca,err:=fleet.NewCertificateAuthority(cp,now,5*365*24*time.Hour);if err!=nil{t.Fatal(err)}
	var ip string
	addrs,_:=net.InterfaceAddrs()
	for _,addr:=range addrs{
		p,e:=netip.ParsePrefix(addr.String())
		if e==nil&&p.Addr().Is4()&&p.Addr().IsPrivate(){ip=p.Addr().String();break}
	}
	if ip==""{t.Fatal("private IPv4 required for two-node integration test")}
	type credentials struct{cert,key []byte}
	keys:=map[string]credentials{}
	ctx:=context.Background()
	makeNode:=func(name,id string)(registry.Node,*testDocker){
		t.Helper()
		ln,e:=net.Listen("tcp",net.JoinHostPort(ip,"0"));if e!=nil{t.Fatal(e)}
		t.Cleanup(func(){ln.Close()})
		endpoint,e:=fleet.ParseAgentEndpoint("https://"+ln.Addr().String());if e!=nil{t.Fatal(e)}
		inv,e:=m.Issue(ctx,"admin",name,endpoint.URL(),time.Minute);if e!=nil{t.Fatal(e)}
		ak,csr,e:=fleet.GenerateAgentKeyAndCSR();if e!=nil{t.Fatal(e)}
		n,e:=m.Consume(ctx,"admin",inv.Token,csr);if e!=nil{t.Fatal(e)}
		if e=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);e!=nil{t.Fatal(e)}
		ac,e:=m.IssueCertificate(ctx,"admin",n.ID,cp,ca,24*time.Hour);if e!=nil{t.Fatal(e)}
		cc,ck,e:=ca.IssueControlPlaneClientCertificate(cp,n.ID,now,24*time.Hour);if e!=nil{t.Fatal(e)}
		keys[n.ID]=credentials{cc,ck}
		p:=fleet.Pairing{ControlPlaneID:cp,NodeID:n.ID,Endpoint:endpoint.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(ac),CoreCertificate:string(cc)}
		check,e:=fleet.PinnedCoreAuthorizer(p);if e!=nil{t.Fatal(e)}
		cfg,e:=fleet.NewAgentTLSConfig([]byte(p.CA),ac,ak,cp,n.ID,endpoint,check);if e!=nil{t.Fatal(e)}
		d:=&testDocker{id:id}
		panel:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
			if r.Header.Get("Cookie")!=""||r.Header.Get("Authorization")!=""||r.Header.Get("X-CSRF-Token")!=""{http.Error(w,"credential header leaked",400);return}
			if r.Header.Get("X-Panel-User")!="admin"{http.Error(w,"audit identity missing",400);return}
			if r.Header.Get("X-Forwarded-Host")!="panel.example"||r.Header.Get("X-Forwarded-Proto")!="http"||r.Header.Get("X-Forwarded-For")!="192.0.2.10"{http.Error(w,"forwarding metadata missing or incorrect",400);return}
			if r.URL.Query().Get("operateNode")!=""{http.Error(w,"routing query leaked",400);return}
			w.Header().Set("X-Op-Resolved","eyJvayI6dHJ1ZX0")
			w.Header().Set("Content-Type","application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"node":name,"path":r.URL.Path})
		})
		// Each node has its own Unix-socket Agent backend, as in deployment.
		socket:=filepath.Join(t.TempDir(),"agent.sock")
		unix,e:=net.Listen("unix",socket);if e!=nil{t.Fatal(e)}
		local:=&http.Server{Handler:panel,ReadHeaderTimeout:3*time.Second}
		localDone:=make(chan error,1);go func(){localDone<-local.Serve(unix)}()
		t.Cleanup(func(){_ = local.Close();<-localDone})
		srv:=&http.Server{TLSConfig:cfg,Handler:fleet.AgentHandlerWithPanelProxy(p,check,d,fleet.NewLocalPanelProxy(socket)),ReadHeaderTimeout:3*time.Second}
		done:=make(chan error,1);go func(){done<-srv.ServeTLS(ln,"","")}()
		t.Cleanup(func(){_ = srv.Close();<-done})
		return n,d
	}
	a,da:=makeNode("node-a",strings.Repeat("a",64))
	b,dbk:=makeNode("node-b",strings.Repeat("b",64))
	// Exercise the native bridge over two independent mTLS endpoints and
	// Unix sockets. These are synthetic Agent handlers, not deployed 1Panel.
	for _,n:=range []registry.Node{a,b}{
		endpoint,e:=fleet.ParseAgentEndpoint(n.Endpoint);if e!=nil{t.Fatal(e)}
		k:=keys[n.ID]
		client,e:=fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(),k.cert,k.key,cp,n.ID,endpoint,m.AuthorizeAgentPeer);if e!=nil{t.Fatal(e)}
		for _,route:=range []struct{method,path string}{
			{"GET","/api/v2/dashboard/base/os"},
			{"GET","/api/v2/dashboard/current/all/all"},
			{"GET","/api/v2/files/search"},
			{"POST","/api/v2/containers/search"},
			{"POST","/api/v2/websites/search"},
			{"POST","/api/v2/databases/search"},
			{"POST","/api/v2/apps/installed/search"},
			{"POST","/api/v2/hosts/firewall/rules/search"},
			{"POST","/api/v2/cronjobs/search"},
			{"GET","/api/v2/openresty/status"},
		}{
			req:=httptest.NewRequest(route.method,route.path+"?q=ok&operateNode=attacker",strings.NewReader("{}"))
			req.Host="panel.example";req.RemoteAddr="192.0.2.10:443"
			req.Header.Set("Content-Type","application/json")
			req.Header.Set("X-Forwarded-For","203.0.113.99");req.Header.Set("X-Forwarded-Host","attacker.example");req.Header.Set("X-Forwarded-Proto","https")
			req.Header.Set("Cookie","session=secret");req.Header.Set("Authorization","Bearer secret");req.Header.Set("X-CSRF-Token","secret");req.Header.Set("X-Panel-User","admin")
			w:=httptest.NewRecorder()
			if e=fleet.ProxyPanelRequest(w,req,client,endpoint);e!=nil{t.Fatalf("native proxy %s %s: %v",n.Name,route.path,e)}
			var got struct{Node string `json:"node"`;Path string `json:"path"`}
			if w.Code!=200||json.Unmarshal(w.Body.Bytes(),&got)!=nil||got.Node!=n.Name||got.Path!=route.path||w.Header().Get("X-Op-Resolved")==""{t.Fatalf("native proxy node %s: status=%d body=%s",n.Name,w.Code,w.Body.String())}
		}
		client.CloseIdleConnections()
	}

	router:=gin.New()
	API{Store:m,Authorize:func(*gin.Context)(string,error){return "admin",nil},LoadCA:func()(string,*fleet.CertificateAuthority,error){return cp,ca,nil},LoadClient:func(_,node string,_ []byte)([]byte,[]byte,error){k:=keys[node];return k.cert,k.key,nil}}.Register(router.Group("/fleet"))
	call:=func(method,path,body string,want int)[]byte{
		t.Helper()
		r:=httptest.NewRequest(method,"https://panel.invalid/fleet"+path,strings.NewReader(body));r.Header.Set("Content-Type","application/json")
		w:=httptest.NewRecorder();router.ServeHTTP(w,r)
		if w.Code!=want{t.Fatalf("%s %s: got %d want %d: %s",method,path,w.Code,want,w.Body.String())}
		return w.Body.Bytes()
	}
	for _,n:=range []registry.Node{a,b}{
		var v struct{Data []fleet.ContainerSummary}
		if e:=json.Unmarshal(call("GET","/nodes/"+n.ID+"/docker/containers","",200),&v);e!=nil||len(v.Data)!=1{t.Fatalf("list: %v %v",v,e)}
		want:=da.id;if n.ID==b.ID{want=dbk.id};if v.Data[0].ID!=want{t.Fatal("cross-node list")}
	}
	action:=func(n registry.Node,id,op string,want int){
		v,_:=json.Marshal(fleet.ContainerAction{ID:id,Action:op})
		call("POST","/nodes/"+n.ID+"/docker/action",string(v),want)
	}
	action(a,da.id,"stop",200)
	action(b,dbk.id,"restart",200)
	action(a,dbk.id,"start",502)
	action(a,da.id,"remove",400)
	if da.calls.Load()!=1||dbk.calls.Load()!=1{t.Fatal("cross-node or invalid execution")}
	if e:=m.SetEnabled(ctx,"admin",a.ID,false);e!=nil{t.Fatal(e)}
	action(a,da.id,"start",409)
	action(b,dbk.id,"start",200)
	if da.calls.Load()!=1||dbk.calls.Load()!=2{t.Fatal("disable isolation failed")}
	ops,e:=m.Operations(ctx,a.ID,10);if e!=nil||len(ops)!=2{t.Fatalf("audit: %v %v",ops,e)}
	var confirmed,unknown int
	for _,o:=range ops{if o.State=="confirmed"{confirmed++};if o.State=="unknown"{unknown++}}
	if confirmed!=1||unknown!=1{t.Fatal("wrong operation outcomes")}
	// Every attempted Docker side effect must have a matching lifecycle audit:
	// intent is recorded before dispatch, then confirmed/unknown is committed
	// with the terminal operation state.
	events,e:=m.Audit(ctx,0,100)
	if e!=nil{t.Fatal(e)}
	states:=map[string]int{}
	for _,event:=range events{
		if event.TargetID==a.ID&&strings.HasPrefix(event.Action,"docker.") {
			states[event.Action]++
			if event.ResourceType!="container"||event.OperationID==""||event.ResourceID=="" {
				t.Fatalf("Docker audit event missing resource context: %+v",event)
			}
			if event.Action=="docker.stop.started"||event.Action=="docker.stop.confirmed" {
				if event.ResourceID!=da.id {t.Fatalf("wrong audited container: %+v",event)}
			}
			if event.Action=="docker.start.started"||event.Action=="docker.start.unknown" {
				if event.ResourceID!=dbk.id {t.Fatalf("wrong audited container: %+v",event)}
			}
		}
	}
	if states["docker.stop.started"]!=1||states["docker.stop.confirmed"]!=1||
		states["docker.start.started"]!=1||states["docker.start.unknown"]!=1{
		t.Fatalf("Docker audit lifecycle incomplete: %#v",states)
	}
}
