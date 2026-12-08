package fleet
import "testing"
func TestReviewedReleaseCompatibility(t *testing.T){
 for _,pair:=range [][2]string{{ReleaseBeta2,ReleaseBeta3},{ReleaseBeta3,ReleaseBeta4},{ReleaseBeta4,ReleaseBeta4Fix},{ReleaseBeta4Fix,ReleaseBeta4Migration},{ReleaseBeta4Migration,ReleaseBeta4OwnerCompat}}{
  if e:=CheckReleaseUpgrade(pair[0],pair[1]);e!=nil{t.Fatal(pair,e)}
 }
 if e:=CheckReleaseUpgrade(ReleaseBeta4OwnerCompat,ReleaseRollingBridge);e!=nil{t.Fatal("missing local bridge",e)}
 for _,pair:=range [][2]string{{ReleaseBeta2,ReleaseBeta4},{ReleaseBeta4,ReleaseBeta3},{ReleaseBeta4Fix,ReleaseBeta4},{ReleaseBeta4Fix,ReleaseBeta4Fix},{ReleaseBeta4,ReleaseBeta4Migration},{ReleaseBeta4Migration,ReleaseBeta4Fix},{ReleaseBeta3,ReleaseBeta4Fix},{ReleaseBeta4,ReleaseBeta4},{ReleaseBeta4,"v0.1.0-fleet-beta.5"},{"",ReleaseBeta4}}{
  if e:=CheckReleaseUpgrade(pair[0],pair[1]);e==nil{t.Fatal("unreviewed edge",pair)}
 }
 if CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta3,ReleaseBeta4)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta3)!=nil||CheckReleasePeer(ReleaseBeta4,ReleaseBeta2)==nil{t.Fatal("peer policy")}
 if CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4Fix)!=nil||CheckReleasePeer(ReleaseBeta4Fix,ReleaseBeta4Migration)!=nil||CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4Migration)!=nil||CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4)==nil{t.Fatal("migration peer policy")}
 if CheckReleasePeer(ReleaseBeta4OwnerCompat,ReleaseBeta4Migration)!=nil||CheckReleasePeer(ReleaseBeta4Migration,ReleaseBeta4OwnerCompat)!=nil||CheckReleasePeer(ReleaseBeta4OwnerCompat,ReleaseBeta4OwnerCompat)!=nil||CheckReleasePeer(ReleaseBeta4OwnerCompat,ReleaseBeta4Fix)==nil{t.Fatal("owner compatibility peer policy")}
 if CheckReleaseUpgrade(ReleaseBeta4Fix,ReleaseBeta4OwnerCompat)==nil{t.Fatal("unexpected skip edge")}
 if HealthReleaseVersion(Health{BuildRevision:legacyBeta3Revision})!=ReleaseBeta3||HealthReleaseVersion(Health{BuildRevision:"unknown"})!=""{t.Fatal("legacy inference")}
}

func TestSignedRolloutCompatibility(t *testing.T) {
	const target = "v0.1.5-fleet-beta.4"
	bridge := ReleaseManifest{Version: ReleaseRollingBridge}
	if bridge.CheckUpgradeFrom(ReleaseBeta4OwnerCompat) != nil || bridge.CheckRollout(ReleaseRollingBridge, ReleaseBeta4OwnerCompat) == nil {
		t.Fatal("initial bridge must be admitted only by local maintenance")
	}
	declared := ReleaseManifest{Version: target, UpgradeFrom: []string{ReleaseRollingBridge}}
	if declared.CheckRollout(ReleaseRollingBridge, ReleaseRollingBridge) != nil || declared.CheckRollout(target, ReleaseRollingBridge) != nil {
		t.Fatal("signed transition failed from either supported coordinator version")
	}
	if declared.CheckRollout(ReleaseRollingBridge, ReleaseBeta4OwnerCompat) == nil || declared.CheckRollout("v0.1.6-fleet-beta.4", ReleaseRollingBridge) == nil || declared.CheckUpgradeFrom(target) == nil {
		t.Fatal("unreviewed source, coordinator, or repetition was admitted")
	}
	for _, sources := range [][]string{nil, {ReleaseBeta4OwnerCompat}, {ReleaseRollingBridge, ReleaseRollingBridge}, {target}} {
		m := ReleaseManifest{Version: target, UpgradeFrom: sources}
		if m.CheckUpgradeFrom(ReleaseRollingBridge) == nil {
			t.Fatalf("invalid policy %q admitted", sources)
		}
	}
}
