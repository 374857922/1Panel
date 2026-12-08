//go:build linux

package main

import(
 "context"
 "encoding/json"
 "errors"
 "flag"
 "fmt"
 "io"
 "os"
 "os/signal"
 "runtime"
 "syscall"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
)

// An independent local tool. It runs while Core/Agent are stopped and
// validates the same release key again. No shell, network or remote commands.
func run()error{
 cacheDir:=flag.String("cache","","existing protected release cache")
 keyPath:=flag.String("pubkey-file","","independently provisioned release public key")
 digest:=flag.String("digest","","cached archive SHA256")
 dest:=flag.String("stage","","new native stage under an existing 0700 parent")
 manifest:=flag.String("manifest","","signed fleet-release.json for import")
 archive:=flag.String("archive","","universal archive for import")
 flag.Parse()
 if flag.NArg()!=1{return errors.New("usage: fleet-updater [flags] verify-manifest|import|list|stage|stage-updater|version")}
 if flag.Arg(0)=="version"{return json.NewEncoder(os.Stdout).Encode(map[string]string{"version":fleet.FleetReleaseVersion,"revision":fleet.ReleaseBuildRevision(),"arch":runtime.GOARCH})}
 pub,e:=fleet.LoadUpdatePublicKey(*keyPath);if e!=nil{return e}
 cache:=fleet.ReleaseCache{Dir:*cacheDir,PublicKey:pub}
 ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM);defer cancel()
 switch flag.Arg(0){
 case "list":
  rows,e:=cache.List();if e!=nil{return e};return json.NewEncoder(os.Stdout).Encode(rows)
 case "verify-manifest", "import":
  mf,e:=os.Open(*manifest);if e!=nil{return e};defer mf.Close()
  raw,e:=io.ReadAll(io.LimitReader(mf,fleet.MaxReleaseManifest+1));mf.Close();if e!=nil{return e}
  if flag.Arg(0)=="verify-manifest"{
   m,e:=fleet.VerifyReleaseManifest(raw,pub);if e!=nil{return e};return json.NewEncoder(os.Stdout).Encode(m)
  }
  f,e:=os.Open(*archive);if e!=nil{return e};defer f.Close()
  m,e:=cache.Import(ctx,raw,f);if e!=nil{return e};return json.NewEncoder(os.Stdout).Encode(m)
 case "stage-updater":
  m,e:=cache.StageUpdaterRelease(ctx,*digest,runtime.GOARCH,*dest);if e!=nil{return e}
  return json.NewEncoder(os.Stdout).Encode(map[string]any{"state":"verified_updater_staged","version":m.Version,"revision":m.Revision,"arch":runtime.GOARCH,"installed":false})
 case "stage":
  m,e:=cache.StageNativeRelease(ctx,*digest,runtime.GOARCH,*dest);if e!=nil{return e}
  return json.NewEncoder(os.Stdout).Encode(map[string]any{"state":"verified_staged","version":m.Version,"revision":m.Revision,"arch":runtime.GOARCH,"installed":false,"upgradeFrom":m.UpgradeFrom})
 default:return errors.New("unknown updater operation")
 }
}
func main(){if e:=run();e!=nil{fmt.Fprintln(os.Stderr,"Fleet updater:",e);os.Exit(1)}}
