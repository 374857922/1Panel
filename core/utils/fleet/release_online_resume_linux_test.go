//go:build linux
package fleet

import(
 "context"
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
