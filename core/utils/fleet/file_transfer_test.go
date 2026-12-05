package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

type fileTransferRoundTripper func(*http.Request)(*http.Response,error)
func(f fileTransferRoundTripper)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}

func TestRemoteFileCopyStreamsAndVerifiesChecksum(t *testing.T){
	srcEndpoint,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	dstEndpoint,err:=ParseAgentEndpoint("https://10.0.0.3:9443");if err!=nil{t.Fatal(err)}
	payload:=bytes.Repeat([]byte("fleet-file-copy\x00"),32768)
	stored:=[]byte(nil)
	src:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
		if r.Method!=http.MethodGet||r.URL.Path!="/api/v2/files/download"||r.URL.Query().Get("path")!="/opt/archive.tar.zst"||r.Header.Get("X-Panel-User")!="admin"{t.Fatalf("bad source request %s %s",r.Method,r.URL)}
		return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(bytes.NewReader(payload)),ContentLength:int64(len(payload))},nil
	})}
	dst:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
		if r.Header.Get("X-Panel-User")!="admin"{t.Fatal("missing audit actor")}
		if r.Method==http.MethodPost&&r.URL.Path=="/api/v2/files/upload"{
			_,params,err:=mime.ParseMediaType(r.Header.Get("Content-Type"));if err!=nil{t.Fatal(err)}
			mr:=multipart.NewReader(r.Body,params["boundary"])
			for{part,e:=mr.NextPart();if e==io.EOF{break};if e!=nil{t.Fatal(e)}
				switch part.FormName(){case "path":b,_:=io.ReadAll(part);if string(b)!="/var/backups"{t.Fatalf("destination path %s",b)}
				case "overwrite":b,_:=io.ReadAll(part);if string(b)!="false"{t.Fatalf("overwrite=%s",b)}
				case "file":if part.FileName()!="archive.tar.zst"{t.Fatalf("filename=%s",part.FileName())};stored,_=io.ReadAll(part)
				}
			}
			return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(`{"code":200}`))},nil
		}
		if r.Method==http.MethodGet&&r.URL.Path=="/api/v2/files/download"&&r.URL.Query().Get("path")=="/var/backups/archive.tar.zst"{
			return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(bytes.NewReader(stored)),ContentLength:int64(len(stored))},nil
		}
		t.Fatalf("unexpected destination request %s %s",r.Method,r.URL)
		return nil,nil
	})}
	got,err:=RemoteFileCopy(context.Background(),src,srcEndpoint,dst,dstEndpoint,"admin","/opt/archive.tar.zst","/var/backups",false)
	if err!=nil{t.Fatal(err)}
	if !bytes.Equal(stored,payload)||got.Size!=int64(len(payload))||got.FileName!="archive.tar.zst"||len(got.SHA256)!=64{t.Fatalf("copy result %+v",got)}
	var _ = json.Valid
}
