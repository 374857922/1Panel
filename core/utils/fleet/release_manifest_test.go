package fleet

import(
 "crypto/ed25519"
 "crypto/rand"
 "encoding/base64"
 "strings"
 "testing"
 "time"
)
func TestReleaseManifest(t *testing.T){
 pub,key,e:=ed25519.GenerateKey(rand.Reader);if e!=nil{t.Fatal(e)}
 rev:=strings.Repeat("a",40);hash:=strings.Repeat("b",64)
 m:=ReleaseManifest{Schema:1,Repository:ReleaseRepository,Version:"v0.1.0-fleet-beta.3",Revision:rev,Channel:"beta",CreatedAt:time.Now(),Archive:"1panel-fleet-linux-all-"+rev+".tar.gz",SHA256:hash,Size:123}
 for _,arch:=range []string{"amd64","arm64"}{
  sig:=ed25519.Sign(key,UpdateManifestForPlatform(rev,hash,"linux",arch))
  m.Agents=append(m.Agents,ReleaseAgentArtifact{Arch:arch,SHA256:hash,Size:42,Signature:base64.StdEncoding.EncodeToString(sig)})
 }
 raw,e:=SignReleaseManifest(m,key);if e!=nil{t.Fatal(e)}
 if got,e:=VerifyReleaseManifest(raw,pub);e!=nil||got.Version!=m.Version{t.Fatal("valid manifest rejected",e)}
 next:=m
 next.Version="v0.1.5-fleet-beta.4"
 next.UpgradeFrom=[]string{ReleaseRollingBridge}
 signed,e:=SignReleaseManifest(next,key);if e!=nil{t.Fatal(e)}
 if got,e:=VerifyReleaseManifest(signed,pub);e!=nil||!got.SameBundle(next)||got.CheckUpgradeFrom(ReleaseRollingBridge)!=nil{t.Fatal("release policy was not authenticated",e)}
 different:=next
 different.UpgradeFrom=[]string{"v0.1.4-fleet"}
 if next.SameBundle(different){t.Fatal("conflicting policies share an install identity")}
 next.UpgradeFrom=[]string{ReleaseBeta4OwnerCompat}
 if _,e=SignReleaseManifest(next,key);e==nil{t.Fatal("pre-bridge signed upgrade policy accepted")}
 other,_,_:=ed25519.GenerateKey(rand.Reader)
 if _,e=VerifyReleaseManifest(raw,other);e==nil{t.Fatal("foreign key accepted")}
 raw[len(raw)/2]^=1
 if _,e=VerifyReleaseManifest(raw,pub);e==nil{t.Fatal("tampered manifest accepted")}
 m.Agents[0].Arch="arm64"
 if _,e=SignReleaseManifest(m,key);e==nil{t.Fatal("wrong architecture accepted")}
 for _,pair:=range [][2]string{{"v0.1.0-fleet-beta.10","v0.1.0-fleet-beta.2"},{"v0.1.0-fleet","v0.1.0-fleet-beta.10"},{"v0.2.0-fleet-dev.1","v0.1.0-fleet"}}{
  if n,e:=CompareReleaseTags(pair[0],pair[1]);e!=nil||n<=0{t.Fatal("version order",pair,n,e)}
 }
 if _,e=CompareReleaseTags("v2.1.0","v0.1.0-fleet");e==nil{t.Fatal("upstream tag accepted")}
}
