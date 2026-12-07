//go:build linux

package fleet

import(
 "bytes"
 "context"
 "strings"
 "testing"
 "github.com/google/uuid"
)

func TestUpgradeQueueDurableAdmission(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 ctx:=context.Background()
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 q:=UpgradeQueue{Dir:releaseTestDirectory(t),Cache:cache,WorkDir:releaseTestDirectory(t),InitialVersion:ReleaseBeta2}
 req:=UpgradeJobRequest{ID:uuid.NewString(),Digest:m.SHA256,Confirm:true}
 j,e:=q.Enqueue(ctx,req);if e!=nil||j.State!="queued"{t.Fatal("queue",e)}
 if prior,e:=q.Enqueue(ctx,req);e!=nil||prior!=j{t.Fatal("idempotency",e)}
 bad:=req;bad.Digest=strings.Repeat("c",64)
 if _,e=q.Enqueue(ctx,bad);e==nil{t.Fatal("changed UUID payload accepted")}
 next:=req;next.ID=uuid.NewString()
 if _,e=q.Enqueue(ctx,next);e==nil{t.Fatal("overlapping maintenance")}
 j.State="unknown"
 if e=replaceFleetJSON(q.Dir,j.ID+".json",j);e!=nil{t.Fatal(e)}
 if _,e=q.Enqueue(ctx,next);e==nil{t.Fatal("unknown maintenance bypassed")}
 j.State="rolled_back"
 if e=replaceFleetJSON(q.Dir,j.ID+".json",j);e!=nil{t.Fatal(e)}
 if _,e=q.Enqueue(ctx,next);e!=nil{t.Fatal("terminal state did not release lane",e)}
}

func TestUpgradeAdmissionFencesSelfUpdateReceipt(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 ctx:=context.Background()
 if _,e:=cache.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 q:=UpgradeQueue{Dir:releaseTestDirectory(t),Cache:cache,WorkDir:releaseTestDirectory(t),InitialVersion:ReleaseBeta2}
 receipt:=map[string]any{"id":uuid.NewString(),"previous":ReleaseBeta2,"target":ReleaseBeta3,"digest":m.SHA256,"state":"applying","old":map[string]any{},"new":map[string]string{}}
 if e:=writeFleetJSON(q.WorkDir,"updater-self-update.json",receipt);e!=nil{t.Fatal(e)}
 req:=UpgradeJobRequest{ID:uuid.NewString(),Digest:m.SHA256,Confirm:true}
 if _,e:=q.Enqueue(ctx,req);e==nil{t.Fatal("interrupted generation admitted job")}
 receipt["state"]="confirmed"
 if e:=replaceFleetJSON(q.WorkDir,"updater-self-update.json",receipt);e!=nil{t.Fatal(e)}
 if state,v,e:=q.UpdaterGenerationState();e!=nil||state!="confirmed"||v!=ReleaseBeta3{t.Fatal(state,v,e)}
 if _,e:=q.Enqueue(ctx,req);e!=nil{t.Fatal(e)}
}
