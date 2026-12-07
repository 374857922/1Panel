package adminapi

import(
 "net/http"
 "strconv"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/gin-gonic/gin"
)
func(a API)beginReleaseUpload(c *gin.Context){
 var req struct{Manifest string `json:"manifest"`;Size int64 `json:"size"`}
 if !read(c,&req){return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 raw:=[]byte(req.Manifest)
 m,e:=fleet.VerifyReleaseManifest(raw,cache.PublicKey)
 if e!=nil||m.Size!=req.Size{fail(c,400,"FLEET_RELEASE_MANIFEST_INVALID");return}
 s,e:=cache.BeginResume(c.Request.Context(),raw)
 if e!=nil{fail(c,409,"FLEET_RELEASE_RESUME_REFUSED");return};ok(c,s)
}
func(a API)releaseUploadChunk(c *gin.Context){
 offset,e:=strconv.ParseInt(c.Param("offset"),10,64)
 if e!=nil||strconv.FormatInt(offset,10)!=c.Param("offset"){fail(c,400,"FLEET_INVALID_INPUT");return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 s,e:=cache.PutResumeChunk(c.Request.Context(),c.Param("digest"),offset,c.GetHeader("X-Fleet-Chunk-SHA256"),http.MaxBytesReader(c.Writer,c.Request.Body,fleet.ReleaseChunkSize))
 if e!=nil{fail(c,409,"FLEET_RELEASE_CHUNK_REFUSED");return};ok(c,s)
}
func(a API)finishReleaseUpload(c *gin.Context){
 var req struct{Confirm bool `json:"confirm"`}
 if !read(c,&req){return};if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 s,e:=cache.FinishResume(c.Request.Context(),c.Param("digest"))
 if e!=nil{fail(c,409,"FLEET_RELEASE_VERIFY_FAILED");return};ok(c,s)
}
func(a API)discardReleaseUpload(c *gin.Context){
 var req struct{Confirm bool `json:"confirm"`}
 if !read(c,&req){return};if !req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 if e=cache.DiscardResume(c.Param("digest"));e!=nil{fail(c,409,"FLEET_RELEASE_DISCARD_REFUSED");return};ok(c,nil)
}

func(a API)releasePartials(c *gin.Context){
 cache,e:=releaseCache();if e!=nil{fail(c,503,"FLEET_RELEASE_KEY_OR_CACHE_UNAVAILABLE");return}
 rows,e:=cache.ListResume();if e!=nil{fail(c,409,"FLEET_RELEASE_PARTIAL_STATE_INVALID");return};ok(c,rows)
}
