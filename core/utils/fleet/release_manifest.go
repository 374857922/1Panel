package fleet

import (
 "bytes"
 "crypto/ed25519"
 "encoding/json"
 "errors"
 "io"
 "regexp"
 "slices"
 "strconv"
 "strings"
 "time"
)

const ReleaseRepository="374857922/1Panel"
const ReleaseManifestName="fleet-release.json"
const MaxReleaseArchive int64=512<<20
const MaxReleaseManifest=64<<10
const releaseDomain="1Panel-Fleet-Release-v1\x00"
var ErrReleaseInvalid=errors.New("invalid or untrusted Fleet release")
var releaseTagPattern=regexp.MustCompile("^v(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})-fleet(?:-(beta|dev)\\.([1-9][0-9]{0,5}))?$")
var revisionPattern=regexp.MustCompile("^[0-9a-f]{40}$")

// FleetReleaseVersion is injected by the release build. Never compare an
// upstream SystemVersion or a Git revision as a Fleet semantic version.
var FleetReleaseVersion=""
func ManagedReleaseOnly()bool{return true}
func ValidReleaseTag(v string)bool{return releaseTagPattern.MatchString(v)}
func ReleaseChannel(v string)string{
 m:=releaseTagPattern.FindStringSubmatch(v)
 if m==nil{return ""}
 if m[4]==""{return "stable"};return m[4]
}
func CompareReleaseTags(a,b string)(int,error){
 parse:=func(s string)([5]int,error){
  var out [5]int
  m:=releaseTagPattern.FindStringSubmatch(s);if m==nil{return out,ErrReleaseInvalid}
  for i:=0;i<3;i++{out[i],_=strconv.Atoi(m[i+1])}
  switch m[4]{case "dev":out[3]=0;case "beta":out[3]=1;default:out[3]=2}
  out[4],_=strconv.Atoi(m[5]);return out,nil
 }
 x,e:=parse(a);if e!=nil{return 0,e};y,e:=parse(b);if e!=nil{return 0,e}
 for i:=range x{if x[i]<y[i]{return -1,nil};if x[i]>y[i]{return 1,nil}}
 return 0,nil
}
type ReleaseAgentArtifact struct{
 Arch string `json:"arch"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
 Signature string `json:"signature"`
}
type ReleaseManifest struct{
 Schema int `json:"schema"`
 Repository string `json:"repository"`
 Version string `json:"version"`
 Revision string `json:"revision"`
 Channel string `json:"channel"`
 CreatedAt time.Time `json:"createdAt"`
 Archive string `json:"archive"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
 Agents []ReleaseAgentArtifact `json:"agents"`
 UpgradeFrom []string `json:"upgradeFrom,omitempty"`
}

// SameBundle compares the installable archive and its signed rollout policy.
// Re-signing identical content may change the publication timestamp.
func (m ReleaseManifest) SameBundle(other ReleaseManifest) bool {
	return m.SHA256 == other.SHA256 && m.Version == other.Version && m.Revision == other.Revision &&
		m.Size == other.Size && slices.Equal(m.UpgradeFrom, other.UpgradeFrom)
}
type signedReleaseManifest struct{
 Payload []byte `json:"payload"`
 Signature []byte `json:"signature"`
}
func decodeReleaseJSON(raw []byte,v any)error{
 d:=json.NewDecoder(bytes.NewReader(raw));d.DisallowUnknownFields()
 if d.Decode(v)!=nil{return ErrReleaseInvalid}
 var extra any;if d.Decode(&extra)!=io.EOF{return ErrReleaseInvalid};return nil
}
func (m ReleaseManifest) validate(pub ed25519.PublicKey)error{
 if m.Schema!=1||m.Repository!=ReleaseRepository||!ValidReleaseTag(m.Version)||m.Channel!=ReleaseChannel(m.Version)||!revisionPattern.MatchString(m.Revision)||m.CreatedAt.IsZero()||m.Archive!="1panel-fleet-linux-all-"+m.Revision+".tar.gz"||!validLeaseHex(m.SHA256)||m.Size<=0||m.Size>MaxReleaseArchive||len(m.Agents)!=2{return ErrReleaseInvalid}
 if !m.allowsSignedSources(){return ErrReleaseInvalid}
 seen:=map[string]bool{}
 for _,a:=range m.Agents{
  if seen[a.Arch]||!validLeaseHex(a.SHA256)||a.Size<=0||a.Size>MaxAgentUpdateSize||!VerifyUpdateSignatureForPlatform(pub,m.Revision,a.SHA256,a.Signature,"linux",a.Arch){return ErrReleaseInvalid}
  seen[a.Arch]=true
 }
 if !seen["amd64"]||!seen["arm64"]{return ErrReleaseInvalid};return nil
}
func SignReleaseManifest(m ReleaseManifest,key ed25519.PrivateKey)([]byte,error){
 if len(key)!=ed25519.PrivateKeySize{return nil,ErrReleaseInvalid}
 if e:=m.validate(key.Public().(ed25519.PublicKey));e!=nil{return nil,e}
 b,e:=json.Marshal(m);if e!=nil{return nil,e}
 return json.Marshal(signedReleaseManifest{Payload:b,Signature:ed25519.Sign(key,append([]byte(releaseDomain),b...))})
}
func VerifyReleaseManifest(raw []byte,pub ed25519.PublicKey)(ReleaseManifest,error){
 var m ReleaseManifest
 var signed signedReleaseManifest
 if len(raw)==0||len(raw)>MaxReleaseManifest||len(pub)!=ed25519.PublicKeySize||decodeReleaseJSON(raw,&signed)!=nil||len(signed.Signature)!=ed25519.SignatureSize||!ed25519.Verify(pub,append([]byte(releaseDomain),signed.Payload...),signed.Signature){return m,ErrReleaseInvalid}
 if decodeReleaseJSON(signed.Payload,&m)!=nil||m.validate(pub)!=nil{return ReleaseManifest{},ErrReleaseInvalid}
 return m,nil
}
func (m ReleaseManifest) Agent(arch string)(ReleaseAgentArtifact,error){
 for _,a:=range m.Agents{if a.Arch==arch{return a,nil}}
 return ReleaseAgentArtifact{},ErrReleaseInvalid
}
func ReleaseBuildRevision()string{return strings.TrimSpace(buildRevision())}
