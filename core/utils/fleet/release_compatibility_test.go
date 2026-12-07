package fleet
import "testing"
func TestReviewedReleaseCompatibility(t *testing.T){
 for _,pair:=range [][2]string{{ReleaseBeta2,ReleaseBeta3},{ReleaseBeta3,ReleaseBeta4},{ReleaseBeta4,ReleaseBeta4Fix},{ReleaseBeta4Fix,ReleaseBeta4Migration}}{
  if e:=CheckReleaseUpgrade(pair[0],pair[1]);e!=nil{t.Fatal(pair,e)}
 }
 for _,pair:=range [][2]string{{ReleaseBeta2,ReleaseBeta4},{ReleaseBeta4,ReleaseBeta3},{ReleaseBeta4Fix,ReleaseBeta4},{ReleaseBeta4Fix,ReleaseBeta4Fix},{ReleaseBeta4,ReleaseBeta4Migration},{ReleaseBeta4Migration,ReleaseBeta4Fix},{ReleaseBeta3,ReleaseBeta4Fix},{ReleaseBeta4,ReleaseBeta4},{ReleaseBeta4,"v0.1.0-fleet-beta.5"},{"",ReleaseBeta4}}{
  if e:=CheckReleaseUpgrade(pair[0],pair[1]);e==nil{t.Fatal("unreviewed edge",pair)}
 }
 if CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta3,ReleaseBeta4)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta3)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta2)==nil{t.Fatal("peer policy")}
 if CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4Migration)!=nil||CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4Migration)!=nil||CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4)==nil{t.Fatal("migration peer policy")}
 if HealthReleaseVersion(Health{BuildRevision:legacyBeta3Revision})!=ReleaseBeta3||HealthReleaseVersion(Health{BuildRevision:"unknown"})!=""{t.Fatal("legacy inference")}
}
