//go:build linux
package fleet

import(
 "context"
 "fmt"
 "strconv"
 "net/http"
 "net/http/httptest"
 "bytes"
 "testing"
)
func TestDownloadRangeRefusesWrongResponse(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 c:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Content-Range","bytes 1-2/3");w.WriteHeader(206);_,_=w.Write([]byte("ab"))
 }));defer srv.Close()
 if _,e:=downloadReleaseRange(context.Background(),srv.Client(),c,m,raw,srv.URL);e==nil{t.Fatal("wrong range accepted")}
 srv2:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){_,_=w.Write(archive)}));defer srv2.Close()
 if _,e:=downloadReleaseRange(context.Background(),srv2.Client(),c,m,raw,srv2.URL);e!=nil{t.Fatal(e)}
 _,_,f,e:=c.OpenVerifiedBundle(context.Background(),m.SHA256);if e!=nil{t.Fatal(e)};defer f.Close()
 got:=make([]byte,len(archive));if _,e=f.ReadAt(got,0);e!=nil||!bytes.Equal(got,archive){t.Fatal("archive mismatch",e)}
}

func TestDownloadRangeResumesAfterTruncatedStream(t *testing.T){
 raw,archive,m,pub:=fixturePaddedRelease(t,"",int(2*ReleaseChunkSize+ReleaseChunkSize/2))
 if m.Size<=2*ReleaseChunkSize{t.Fatal("fixture too small")}
 c:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 ctx:=context.Background()
 broken:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Content-Length",strconv.FormatInt(m.Size,10))
  _,_=w.Write(archive[:ReleaseChunkSize+123])
 }));defer broken.Close()
 if _,e:=downloadReleaseRange(ctx,broken.Client(),c,m,raw,broken.URL);e==nil{t.Fatal("truncated stream accepted")}
 rows,e:=c.ListResume();if e!=nil||len(rows)!=1||rows[0].Offset!=ReleaseChunkSize{t.Fatal("wrong durable checkpoint",rows,e)}
 // New cache object simulates process restart. A server ignoring Range
 // must not overwrite the already-persisted first chunk.
 c=ReleaseCache{Dir:c.Dir,PublicKey:pub}
 ignored:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){_,_=w.Write(archive)}));defer ignored.Close()
 if _,e=downloadReleaseRange(ctx,ignored.Client(),c,m,raw,ignored.URL);e==nil{t.Fatal("ignored Range accepted")}
 resumed:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.Header.Get("Range")!=fmt.Sprintf("bytes=%d-",ReleaseChunkSize){w.WriteHeader(400);return}
  w.Header().Set("Content-Range",fmt.Sprintf("bytes %d-%d/%d",ReleaseChunkSize,m.Size-1,m.Size))
  w.Header().Set("Content-Length",strconv.FormatInt(m.Size-ReleaseChunkSize,10))
  w.WriteHeader(206);_,_=w.Write(archive[ReleaseChunkSize:])
 }));defer resumed.Close()
 if _,e=downloadReleaseRange(ctx,resumed.Client(),c,m,raw,resumed.URL);e!=nil{t.Fatal("resume failed",e)}
 rows,e=c.ListResume();if e!=nil||len(rows)!=0{t.Fatal("completed partial retained",rows,e)}
 if _,_,f,e:=c.OpenVerifiedBundle(ctx,m.SHA256);e!=nil{t.Fatal(e)}else{f.Close()}
}
