//go:build linux

package fleet

import(
 "context"
 "bytes"
 "testing"
 "github.com/google/uuid"
)
func TestMaintenancePendingSurvivesRestart(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 if _,e:=cache.Import(context.Background(),raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 q:=UpgradeQueue{Dir:releaseTestDirectory(t),Cache:cache,WorkDir:releaseTestDirectory(t),InitialVersion:ReleaseBeta2}
 if active,e:=q.MaintenancePending();active||e!=nil{t.Fatal(active,e)}
 j,e:=q.Enqueue(context.Background(),UpgradeJobRequest{ID:uuid.NewString(),Digest:m.SHA256,Confirm:true});if e!=nil{t.Fatal(e)}
 q=UpgradeQueue{Dir:q.Dir,Cache:cache}
 if active,e:=q.MaintenancePending();!active||e!=nil{t.Fatal(active,e)}
 j.State="unknown"
 if e=replaceFleetJSON(q.Dir,j.ID+".json",j);e!=nil{t.Fatal(e)}
 if active,e:=q.MaintenancePending();!active||e!=nil{t.Fatal("unknown reopened lane",active,e)}
 j.State="rolled_back"
 if e=replaceFleetJSON(q.Dir,j.ID+".json",j);e!=nil{t.Fatal(e)}
 if active,e:=q.MaintenancePending();active||e!=nil{t.Fatal("terminal did not reopen",active,e)}
}
