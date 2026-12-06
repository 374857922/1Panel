//go:build linux

package fleet

import(
 "bytes"
 "context"
 "encoding/json"
 "io"
 "mime/multipart"
 "net/http"
 "strings"
)

const ReleaseImportPath="/fleet/v1/releases/import"

// Reusable streaming multipart parser. No caller-provided file names or
// paths ever become local destinations. The signed manifest is verified
// before consuming the archive.
func ImportReleaseRequest(w http.ResponseWriter,r *http.Request,cache ReleaseCache)(ReleaseManifest,error){
 var zero ReleaseManifest
 r.Body=http.MaxBytesReader(w,r.Body,MaxReleaseArchive+MaxReleaseManifest+(1<<20))
 reader,e:=r.MultipartReader();if e!=nil{return zero,e}
 part,e:=reader.NextPart();if e!=nil||part.FormName()!="manifest"{return zero,ErrReleaseInvalid}
 raw,e:=io.ReadAll(io.LimitReader(part,MaxReleaseManifest+1))
 if e!=nil||len(raw)>MaxReleaseManifest{return zero,ErrReleaseInvalid}
 if _,e=VerifyReleaseManifest(raw,cache.PublicKey);e!=nil{return zero,e}
 part.Close()
 archive,e:=reader.NextPart();if e!=nil||archive.FormName()!="archive"{return zero,ErrReleaseInvalid}
 return cache.Import(r.Context(),raw,archive)
}
func WrapReleaseImport(p Pairing,check PeerAuthorizer,next http.Handler,cache ReleaseCache)http.Handler{
 if cache.Dir==""{return next}
 route:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store")
  if r.URL.RawPath!=""||r.URL.RawQuery!=""||r.Header.Get("Upgrade")!=""{http.NotFound(w,r);return}
  if r.Method==http.MethodGet&&r.ContentLength==0&&len(r.TransferEncoding)==0{
   if r.URL.Path!=ReleaseImportPath{
    id:=strings.TrimPrefix(r.URL.Path,ReleaseImportPath+"/")
    m,_,f,e:=cache.OpenVerifiedBundle(r.Context(),id);if e!=nil{http.Error(w,"release not verified",404);return};f.Close()
    w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(m);return
   }
   v,e:=cache.List();if e!=nil{http.Error(w,"release cache unavailable",503);return}
   w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(v);return
  }
  if r.Method!=http.MethodPost||r.URL.Path!=ReleaseImportPath{http.NotFound(w,r);return}
  m,e:=ImportReleaseRequest(w,r,cache);if e!=nil{http.Error(w,"release import rejected",409);return}
  w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(m)
 }),[]byte(p.CA),p.ControlPlaneID,p.NodeID,check)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path==ReleaseImportPath||strings.HasPrefix(r.URL.Path,ReleaseImportPath+"/"){route.ServeHTTP(w,r);return}
  next.ServeHTTP(w,r)
 })
}
func RemoteReleaseInventory(ctx context.Context,client *http.Client,ep AgentEndpoint)([]ReleaseManifest,error){
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+ReleaseImportPath,nil);if e!=nil{return nil,e}
 resp,e:=client.Do(req);if e!=nil{return nil,e};defer resp.Body.Close()
 if resp.StatusCode!=200{return nil,ErrReleaseInvalid}
 raw,e:=io.ReadAll(io.LimitReader(resp.Body,(256<<10)+1));if e!=nil||len(raw)>256<<10{return nil,ErrReleaseInvalid}
 var list []ReleaseManifest
 if json.Unmarshal(raw,&list)!=nil||len(list)>maxCachedReleases{return nil,ErrReleaseInvalid}
 return list,nil
}
func RemoteImportRelease(ctx context.Context,client *http.Client,ep AgentEndpoint,m ReleaseManifest,raw []byte,archive io.Reader)error{
 // Build multipart headers/trailer in memory; the large archive is streamed
 // directly from the verified file descriptor, with an exact length.
 var prefix bytes.Buffer
 w:=multipart.NewWriter(&prefix)
 part,e:=w.CreateFormFile("manifest",ReleaseManifestName);if e!=nil{return e}
 if _,e=part.Write(raw);e!=nil{return e}
 if _,e=w.CreateFormFile("archive",m.Archive);e!=nil{return e}
 first:=append([]byte(nil),prefix.Bytes()...)
 prefix.Reset()
 if e=w.Close();e!=nil{return e}
 tail:=append([]byte(nil),prefix.Bytes()...)
 req,e:=http.NewRequestWithContext(ctx,http.MethodPost,ep.URL()+ReleaseImportPath,io.MultiReader(bytes.NewReader(first),io.LimitReader(archive,m.Size),bytes.NewReader(tail)));if e!=nil{return e}
 req.ContentLength=int64(len(first)+len(tail))+m.Size
 req.Header.Set("Content-Type",w.FormDataContentType())
 resp,e:=client.Do(req);if e!=nil{return e};defer resp.Body.Close()
 if resp.StatusCode!=200{return ErrReleaseInvalid}
 data,e:=io.ReadAll(io.LimitReader(resp.Body,MaxReleaseManifest+1))
 var confirmed ReleaseManifest
 if e!=nil||len(data)>MaxReleaseManifest||json.Unmarshal(data,&confirmed)!=nil||confirmed.SHA256!=m.SHA256||confirmed.Version!=m.Version||confirmed.Revision!=m.Revision{return ErrReleaseInvalid}
 return nil
}

func RemoteReleaseProof(ctx context.Context,client *http.Client,ep AgentEndpoint,id string)(ReleaseManifest,error){
 var m ReleaseManifest
 if !validLeaseHex(id){return m,ErrReleaseInvalid}
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+ReleaseImportPath+"/"+id,nil);if e!=nil{return m,e}
 resp,e:=client.Do(req);if e!=nil{return m,e};defer resp.Body.Close()
 if resp.StatusCode!=200{return m,ErrReleaseInvalid}
 raw,e:=io.ReadAll(io.LimitReader(resp.Body,MaxReleaseManifest+1))
 if e!=nil||len(raw)>MaxReleaseManifest||json.Unmarshal(raw,&m)!=nil||m.SHA256!=id{return ReleaseManifest{},ErrReleaseInvalid}
 return m,nil
}
