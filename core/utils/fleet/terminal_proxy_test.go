package fleet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNativeTerminalBoundary(t *testing.T){
	now:=time.Now()
	r:=httptest.NewRequest(http.MethodGet,"/api/v2/hosts/terminal/local",nil)
	r.Host="panel.example"
	r.Header.Set("Upgrade","websocket")
	r.Header.Set("Connection","Upgrade")
	r.Header.Set("Origin","https://panel.example")
	r.Header.Set(terminalUserHeader,"admin")
	r.Header.Set(terminalSessionHeader,strings.Repeat("a",64))
	r.Header.Set(terminalLeaseHeader,strconv.FormatInt(now.Add(90*time.Second).UnixMilli(),10))
	if !TerminalRequestAllowed(r)||!terminalOriginAllowed(r)||!validTerminalIdentity(r.Header,now){t.Fatal("valid terminal rejected")}
	r.Header.Set("Origin","https://other.example")
	if terminalOriginAllowed(r){t.Fatal("cross origin accepted")}
	r.Header.Del("Origin")
	if terminalOriginAllowed(r){t.Fatal("missing origin accepted")}
	r.Header.Set(terminalLeaseHeader,strconv.FormatInt(now.Add(-time.Second).UnixMilli(),10))
	if validTerminalIdentity(r.Header,now){t.Fatal("expired lease accepted")}
	r.Header.Set(terminalLeaseHeader,strconv.FormatInt(now.Add(time.Hour).UnixMilli(),10))
	if validTerminalIdentity(r.Header,now){t.Fatal("overlong lease accepted")}
	for _,p:=range []string{"/api/v2/hosts/terminal/ssh","/api/v2/internal/terminal/capabilities","/api/v2/hosts/terminal/local/","/api/v2/containers/list"}{
		req:=httptest.NewRequest(http.MethodGet,p,nil)
		if TerminalRoute(req.Method,req.URL){t.Fatalf("unexpected route %s",p)}
	}
}
type terminalTestTransport func(*http.Request)(*http.Response,error)
func(f terminalTestTransport)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}
func TestNativeTerminalLeaseCapability(t *testing.T){
	for _,tc:=range []struct{body string;want bool}{
		{`{"code":200,"data":{"apiKeyLeaseVersion":1}}`,true},
		{`{"code":200,"data":{}}`,false},
		{`{"code":500,"data":{"apiKeyLeaseVersion":1}}`,false},
		{"invalid",false},
	}{
		client:=&http.Client{Transport:terminalTestTransport(func(r *http.Request)(*http.Response,error){
			if r.URL.String()!="http://unix/api/v2/internal/terminal/capabilities"||r.Method!=http.MethodGet{t.Fatal("wrong capability route")}
			w:=httptest.NewRecorder();w.WriteString(tc.body);return w.Result(),nil
		})}
		if got:=supportsNativeTerminalLease(context.Background(),client);got!=tc.want{t.Fatalf("capability %q got %v",tc.body,got)}
	}
}
