package adminapi

import(
 "io"
 "net/http"
 "os"
 "runtime"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
 "github.com/gin-gonic/gin"
)
func releaseCache()(fleet.ReleaseCache,error){
 key,e:=fleet.ParseUpdatePublicKey(fleet.Env("UPDATE_PUBKEY"))
 return fleet.ReleaseCache{Dir:fleet.Env("RELEASE_DIR"),PublicKey:key},e
}
func(a API)releaseStatus(c *gin.Context){
 cache,e:=releaseCache()
 var rows []fleet.ReleaseManifest
 configured:=e==nil&&cache.Dir!=""
 ready:=false
 if configured{rows,e=cache.List();ready=e==nil}
 if rows==nil{rows=[]fleet.ReleaseManifest{}}
 q,updaterErr:=localUpgradeQueue()
 installed,genState,genVersion:="","",""
 if updaterErr==nil{
  installed,_=q.InstalledVersion()
  genState,genVersion,_=q.UpdaterGenerationState()
 }
 ok(c,gin.H{"installedVersion":installed,"updaterGenerationState":genState,"updaterGenerationVersion":genVersion,"updaterReady":updaterErr==nil,"offline":a.ReleaseOffline,"configured":configured,"cacheReady":ready,"currentVersion":fleet.FleetReleaseVersion,"revision":fleet.ReleaseBuildRevision(),"arch":runtime.GOARCH,"releases":rows})
}
func(a API)onlineReleases(c *gin.Context){
 if a.ReleaseOffline{fail(c,403,"FLEET_RELEASE_OFFLINE");return}
 v,e:=fleet.ListOnlineReleases(c.Request.Context());if e!=nil{fail(c,502,"FLEET_RELEASE_SOURCE_UNAVAILABLE");return};ok(c,v)
}
func(a API)uploadRelease(c *gin.Context){
 cache,e:=releaseCache();if e!=nil||cache.Dir==""{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,fleet.MaxReleaseArchive+fleet.MaxReleaseManifest+(1<<20))
 // Stream multipart in fixed order; never use user-controlled file names
 // as local filesystem paths or load a whole archive in memory.
 reader,e:=c.Request.MultipartReader();if e!=nil{fail(c,400,"FLEET_INVALID_INPUT");return}
 manifest,e:=reader.NextPart();if e!=nil||manifest.FormName()!="manifest"{fail(c,400,"FLEET_RELEASE_MANIFEST_REQUIRED");return}
 raw,e:=io.ReadAll(io.LimitReader(manifest,fleet.MaxReleaseManifest+1))
 if e!=nil||len(raw)>fleet.MaxReleaseManifest{fail(c,400,"FLEET_RELEASE_MANIFEST_INVALID");return}
 if _,e=fleet.VerifyReleaseManifest(raw,cache.PublicKey);e!=nil{fail(c,403,"FLEET_RELEASE_SIGNATURE_INVALID");return}
 manifest.Close()
 archive,e:=reader.NextPart();if e!=nil||archive.FormName()!="archive"{fail(c,400,"FLEET_RELEASE_ARCHIVE_REQUIRED");return}
 m,e:=cache.Import(c.Request.Context(),raw,archive)
 if e!=nil{fail(c,409,"FLEET_RELEASE_IMPORT_FAILED");return}
 ok(c,m)
}
func(a API)downloadRelease(c *gin.Context){
 if a.ReleaseOffline{fail(c,403,"FLEET_RELEASE_OFFLINE");return}
 var req struct{Version string `json:"version"`}
 if !read(c,&req){return}
 if !fleet.ValidReleaseTag(req.Version){fail(c,400,"FLEET_INVALID_INPUT");return}
 cache,e:=releaseCache();if e!=nil||cache.Dir==""{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 m,e:=fleet.DownloadRelease(c.Request.Context(),cache,req.Version);if e!=nil{fail(c,502,"FLEET_RELEASE_DOWNLOAD_OR_VERIFY_FAILED");return};ok(c,m)
}
func(a API)cachedAgentUpgrade(c *gin.Context){
 if fleet.Env("UPDATER_ENABLED")=="true"{fail(c,409,"FLEET_USE_MANAGED_UPDATER");return}
 var req struct{
  Arch string `json:"arch"`
  Targets []string `json:"targets"`
  DryRun bool `json:"dryRun"`
  Confirm bool `json:"confirm"`
 }
 if !read(c,&req){return}
 if (req.Arch!="amd64"&&req.Arch!="arm64")||len(req.Targets)==0||len(req.Targets)>registry.MaxBatchNodes||(!req.DryRun&&!req.Confirm){fail(c,400,"FLEET_INVALID_INPUT");return}
 if !req.DryRun{if !fleetUpgradeMu.TryLock(){fail(c,409,"FLEET_UPGRADE_ALREADY_RUNNING");return};defer fleetUpgradeMu.Unlock()}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 m,artifact,path,e:=cache.StageAgent(c.Request.Context(),c.Param("digest"),req.Arch)
 if e!=nil{fail(c,409,"FLEET_RELEASE_STAGE_FAILED");return};defer os.Remove(path)
 a.runAgentUpgrade(c,req.Targets,req.DryRun,m.Revision,artifact.Signature,path,artifact.SHA256,artifact.Size,artifact.Arch)
}
