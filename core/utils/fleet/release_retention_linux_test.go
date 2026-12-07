//go:build linux
package fleet
import(
 "bytes"
 "context"
 "testing"
)
func TestReleaseRetentionProtectsReferences(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 ctx:=context.Background()
 c:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 if _,e:=c.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 rows,e:=c.RetentionPlan(ReleaseBeta4,map[string]bool{m.SHA256:true});if e!=nil||len(rows)!=1||rows[0].Reason!="task_reference"{t.Fatal(rows,e)}
 if e=c.Retire(ctx,m.SHA256,ReleaseBeta4,nil);e==nil{t.Fatal("last retained release deleted")}
 if e=writeFleetJSON(c.Dir,".retired-"+m.SHA256,retiredRelease{raw});e!=nil{t.Fatal(e)}
 if e=c.checkRetiredRelease(m);e!=nil{t.Fatal(e)}
 changed:=m;changed.SHA256="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
 if e=c.checkRetiredRelease(changed);e==nil{t.Fatal("version rebinding allowed")}
}
