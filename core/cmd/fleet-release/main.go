package main

import(
 "context"
 "crypto/ed25519"
 "crypto/sha256"
 "crypto/x509"
 "encoding/base64"
 "encoding/hex"
 "encoding/pem"
 "flag"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
)
func run()error{
 version:=flag.String("version","","Fleet tag")
 revision:=flag.String("revision","","full build revision")
 archive:=flag.String("archive","","verified universal archive")
 keyPath:=flag.String("key","","protected PKCS8 Ed25519 PEM signing key")
 output:=flag.String("out","","new signed manifest output path")
 upgradeFrom:=flag.String("upgrade-from","","comma-separated reviewed predecessor Fleet tags for rolling upgrades")
 flag.Parse()
 if !fleet.ValidReleaseTag(*version)||*output==""{return fleet.ErrReleaseInvalid}
 if n,_:=fleet.CompareReleaseTags(*version,fleet.ReleaseRollingBridge);n>0&&*upgradeFrom==""{return fmt.Errorf("reviewed rollout predecessor tags are required after %s (-upgrade-from)",fleet.ReleaseRollingBridge)}
 st,e:=os.Lstat(*keyPath);if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>16384{return fleet.ErrReleaseInvalid}
 raw,e:=os.ReadFile(*keyPath);if e!=nil{return e}
 block,rest:=pem.Decode(raw);if block==nil||len(rest)!=0||block.Type!="PRIVATE KEY"{return fleet.ErrReleaseInvalid}
 anyKey,e:=x509.ParsePKCS8PrivateKey(block.Bytes);if e!=nil{return e}
 key,ok:=anyKey.(ed25519.PrivateKey);if !ok{return fleet.ErrReleaseInvalid}
 f,e:=os.Open(*archive);if e!=nil{return e};defer f.Close()
 hash:=sha256.New()
 n,e:=io.Copy(hash,io.LimitReader(f,fleet.MaxReleaseArchive+1));if e!=nil||n>fleet.MaxReleaseArchive{return fleet.ErrReleaseInvalid}
 if _,e=f.Seek(0,io.SeekStart);e!=nil{return e}
 items,e:=fleet.ScanReleaseArchive(context.Background(),f,"",nil);if e!=nil{return e}
 m:=fleet.ReleaseManifest{Schema:1,Repository:fleet.ReleaseRepository,Version:*version,Revision:*revision,Channel:fleet.ReleaseChannel(*version),CreatedAt:time.Now().UTC(),Archive:filepath.Base(*archive),Size:n,SHA256:hex.EncodeToString(hash.Sum(nil))}
 if *upgradeFrom!=""{m.UpgradeFrom=strings.Split(*upgradeFrom,",")}
 for _,b:=range items{
  if b.Name!="fleet-agent-linux-"+b.Arch{continue}
  sig:=ed25519.Sign(key,fleet.UpdateManifestForPlatform(*revision,b.SHA256,"linux",b.Arch))
  m.Agents=append(m.Agents,fleet.ReleaseAgentArtifact{Arch:b.Arch,SHA256:b.SHA256,Size:b.Size,Signature:base64.StdEncoding.EncodeToString(sig)})
 }
 signed,e:=fleet.SignReleaseManifest(m,key);if e!=nil{return e}
 out,e:=os.OpenFile(*output,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0644);if e!=nil{return e}
 _,e=out.Write(signed);if e==nil{e=out.Sync()};ce:=out.Close();if e!=nil{return e};return ce
}
func main(){if e:=run();e!=nil{fmt.Fprintln(os.Stderr,"release signing failed:",e);os.Exit(1)}}
