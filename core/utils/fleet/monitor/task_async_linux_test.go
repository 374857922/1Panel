//go:build linux

package monitor

import(
 "context"
 "errors"
 "net/http"
 "os"
 "strings"
 "sync/atomic"
 "testing"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/google/uuid"
)

type asyncTestDocker struct{
 entered chan struct{}
 cancelled chan struct{}
 calls atomic.Int32
}
func(d *asyncTestDocker)List(context.Context)([]fleet.ContainerSummary,error){return nil,nil}
func(d *asyncTestDocker)Operate(ctx context.Context,_ fleet.ContainerAction)error{
 d.calls.Add(1)
 close(d.entered)
 <-ctx.Done()
 close(d.cancelled)
 return ctx.Err()
}

// Exercise actual mTLS, the signed lease, background execution, request
// cancellation, duplicate submission and signed denial on an active task.
func TestAsyncDockerTaskLeaseDenialOverMTLS(t *testing.T){
 listener:=renewalTestListener(t);defer listener.Close()
 ep,e:=fleet.ParseAgentEndpoint("https://"+listener.Addr().String());if e!=nil{t.Fatal(e)}
 now:=time.Now().UTC().Truncate(time.Second)
 cp,node:=uuid.NewString(),uuid.NewString()
 ca,e:=fleet.NewCertificateAuthority(cp,now.Add(-48*time.Hour),365*24*time.Hour);if e!=nil{t.Fatal(e)}
 key,csr,e:=fleet.GenerateAgentKeyAndCSR();if e!=nil{t.Fatal(e)}
 leaf,e:=ca.IssueAgentCertificate(csr,cp,node,ep.Address(),now,90*24*time.Hour);if e!=nil{t.Fatal(e)}
 client,keyClient,e:=ca.IssueControlPlaneClientCertificate(cp,node,now,24*time.Hour);if e!=nil{t.Fatal(e)}
 fp,e:=fleet.CertificateFingerprint(leaf);if e!=nil{t.Fatal(e)}
 root,e:=fleet.CertificateFingerprint(ca.CertificatePEM());if e!=nil{t.Fatal(e)}
 p:=fleet.Pairing{ControlPlaneID:cp,NodeID:node,Endpoint:ep.URL(),CA:string(ca.CertificatePEM()),AgentCertificate:string(leaf),CoreCertificate:string(client),CAFingerprint:root}
 base,e:=fleet.PinnedCoreAuthorizer(p);if e!=nil{t.Fatal(e)}
 gate,e:=fleet.NewAuthorizationLeaseGate(p);if e!=nil{t.Fatal(e)}
 cfg,e:=fleet.NewAgentTLSConfig(ca.CertificatePEM(),leaf,key,cp,node,ep,base);if e!=nil{t.Fatal(e)}
 dir:=t.TempDir();if e=os.Chmod(dir,0700);e!=nil{t.Fatal(e)}
 d:=&asyncTestDocker{entered:make(chan struct{}),cancelled:make(chan struct{})}
 journal,e:=fleet.OpenDockerTaskJournal(dir,p,d);if e!=nil{t.Fatal(e)}
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
 defer func(){cancel();_ = journal.Close()}()
 handler:=fleet.WrapAsyncDockerTaskJournal(ctx,p,base,http.NotFoundHandler(),journal,gate)
 srv:=&http.Server{TLSConfig:cfg,Handler:fleet.WrapAuthorizationLeases(p,base,handler,gate),ReadHeaderTimeout:3*time.Second}
 done:=make(chan error,1);go func(){done<-srv.ServeTLS(listener,"","")}()
 defer func(){_ = srv.Close();if e:=<-done;e!=nil&&!errors.Is(e,http.ErrServerClosed){t.Error(e)}}()
 direct,e:=fleet.NewCoreHTTPClient(ca.CertificatePEM(),client,keyClient,cp,node,ep,func(_ context.Context,id,actual string)error{
  if id!=node||actual!=fp{return fleet.ErrPeerDenied};return nil
 });if e!=nil{t.Fatal(e)}
 defer direct.CloseIdleConnections()
 intent:=fleet.DockerTaskIntent{ID:uuid.NewString(),Action:fleet.ContainerAction{ID:strings.Repeat("a",64),Action:"restart"}}
 if _,e=fleet.SubmitDockerTask(ctx,direct,ep,cp,node,intent);e==nil{t.Fatal("task accepted without lease")}
 challenge,e:=fleet.FetchAuthorizationLeaseChallenge(ctx,direct,ep);if e!=nil{t.Fatal(e)}
 grant,e:=ca.IssueAuthorizationLease(cp,node,challenge,client,time.Now());if e!=nil{t.Fatal(e)}
 if e=fleet.SendAuthorizationLease(ctx,direct,ep,grant);e!=nil{t.Fatal(e)}
 request,stop:=context.WithTimeout(ctx,3*time.Second)
 r,e:=fleet.SubmitDockerTask(request,direct,ep,cp,node,intent);stop()
 if e!=nil||r.State!="started"{t.Fatal("asynchronous acceptance failed",r,e)}
 select{case <-d.entered:case <-time.After(3*time.Second):t.Fatal("backend did not start")}
 select{case <-d.cancelled:t.Fatal("HTTP request cancellation stopped accepted work");default:}
 r,e=fleet.SubmitDockerTask(ctx,direct,ep,cp,node,intent);if e!=nil||r.State!="started"||d.calls.Load()!=1{t.Fatal("duplicate execution",r,e)}
 denial,e:=ca.IssueAuthorizationDenial(cp,node,challenge,client,time.Now());if e!=nil{t.Fatal(e)}
 if e=fleet.SendAuthorizationLease(ctx,direct,ep,denial);e!=nil{t.Fatal(e)}
 select{case <-d.cancelled:case <-time.After(8*time.Second):t.Fatal("signed denial did not cancel background operation")}
 if _,e=fleet.QueryDockerTask(ctx,direct,ep,cp,node,intent);e==nil{t.Fatal("denied peer queried receipt")}
 // A subsequent valid authorization can query the outcome but not replay it.
 fresh,e:=ca.IssueAuthorizationLease(cp,node,challenge,client,time.Now());if e!=nil{t.Fatal(e)}
 if e=fleet.SendAuthorizationLease(ctx,direct,ep,fresh);e!=nil{t.Fatal(e)}
 deadline:=time.Now().Add(3*time.Second)
 for time.Now().Before(deadline){
  r,e=fleet.QueryDockerTask(ctx,direct,ep,cp,node,intent)
  if e==nil&&r.State=="unknown"{break}
  time.Sleep(20*time.Millisecond)
 }
 if e!=nil||r.State!="unknown"{t.Fatal("revoked operation outcome was not persisted",r,e)}
 r,e=fleet.SubmitDockerTask(ctx,direct,ep,cp,node,intent)
 if e!=nil||r.State!="unknown"||d.calls.Load()!=1{t.Fatal("unknown operation replayed",r,e)}
}
