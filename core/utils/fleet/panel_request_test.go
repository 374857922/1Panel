package fleet

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type panelRequestRoundTripper func(*http.Request)(*http.Response,error)
func(f panelRequestRoundTripper)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}

func TestRemotePanelRequestUsesFixedAllowlistAndActor(t *testing.T){
	endpoint,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	calls:=0
	client:=&http.Client{Transport:panelRequestRoundTripper(func(r *http.Request)(*http.Response,error){
		calls++
		if r.Method!=http.MethodPost||r.URL.Path!="/api/v2/apps/install"||r.Header.Get("X-Panel-User")!="admin"||r.Header.Get("Content-Type")!="application/json"{t.Fatalf("unexpected request: %+v",r)}
		b,_:=io.ReadAll(r.Body);if string(b)!=`{"key":"demo"}`{t.Fatalf("body=%s",b)}
		return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(`{"code":200}`))},nil
	})}
	status,body,err:=RemotePanelRequest(context.Background(),client,endpoint,"admin",http.MethodPost,"/api/v2/apps/install",[]byte(`{"key":"demo"}`))
	if err!=nil||status!=200||string(body)!=`{"code":200}`||calls!=1{t.Fatalf("result %d %s %v calls=%d",status,body,err,calls)}
	if _,_,err=RemotePanelRequest(context.Background(),client,endpoint,"admin",http.MethodPost,"/api/v2/auth/login",[]byte(`{}`));err==nil||calls!=1{t.Fatal("unapproved native route reached transport")}
}
