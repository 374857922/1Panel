package fleet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

type fileTransferRoundTripper func(*http.Request)(*http.Response,error)
func(f fileTransferRoundTripper)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}

func TestRemoteFileCopyResumableChunksAndChecksum(t *testing.T){
	srcEndpoint,err:=ParseAgentEndpoint("https://10.0.0.2:9443");if err!=nil{t.Fatal(err)}
	dstEndpoint,err:=ParseAgentEndpoint("https://10.0.0.3:9443");if err!=nil{t.Fatal(err)}
	payload:=bytes.Repeat([]byte("fleet-file-copy\x00"),int(fleetFileChunkSize/16)+23)
	stored:=make([]byte,len(payload));var uploadCalls int
	src:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
		if r.Method!=http.MethodGet||r.URL.Path!="/api/v2/files/download"||r.URL.Query().Get("path")!="/opt/archive.tar.zst"||r.Header.Get("X-Panel-User")!="admin"{t.Fatalf("bad source request %s %s",r.Method,r.URL)}
		h:=make(http.Header);h.Set("Last-Modified","Sat, 05 Dec 2026 00:00:00 GMT")
		if raw:=r.Header.Get("Range");raw!=""{
			var start,end int64;if _,e:=fmt.Sscanf(raw,"bytes=%d-%d",&start,&end);e!=nil{t.Fatal(e)}
			h.Set("Content-Range",fmt.Sprintf("bytes %d-%d/%d",start,end,len(payload)));h.Set("Last-Modified","Sat, 05 Dec 2026 00:00:00 GMT")
			return &http.Response{StatusCode:206,Header:h,Body:io.NopCloser(bytes.NewReader(payload[start:end+1])),ContentLength:end-start+1},nil
		}
		return &http.Response{StatusCode:200,Header:h,Body:io.NopCloser(bytes.NewReader(payload)),ContentLength:int64(len(payload))},nil
	})}
	dst:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
		if r.Header.Get("X-Panel-User")!="admin"{t.Fatal("missing audit actor")}
		if r.Method==http.MethodPost&&r.URL.Path=="/api/v2/files/chunkupload"{
			uploadCalls++
			_,params,e:=mime.ParseMediaType(r.Header.Get("Content-Type"));if e!=nil{t.Fatal(e)}
			mr:=multipart.NewReader(r.Body,params["boundary"]);fields:=map[string]string{};var chunk []byte
			for{part,e:=mr.NextPart();if e==io.EOF{break};if e!=nil{t.Fatal(e)};b,_:=io.ReadAll(part);if part.FormName()=="chunk"{chunk=b}else{fields[part.FormName()]=string(b)}}
			if fields["filename"]!="archive.tar.zst"||fields["path"]!="/var/backups"||fields["overwrite"]!="false"||fields["fileSize"]!=strconv.Itoa(len(payload)){t.Fatalf("fields=%+v",fields)}
			offset,_:=strconv.Atoi(fields["offset"]);copy(stored[offset:],chunk)
			// Simulate a lost response after the first chunk was accepted. Retrying
			// the same offset must be idempotent.
			if uploadCalls==1{return nil,fmt.Errorf("simulated response loss")}
			return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(`{"code":200,"data":true}`))},nil
		}
		if r.Method==http.MethodGet&&r.URL.Path=="/api/v2/files/download"&&r.URL.Query().Get("path")=="/var/backups/archive.tar.zst"{
			return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(bytes.NewReader(stored)),ContentLength:int64(len(stored))},nil
		}
		if r.Method==http.MethodPost&&r.URL.Path=="/api/v2/files/chunkupload/stop"{return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(`{"code":200}`))},nil}
		t.Fatalf("unexpected destination request %s %s",r.Method,r.URL)
		return nil,nil
	})}
	var last int64
	var updates int
	got,err:=RemoteFileCopyWithProgress(context.Background(),src,srcEndpoint,dst,dstEndpoint,"admin","/opt/archive.tar.zst","/var/backups",false,func(total,ack int64)error{
		if total!=int64(len(payload))||ack<last||ack>total{t.Fatalf("bad progress %d/%d",ack,total)}
		last=ack;updates++;return nil
	})
	if last!=int64(len(payload))||updates<3{t.Fatalf("missing progress: %d, %d",last,updates)}
	if err!=nil{t.Fatal(err)}
	if !bytes.Equal(stored,payload)||got.Size!=int64(len(payload))||got.FileName!="archive.tar.zst"||len(got.SHA256)!=64||uploadCalls<2{t.Fatalf("copy result %+v calls=%d",got,uploadCalls)}
}

func TestFileCopyPreflight(t *testing.T){
	srcEndpoint,_:=ParseAgentEndpoint("https://10.0.0.2:9443")
	dstEndpoint,_:=ParseAgentEndpoint("https://10.0.0.3:9443")
	source:=`{"code":200,"data":[{"path":"/opt/test.bin","size":123,"isDir":false}]}`
	dest:=`{"code":200,"data":[{"path":"/backup","isDir":true}]}`
	mock:=func(response *string)*http.Client{return &http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
		if r.Method!=http.MethodPost||r.URL.Path!="/api/v2/files/batch/check"{t.Fatalf("unexpected preflight side effect %s %s",r.Method,r.URL)}
		return &http.Response{StatusCode:200,Header:make(http.Header),Body:io.NopCloser(strings.NewReader(*response))},nil
	})}}
	check:=func(overwrite bool)(FileCopyPreflight,error){return CheckRemoteFileCopy(context.Background(),mock(&source),srcEndpoint,mock(&dest),dstEndpoint,"admin","/opt/test.bin","/backup",overwrite)}
	got,err:=check(false);if err!=nil||got.Size!=123||got.FileName!="test.bin"||got.DestinationExists{t.Fatalf("ready %+v %v",got,err)}
	dest=`{"code":200,"data":[{"path":"/backup","isDir":true},{"path":"/backup/test.bin","size":123,"isDir":false}]}`
	if _,err=check(false);!errors.Is(err,ErrFileCopyConflict){t.Fatalf("conflict %v",err)}
	got,err=check(true);if err!=nil||!got.DestinationExists{t.Fatalf("overwrite %+v %v",got,err)}
	dest=`{"code":200,"data":[]}`
	if _,err=check(true);!errors.Is(err,ErrFileCopyDestination){t.Fatalf("missing dir %v",err)}
	source=`{"code":200,"data":[]}`
	if _,err=check(true);!errors.Is(err,ErrFileCopySource){t.Fatalf("missing source %v",err)}
}
