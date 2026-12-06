package fleet

import(
 "context"
 "encoding/json"
 "io"
 "net/http"
 "net/url"
 "sort"
 "strings"
 "time"
)
type OnlineRelease struct{
 Version string `json:"version"`
 Channel string `json:"channel"`
 PublishedAt time.Time `json:"publishedAt"`
 Notes string `json:"notes"`
 SignedManifestAvailable bool `json:"signedManifestAvailable"`
 Newer *bool `json:"newer,omitempty"`
}
func releaseHTTPClient()*http.Client{
 return &http.Client{Timeout:15*time.Minute,CheckRedirect:func(req *http.Request,via []*http.Request)error{
  if len(via)>=5||req.URL.Scheme!="https"||req.URL.User!=nil||req.URL.Port()!=""{return ErrReleaseInvalid}
  switch req.URL.Hostname(){case "github.com","api.github.com","release-assets.githubusercontent.com","objects.githubusercontent.com":return nil}
  return ErrReleaseInvalid
 }}
}
func releaseGET(ctx context.Context,client *http.Client,uri string)(*http.Response,error){
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,uri,nil);if e!=nil{return nil,e}
 req.Header.Set("User-Agent","1Panel-Fleet-Release/1")
 req.Header.Set("Accept","application/octet-stream")
 if req.URL.Hostname()=="api.github.com"{req.Header.Set("Accept","application/vnd.github+json")}
 resp,e:=client.Do(req);if e!=nil{return nil,e}
 if resp.StatusCode!=200{resp.Body.Close();return nil,ErrReleaseInvalid}
 return resp,nil
}
func ListOnlineReleases(ctx context.Context)([]OnlineRelease,error){
 client:=releaseHTTPClient();defer client.CloseIdleConnections()
 resp,e:=releaseGET(ctx,client,"https://api.github.com/repos/"+ReleaseRepository+"/releases?per_page=50");if e!=nil{return nil,e};defer resp.Body.Close()
 raw,e:=io.ReadAll(io.LimitReader(resp.Body,(4<<20)+1));if e!=nil||len(raw)>4<<20{return nil,ErrReleaseInvalid}
 var entries []struct{
  Tag string `json:"tag_name"`
  Draft bool
  PublishedAt time.Time `json:"published_at"`
  Body string
  Assets []struct{Name string}
 }
 if json.Unmarshal(raw,&entries)!=nil{return nil,ErrReleaseInvalid}
 out:=make([]OnlineRelease,0)
 for _,entry:=range entries{
  if entry.Draft||!ValidReleaseTag(entry.Tag){continue}
  item:=OnlineRelease{Version:entry.Tag,Channel:ReleaseChannel(entry.Tag),PublishedAt:entry.PublishedAt,Notes:entry.Body}
  if len(item.Notes)>16000{item.Notes=item.Notes[:16000]}
  for _,a:=range entry.Assets{if a.Name==ReleaseManifestName{item.SignedManifestAvailable=true}}
  if n,e:=CompareReleaseTags(item.Version,FleetReleaseVersion);e==nil{newer:=n>0;item.Newer=&newer}
  out=append(out,item)
 }
 sort.Slice(out,func(i,j int)bool{n,_:=CompareReleaseTags(out[i].Version,out[j].Version);return n>0})
 return out,nil
}
func releaseAssetURL(version,name string)string{
 return "https://github.com/"+ReleaseRepository+"/releases/download/"+url.PathEscape(version)+"/"+url.PathEscape(name)
}
// Never accept operator-provided URLs. The selected signed manifest dictates
// the exact artifact name. Redirects cannot target a local or arbitrary host.
func DownloadRelease(ctx context.Context,cache ReleaseCache,version string)(ReleaseManifest,error){
 var zero ReleaseManifest
 if !ValidReleaseTag(version)||cache.check()!=nil{return zero,ErrReleaseInvalid}
 client:=releaseHTTPClient();defer client.CloseIdleConnections()
 response,e:=releaseGET(ctx,client,releaseAssetURL(version,ReleaseManifestName));if e!=nil{return zero,e}
 raw,e:=io.ReadAll(io.LimitReader(response.Body,MaxReleaseManifest+1));response.Body.Close()
 if e!=nil{return zero,e}
 m,e:=VerifyReleaseManifest(raw,cache.PublicKey);if e!=nil||m.Version!=version||strings.Contains(m.Archive,"/"){return zero,ErrReleaseInvalid}
 response,e=releaseGET(ctx,client,releaseAssetURL(version,m.Archive));if e!=nil{return zero,e};defer response.Body.Close()
 if response.ContentLength>=0&&response.ContentLength!=m.Size{return zero,ErrReleaseInvalid}
 return cache.Import(ctx,raw,response.Body)
}
