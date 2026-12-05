//go:build linux

package adminapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testDocker struct {
	id string
	calls atomic.Int32
	block atomic.Bool
	entered chan struct{}
	cancelled chan struct{}
}
func(d *testDocker)List(context.Context)([]fleet.ContainerSummary,error){
	return []fleet.ContainerSummary{{ID:d.id,Names:[]string{"/test"},Image:"test",State:"running"}},nil
}
func(d *testDocker)Operate(ctx context.Context,a fleet.ContainerAction)error{
	if a.ID!=d.id{return fleet.ErrDockerUnavailable}
	d.calls.Add(1)
	if d.block.Load() {
		close(d.entered)
		<-ctx.Done()
		close(d.cancelled)
		return ctx.Err()
	}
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
		d:=&testDocker{id:id,entered:make(chan struct{}),cancelled:make(chan struct{})}
		filePath:=filepath.Join(t.TempDir(),"same-name.bin")
		var taskMu sync.Mutex
		tasks:=map[string]int{}
		panel:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
			if r.Method==http.MethodGet&&r.URL.Path=="/api/v2/internal/terminal/capabilities"{w.Header().Set("Content-Type","application/json");_,_=io.WriteString(w,`{"code":200,"data":{"apiKeyLeaseVersion":1}}`);return}
			if r.Header.Get("Cookie")!=""||r.Header.Get("Authorization")!=""||r.Header.Get("X-CSRF-Token")!=""{http.Error(w,"credential header leaked",400);return}
			if r.Header.Get("X-Panel-User")!="admin"{http.Error(w,"audit identity missing",400);return}
			// Separate catalog IDs on each node deliberately prevent accidental ID reuse.
			catalogID:=uint64(17);if strings.HasPrefix(id,"b"){catalogID=29}
			if r.Header.Get("X-Forwarded-Host")==""&&r.Method==http.MethodGet{
				switch r.URL.Path{
				case "/api/v2/apps/detail/node/redis/7.4":
					_ = json.NewEncoder(w).Encode(map[string]any{"code":200,"data":map[string]any{"id":catalogID}});return
				case "/api/v2/apps/installed/info/1":
					_ = json.NewEncoder(w).Encode(map[string]any{"code":200,"data":map[string]any{"id":1,"name":name,"appKey":"redis","version":"7.3","env":map[string]string{"PASSWORD":"secret-test-value"}}});return
				}
			}
			// Orchestrator requests intentionally carry no browser forwarding headers.
			if r.Header.Get("X-Forwarded-Host")==""&&r.Method==http.MethodPost{
				taskMu.Lock();defer taskMu.Unlock()
				var req struct{TaskID string `json:"taskID"`;Name string `json:"name"`;AppDetailID uint64 `json:"appDetailId"`;InstallID uint64 `json:"installId"`;Operate string `json:"operate"`}
				if json.NewDecoder(r.Body).Decode(&req)!=nil{http.Error(w,"bad task request",400);return}
				w.Header().Set("Content-Type","application/json")
				switch r.URL.Path{
				case "/api/v2/apps/installed/search":
					_ = json.NewEncoder(w).Encode(map[string]any{"code":200,"data":map[string]any{"total":1,"items":[]map[string]any{{"id":1,"name":name,"appKey":"redis","version":"7.3","status":"Running","env":map[string]string{"PASSWORD":"secret-test-value"}}}}});return
				case "/api/v2/apps/install":
					if req.AppDetailID!=catalogID||req.TaskID==""{http.Error(w,"wrong catalog ID",400);return}
					tasks[req.TaskID]=0;_,_=io.WriteString(w,`{"code":200}`);return
				case "/api/v2/apps/installed/op":
					if req.InstallID!=1||req.Operate!="sync"{http.Error(w,"wrong app",400);return}
					_,_=io.WriteString(w,`{"code":200}`);return
				case "/api/v2/containers/compose/test":
					if req.Name!=name||req.TaskID!=""{http.Error(w,"wrong preflight target",400);return}
					_,_=io.WriteString(w,`{"code":200,"data":true}`);return
				case "/api/v2/containers/compose":
					if _,e:=uuid.Parse(req.TaskID);e!=nil||req.Name!=name||req.TaskID=="a1b2c3d4-e5f6-4789-8abc-0123456789ab"{http.Error(w,"wrong native target",400);return}
					if _,exists:=tasks[req.TaskID];exists{http.Error(w,"duplicate native task",409);return}
					tasks[req.TaskID]=0
					_,_=io.WriteString(w,`{"code":200}`);return
				case "/api/v2/logs/tasks/search":
					count,exists:=tasks[req.TaskID];if !exists{_,_=io.WriteString(w,`{"code":200,"data":{"items":[]}}`);return}
					tasks[req.TaskID]=count+1
					state:="Executing";if count>0{state="Success"}
					_ = json.NewEncoder(w).Encode(map[string]any{"code":200,"data":map[string]any{"items":[]map[string]string{{"id":req.TaskID,"status":state}}}});return
				default:http.Error(w,"unexpected orchestration request",400);return
				}
			}
			if fleet.TerminalRoute(r.Method,r.URL){
				if r.Header.Get("X-Panel-User-ID")!="admin-id"||r.Header.Get("X-Panel-Auth-Session-ID")!=strings.Repeat("a",64)||r.URL.Query().Get("operateNode")!=""{http.Error(w,"terminal identity or routing",400);return}
				if !websocket.IsWebSocketUpgrade(r){w.WriteHeader(200);return}
				upgrader:=websocket.Upgrader{}
				conn,err:=upgrader.Upgrade(w,r,nil);if err!=nil{return};defer conn.Close()
				kind,msg,err:=conn.ReadMessage();if err!=nil{return}
				_ = conn.WriteMessage(kind,append([]byte(name+":"),msg...))
				return
			}
			if r.Header.Get("X-Forwarded-Host")!="panel.example"||r.Header.Get("X-Forwarded-Proto")!="http"||r.Header.Get("X-Forwarded-For")!="192.0.2.10"{http.Error(w,"forwarding metadata missing or incorrect",400);return}
			if r.URL.Query().Get("operateNode")!=""{http.Error(w,"routing query leaked",400);return}
			// A disk-backed stand-in for native file handlers. Two nodes use
			// the same logical filename but physically independent files.
			if r.Method==http.MethodPost&&r.URL.Path=="/api/v2/files/chunkupload" {
				if err:=r.ParseMultipartForm(8<<20);err!=nil{http.Error(w,"invalid multipart",400);return}
				defer r.MultipartForm.RemoveAll()
				if r.FormValue("filename")!="same-name.bin"{http.Error(w,"filename",400);return}
				chunk,_,err:=r.FormFile("chunk");if err!=nil{http.Error(w,"missing chunk",400);return};defer chunk.Close()
				flag:=os.O_CREATE|os.O_WRONLY|os.O_APPEND
				if r.FormValue("chunkIndex")=="0"{flag=os.O_CREATE|os.O_WRONLY|os.O_TRUNC}
				f,err:=os.OpenFile(filePath,flag,0600);if err!=nil{http.Error(w,"open",500);return}
				_,err=io.Copy(f,chunk);closeErr:=f.Close()
				if err!=nil||closeErr!=nil{http.Error(w,"write",500);return}
				w.WriteHeader(200);return
			}
			if r.Method==http.MethodGet&&r.URL.Path=="/api/v2/files/download" {
				if r.URL.Query().Get("path")!="/tmp/same-name.bin"{http.Error(w,"path",400);return}
				f,err:=os.Open(filePath);if err!=nil{http.NotFound(w,r);return};defer f.Close()
				st,err:=f.Stat();if err!=nil{http.Error(w,"stat",500);return}
				w.Header().Set("Content-Disposition","attachment; filename=same-name.bin")
				http.ServeContent(w,r,"same-name.bin",st.ModTime(),f);return
			}
			// Consume native JSON bodies before returning a response, like the real bind handlers.
			if _,err:=io.Copy(io.Discard,r.Body);err!=nil{http.Error(w,"request read",400);return}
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
			{"POST","/api/v2/apps/install"},
			{"POST","/api/v2/apps/installed/op"},
			{"POST","/api/v2/containers/compose"},
			{"POST","/api/v2/containers/compose/operate"},
			{"POST","/api/v2/files/batch/check"},
			{"POST","/api/v2/files/save"},
			{"POST","/api/v2/logs/tasks/search"},
			{"POST","/api/v2/logs/tasks/read"},
			{"GET","/api/v2/logs/tasks/executing/count"},
		}{
			var body io.Reader
			if route.method==http.MethodPost{body=strings.NewReader("{}")}
			req:=httptest.NewRequest(route.method,route.path+"?q=ok&operateNode=attacker",body)
			req.Host="panel.example";req.RemoteAddr="192.0.2.10:443"
			req.Header.Set("Content-Type","application/json")
			req.Header.Set("X-Forwarded-For","203.0.113.99");req.Header.Set("X-Forwarded-Host","attacker.example");req.Header.Set("X-Forwarded-Proto","https")
			req.Header.Set("Cookie","session=secret");req.Header.Set("Authorization","Bearer secret");req.Header.Set("X-CSRF-Token","secret");req.Header.Set("X-Panel-User","admin")
			w:=httptest.NewRecorder()
			if e=fleet.ProxyPanelRequest(w,req,client,endpoint);e!=nil{t.Fatalf("native proxy %s %s: %v",n.Name,route.path,e)}
			var got struct{Node string `json:"node"`;Path string `json:"path"`}
			if w.Code!=200||json.Unmarshal(w.Body.Bytes(),&got)!=nil||got.Node!=n.Name||got.Path!=route.path||w.Header().Get("X-Op-Resolved")==""{t.Fatalf("native proxy node %s %s %s: status=%d body=%s",n.Name,route.method,route.path,w.Code,w.Body.String())}
		}
		client.CloseIdleConnections()
	}

	// Upload interleaved chunks to identical logical paths, then verify the
	// complete bytes and HTTP Range semantics through both proxy hops.
	payloads:=map[string][]byte{
		a.ID:bytes.Repeat([]byte("node-a-data\x00"),120000),
		b.ID:bytes.Repeat([]byte("node-b-data\xff"),120000),
	}
	nodes:=[]registry.Node{a,b}
	fileRequest:=func(n registry.Node,method,path string,body io.Reader,contentType,rangeHeader string)*httptest.ResponseRecorder{
		t.Helper()
		endpoint,e:=fleet.ParseAgentEndpoint(n.Endpoint);if e!=nil{t.Fatal(e)}
		k:=keys[n.ID]
		client,e:=fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(),k.cert,k.key,cp,n.ID,endpoint,m.AuthorizeAgentPeer);if e!=nil{t.Fatal(e)}
		defer client.CloseIdleConnections()
		req:=httptest.NewRequest(method,path,body)
		req.Host="panel.example";req.RemoteAddr="192.0.2.10:443"
		req.Header.Set("X-Panel-User","admin")
		if contentType!=""{req.Header.Set("Content-Type",contentType)}
		if rangeHeader!=""{req.Header.Set("Range",rangeHeader)}
		w:=httptest.NewRecorder()
		if e=fleet.ProxyPanelRequest(w,req,client,endpoint);e!=nil{t.Fatalf("file proxy %s %s: %v",n.Name,path,e)}
		return w
	}
	for index:=0;index<2;index++{
		for _,n:=range nodes{
			data:=payloads[n.ID];half:=len(data)/2
			var buf bytes.Buffer
			mw:=multipart.NewWriter(&buf)
			if e:=mw.WriteField("filename","same-name.bin");e!=nil{t.Fatal(e)}
			if e:=mw.WriteField("chunkIndex",string(rune('0'+index)));e!=nil{t.Fatal(e)}
			part,e:=mw.CreateFormFile("chunk","same-name.bin");if e!=nil{t.Fatal(e)}
			if _,e=part.Write(data[index*half:(index+1)*half]);e!=nil{t.Fatal(e)}
			if e=mw.Close();e!=nil{t.Fatal(e)}
			w:=fileRequest(n,http.MethodPost,"/api/v2/files/chunkupload",&buf,mw.FormDataContentType(),"")
			if w.Code!=200{t.Fatalf("upload %s: %d %s",n.Name,w.Code,w.Body.String())}
		}
	}
	for _,n:=range nodes{
		const download="/api/v2/files/download?path=%2Ftmp%2Fsame-name.bin"
		w:=fileRequest(n,http.MethodGet,download,nil,"","")
		if w.Code!=200||sha256.Sum256(w.Body.Bytes())!=sha256.Sum256(payloads[n.ID])||w.Header().Get("Content-Disposition")!="attachment; filename=same-name.bin"{
			t.Fatalf("full download corrupted or crossed nodes: %s %d",n.Name,w.Code)
		}
		w=fileRequest(n,http.MethodGet,download,nil,"","bytes=7-63")
		if w.Code!=206||!bytes.Equal(w.Body.Bytes(),payloads[n.ID][7:64])||!strings.HasPrefix(w.Header().Get("Content-Range"),"bytes 7-63/"){
			t.Fatalf("range download failed: %s %d %s",n.Name,w.Code,w.Header().Get("Content-Range"))
		}
	}

	// Browser -> Core -> mTLS Fleet Agent -> native Unix socket WebSocket.
	// A synthetic echo handler verifies routing and the native handshake,
	// never starts a shell or runs a command in CI.
	for _,n:=range nodes{
		endpoint,e:=fleet.ParseAgentEndpoint(n.Endpoint);if e!=nil{t.Fatal(e)}
		k:=keys[n.ID]
		client,e:=fleet.NewCoreStreamingHTTPClient(ca.CertificatePEM(),k.cert,k.key,cp,n.ID,endpoint,m.AuthorizeAgentPeer);if e!=nil{t.Fatal(e)}
		gateway:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
			r.Header.Set("X-Panel-User","admin")
			r.Header.Set("X-Panel-User-ID","admin-id")
			r.Header.Set("X-Panel-Auth-Session-ID",strings.Repeat("a",64))
			r.Header.Set("X-Panel-Auth-Lease-Until",strconv.FormatInt(time.Now().Add(90*time.Second).UnixMilli(),10))
			fleet.ProxyTerminalRequest(w,r,client,endpoint)
		}))
		dialer:=websocket.Dialer{TLSClientConfig:gateway.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),HandshakeTimeout:5*time.Second}
		base:="wss"+strings.TrimPrefix(gateway.URL,"https")
		for _,path:=range []string{"/api/v2/hosts/terminal/local","/api/v2/hosts/terminal/container"}{
			h:=http.Header{"Origin":[]string{gateway.URL},"Cookie":[]string{"session=secret"},"Authorization":[]string{"secret"}}
			conn,resp,e:=dialer.Dial(base+path+"?operateNode=ignored",h)
			if e!=nil{if resp!=nil{resp.Body.Close();t.Fatalf("terminal %s %s: %d %v",n.Name,path,resp.StatusCode,e)};t.Fatal(e)}
			_ = conn.SetReadDeadline(time.Now().Add(5*time.Second))
			if e=conn.WriteMessage(websocket.TextMessage,[]byte("probe"));e!=nil{conn.Close();t.Fatal(e)}
			_,got,e:=conn.ReadMessage();conn.Close()
			if e!=nil||string(got)!=n.Name+":probe"{t.Fatalf("terminal crossed nodes: %s %q %v",n.Name,got,e)}
		}
		for _,tc:=range []struct{path,origin string}{
			{"/api/v2/hosts/terminal/ssh",gateway.URL},
			{"/api/v2/containers/list",gateway.URL},
			{"/api/v2/hosts/terminal/local","https://other.invalid"},
			{"/api/v2/hosts/terminal/local",""},
		}{
			h:=http.Header{};if tc.origin!=""{h.Set("Origin",tc.origin)}
			conn,resp,e:=dialer.Dial(base+tc.path,h)
			if conn!=nil{conn.Close()}
			if e==nil||resp==nil||resp.StatusCode!=403{t.Fatalf("terminal denial: %s %v",tc.path,e)}
			resp.Body.Close()
		}
		gateway.Close()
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

	t.Run("native create runs once and reconciles each task",func(t *testing.T){
		if err:=m.SetEnabled(ctx,"admin",a.ID,true);err!=nil{t.Fatal(err)}
		targets:=[]nativeBatchTarget{}
		for _,node:=range []registry.Node{a,b}{
			n,err:=m.Get(ctx,node.ID);if err!=nil{t.Fatal(err)}
			h:=&fleet.Health{Protocol:fleet.ProtocolVersion,NodeID:n.ID,CPUs:2,Capabilities:[]string{"panel-proxy","docker"}}
			if err=m.RecordProbe(ctx,n,time.Now().UTC(),"online",h,1);err!=nil{t.Fatal(err)}
			body,_:=json.Marshal(map[string]any{"create":map[string]any{"name":n.Name,"from":"edit","file":"services: {}","taskID":cp},"operate":map[string]any{"operation":"start"}})
			targets=append(targets,nativeBatchTarget{NodeID:n.ID,Body:body})
		}
		preview,_:=json.Marshal(nativeBatchRequest{Action:"compose.deploy",Targets:targets,DryRun:true})
		var checked struct{Data []batchActionResult}
		if err:=json.Unmarshal(call("POST","/batch/native",string(preview),200),&checked);err!=nil||len(checked.Data)!=2{t.Fatalf("native preflight %+v %v",checked,err)}
		for _,item:=range checked.Data{if item.State!="ready"||item.OperationID!=""{t.Fatalf("preflight side effect %+v",item)}}
		req,_:=json.Marshal(nativeBatchRequest{Action:"compose.deploy",Targets:targets,Confirm:true})
		var results struct{Data []batchActionResult}
		if err:=json.Unmarshal(call("POST","/batch/native",string(req),200),&results);err!=nil||len(results.Data)!=2{t.Fatalf("native batch %+v %v",results,err)}
		seen:=map[string]bool{}
		for _,item:=range results.Data{
			if item.State!="submitted"||item.TaskID==""||seen[item.TaskID]{t.Fatalf("unexpected initial task %+v",item)}
			seen[item.TaskID]=true
			var result struct{Data batchActionResult}
			if err:=json.Unmarshal(call("POST","/nodes/"+item.NodeID+"/operations/"+item.OperationID+"/reconcile","{}",200),&result);err!=nil||result.Data.State!="confirmed"{t.Fatalf("reconcile %+v %v",result,err)}
			op,e:=m.Operation(ctx,item.NodeID,item.OperationID);if e!=nil||op.State!="confirmed"||op.ResourceID!=item.TaskID||op.FinishedAt==nil{t.Fatalf("stored result %+v %v",op,e)}
		}
	})

	t.Run("application inventory and local catalog resolution",func(t *testing.T){
		raw:=call("GET","/inventory/apps?limit=8","",200)
		if bytes.Contains(raw,[]byte("secret-test-value")){t.Fatal("inventory leaked native environment")}
		var page struct{Data struct{Nodes []appInventoryNode `json:"nodes"`} `json:"data"`}
		if e:=json.Unmarshal(raw,&page);e!=nil||len(page.Data.Nodes)!=2{t.Fatalf("inventory %+v %v",page,e)}
		for _,row:=range page.Data.Nodes{if row.State!="online"||len(row.Apps)!=1||row.Apps[0].ID!=1{t.Fatalf("app inventory %+v",row)}}
		targets:=[]nativeBatchTarget{}
		for _,node:=range []registry.Node{a,b}{
			body,_:=json.Marshal(map[string]any{"appKey":"redis","version":"7.4","name":"redis-test","params":map[string]any{}})
			targets=append(targets,nativeBatchTarget{NodeID:node.ID,Body:body})
		}
		var results struct{Data []batchActionResult}
		body,_:=json.Marshal(nativeBatchRequest{Action:"app.install",Targets:targets,DryRun:true})
		results.Data=nil
		if e:=json.Unmarshal(call("POST","/batch/native",string(body),200),&results);e!=nil||len(results.Data)!=2{t.Fatalf("install preview %+v %v",results,e)}
		for _,row:=range results.Data{if row.State!="ready"||row.OperationID!=""{t.Fatalf("preflight %+v",row)}}
		body,_=json.Marshal(nativeBatchRequest{Action:"app.install",Targets:targets,Confirm:true})
		results.Data=nil
		if e:=json.Unmarshal(call("POST","/batch/native",string(body),200),&results);e!=nil||len(results.Data)!=2{t.Fatalf("install %+v %v",results,e)}
		for _,row:=range results.Data{if row.State!="submitted"||row.TaskID==""{t.Fatalf("install dispatch %+v",row)}}
		for _,node:=range []registry.Node{a,b}{
			payload,_:=json.Marshal(map[string]any{"installId":1,"operate":"sync","expectedName":"stale-name"})
			body,_=json.Marshal(nativeBatchRequest{Action:"app.operate",Targets:[]nativeBatchTarget{{NodeID:node.ID,Body:payload}},Confirm:true})
			results.Data=nil
		if e:=json.Unmarshal(call("POST","/batch/native",string(body),200),&results);e!=nil||len(results.Data)!=1||results.Data[0].Code!="APP_PREFLIGHT_FAILED"||results.Data[0].OperationID!=""{t.Fatalf("stale selection %+v %v",results,e)}
			payload,_=json.Marshal(map[string]any{"installId":1,"operate":"sync","expectedName":node.Name})
			body,_=json.Marshal(nativeBatchRequest{Action:"app.operate",Targets:[]nativeBatchTarget{{NodeID:node.ID,Body:payload}},Confirm:true})
			results.Data=nil
		if e:=json.Unmarshal(call("POST","/batch/native",string(body),200),&results);e!=nil||len(results.Data)!=1||results.Data[0].State!="confirmed"{t.Fatalf("sync %+v %v",results,e)}
		}
	})

	t.Run("batch cancels after a lifecycle generation change", func(t *testing.T) {
		health := &fleet.Health{Protocol: fleet.ProtocolVersion, NodeID: b.ID, Capabilities: []string{"docker"}}
		if err := m.RecordProbe(ctx, b, time.Now().UTC(), "online", health, 1); err != nil {
			t.Fatal(err)
		}
		dbk.block.Store(true)
		body, err := json.Marshal(batchDockerRequest{Action: "stop", Targets: []batchDockerTarget{{NodeID: b.ID, ContainerID: dbk.id}}})
		if err != nil {
			t.Fatal(err)
		}
		requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		request := httptest.NewRequest(http.MethodPost, "https://panel.invalid/fleet/batch/docker/action", bytes.NewReader(body)).WithContext(requestCtx)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			router.ServeHTTP(response, request)
		}()
		select {
		case <-dbk.entered:
		case <-done:
			t.Fatalf("batch returned before dispatch: %s", response.Body.String())
		case <-time.After(3 * time.Second):
			t.Fatal("Agent did not receive batch request")
		}
		for _, enabled := range []bool{false, true} {
			if err := m.SetEnabled(ctx, "admin", b.ID, enabled); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case <-dbk.cancelled:
		case <-time.After(9 * time.Second):
			t.Fatal("Agent did not observe cancellation")
		}
		select {
		case <-done:
		case <-requestCtx.Done():
			t.Fatal("batch result did not return")
		}
		var result struct{ Data []batchActionResult }
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Data) != 1 ||
			result.Data[0].State != "unknown" || result.Data[0].OperationID == "" {
			t.Fatalf("unexpected batch result: %s", response.Body.String())
		}
		operations, err := m.Operations(ctx, b.ID, 10)
		if err != nil || len(operations) == 0 || operations[0].ID != result.Data[0].OperationID || operations[0].State != "unknown" {
			t.Fatalf("cancellation outcome was not persisted: %+v %v", operations, err)
		}
	})
}
