//go:build linux

package fleet

import (
 "context"
 "errors"
 "os"
 "strings"
 "sync/atomic"
 "testing"
 "time"

 "github.com/google/uuid"
)

type journalTestDocker struct{calls atomic.Int32; fail bool}
func(d *journalTestDocker)List(context.Context)([]ContainerSummary,error){return nil,nil}
func(d *journalTestDocker)Operate(context.Context,ContainerAction)error{d.calls.Add(1);if d.fail{return errors.New("test lost response")};return nil}

func TestDockerTaskJournalRestart(t *testing.T){
 dir:=t.TempDir()
 if e:=os.Chmod(dir,0700);e!=nil{t.Fatal(e)}
 p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID}
 d:=&journalTestDocker{}
 j,e:=OpenDockerTaskJournal(dir,p,d);if e!=nil{t.Fatal(e)}
 if other,e:=OpenDockerTaskJournal(dir,p,d);e==nil{other.Close();t.Fatal("second journal acquired lock")}
 ctx:=context.Background()
 intent:=DockerTaskIntent{ID:uuid.NewString(),Action:ContainerAction{ID:strings.Repeat("a",64),Action:"restart"}}
 r,e:=j.Execute(ctx,intent);if e!=nil||r.State!="confirmed"{t.Fatal("execute",e)}
 r,e=j.Execute(ctx,intent);if e!=nil||r.State!="confirmed"||d.calls.Load()!=1{t.Fatal("duplicate execution",e)}
 bad:=intent;bad.Action.Action="stop"
 if _,e=j.Execute(ctx,bad);!errors.Is(e,errTaskConflict){t.Fatal("mismatched replay accepted",e)}
 interrupted:=DockerTaskIntent{ID:uuid.NewString(),Action:intent.Action}
 if e=writeFleetJSON(dir,interrupted.ID+".json",DockerTaskReceipt{Intent:interrupted,ControlPlaneID:p.ControlPlaneID,NodeID:p.NodeID,State:"started",StartedAt:time.Now().UTC()});e!=nil{t.Fatal(e)}
 if e=j.Close();e!=nil{t.Fatal(e)}
 j,e=OpenDockerTaskJournal(dir,p,d);if e!=nil{t.Fatal(e)}
 defer j.Close()
 r,e=j.Execute(ctx,intent);if e!=nil||r.State!="confirmed"||d.calls.Load()!=1{t.Fatal("restart lost proof",e)}
 r,e=j.Execute(ctx,interrupted);if e!=nil||r.State!="unknown"||d.calls.Load()!=1{t.Fatal("interrupted mutation replayed",e)}
 d.fail=true
 failure:=DockerTaskIntent{ID:uuid.NewString(),Action:intent.Action}
 r,e=j.Execute(ctx,failure);if e!=nil||r.State!="unknown"{t.Fatal("failed mutation not quarantined",e)}
 r,e=j.Execute(ctx,failure);if e!=nil||r.State!="unknown"||d.calls.Load()!=2{t.Fatal("failed mutation replayed",e)}
}


type blockingJournalDocker struct{entered,release chan struct{};calls atomic.Int32}
func(d *blockingJournalDocker)List(context.Context)([]ContainerSummary,error){return nil,nil}
func(d *blockingJournalDocker)Operate(ctx context.Context,a ContainerAction)error{
 d.calls.Add(1);close(d.entered)
 select{case <-d.release:return nil;case <-ctx.Done():return ctx.Err()}
}
func TestAsyncDockerTaskDisconnect(t *testing.T){
 dir:=t.TempDir();if e:=os.Chmod(dir,0700);e!=nil{t.Fatal(e)}
 p:=Pairing{ControlPlaneID:testControlPlaneID,NodeID:testNodeID}
 d:=&blockingJournalDocker{entered:make(chan struct{}),release:make(chan struct{})}
 j,e:=OpenDockerTaskJournal(dir,p,d);if e!=nil{t.Fatal(e)}
 parent,stop:=context.WithCancel(context.Background());defer func(){stop();j.Close()}()
 request,cancel:=context.WithCancel(parent);defer cancel()
 t1:=DockerTaskIntent{ID:uuid.NewString(),Action:ContainerAction{ID:strings.Repeat("a",64),Action:"restart"}}
 allow:=func(ctx context.Context)error{return ctx.Err()}
 r,e:=j.ExecuteAsync(parent,request,t1,allow);if e!=nil||r.State!="started"{t.Fatal("accept",e)}
 cancel()
 select{case <-d.entered:case <-time.After(3*time.Second):t.Fatal("request cancellation prevented background execution")}
 r,e=j.ExecuteAsync(parent,parent,t1,allow);if e!=nil||r.State!="started"{t.Fatal("duplicate receipt",e)}
 t2:=t1;t2.ID=uuid.NewString()
 if _,e=j.ExecuteAsync(parent,parent,t2,allow);!errors.Is(e,errTaskConflict){t.Fatal("parallel mutation allowed",e)}
 close(d.release)
 deadline:=time.Now().Add(3*time.Second)
 for time.Now().Before(deadline){
  r,e=j.Query(t1.ID);if e==nil&&r.State=="confirmed"{break};time.Sleep(10*time.Millisecond)
 }
 if r.State!="confirmed"||d.calls.Load()!=1{t.Fatal("background result not persisted",r,e)}
}
