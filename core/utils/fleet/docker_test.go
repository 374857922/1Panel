package fleet

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"sync/atomic"
)

func TestDockerTypedEngine(t *testing.T){
	id:=strings.Repeat("a",64)
	var calls atomic.Int32
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		calls.Add(1)
		switch{
		case r.Method=="GET"&&r.URL.RequestURI()=="/containers/json?all=1":
			fmt.Fprintf(w,`[{"Id":%q,"Names":["/demo"],"Image":"busybox","State":"running","Status":"Up","Labels":{"secret":"not returned"}}]`,id)
		case r.Method=="POST"&&r.URL.RequestURI()=="/containers/"+id+"/stop?t=3":w.WriteHeader(204)
		default:t.Errorf("unexpected engine call: %s %s",r.Method,r.URL);w.WriteHeader(400)
		}
	}))
	defer server.Close()
	client:=server.Client()
	base:=client.Transport
	client.Transport=roundTripFunc(func(r *http.Request)(*http.Response,error){
		r2:=r.Clone(r.Context());r2.URL.Scheme="http";r2.URL.Host=strings.TrimPrefix(server.URL,"http://");return base.RoundTrip(r2)
	})
	d:=dockerEngine{client:client}
	items,err:=d.List(context.Background())
	if err!=nil||len(items)!=1||items[0].ID!=id{t.Fatalf("list: %v %v",items,err)}
	if err=d.Operate(context.Background(),ContainerAction{ID:id,Action:"stop"});err!=nil{t.Fatal(err)}
	for _,a:=range []ContainerAction{{ID:id,Action:"remove"},{ID:"../../exec",Action:"start"},{ID:"demo",Action:"restart"}}{
		if err=d.Operate(context.Background(),a);err==nil{t.Fatal("unsafe action accepted")}
	}
	if calls.Load()!=2{t.Fatalf("unexpected calls: %d",calls.Load())}
}
type roundTripFunc func(*http.Request)(*http.Response,error)
func(f roundTripFunc)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}
