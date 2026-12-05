package fleet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestDurableCopyChecksStagingAndOriginalDigest(t *testing.T){
	data:=bytes.Repeat([]byte{0x42},int(fleetFileChunkSize)+17)
	sum:=sha256.Sum256(data);digest:=hex.EncodeToString(sum[:])
	srcEP,_:=ParseAgentEndpoint("https://10.0.0.2:9443")
	dstEP,_:=ParseAgentEndpoint("https://10.0.0.3:9443")
	id:=strings.Repeat("a",32)
	stagePath:="/backup/.1panel-upload-"+id+".part"
	response:=func(b []byte,r *http.Request)(*http.Response,error){
		h:=http.Header{};h.Set("Last-Modified","Sat, 05 Dec 2026 00:00:00 GMT")
		if value:=r.Header.Get("Range");value!=""{
			var start,end int64
			if _,err:=fmt.Sscanf(value,"bytes=%d-%d",&start,&end);err!=nil||start<0||end<start||end>=int64(len(b)){t.Fatalf("invalid range %s",value)}
			h.Set("Content-Range",fmt.Sprintf("bytes %d-%d/%d",start,end,len(b)))
			return &http.Response{StatusCode:206,Header:h,Body:io.NopCloser(bytes.NewReader(b[start:end+1])),ContentLength:end-start+1},nil
		}
		return &http.Response{StatusCode:200,Header:h,Body:io.NopCloser(bytes.NewReader(b)),ContentLength:int64(len(b))},nil
	}
	src:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){return response(data,r)})}
	for _,mode:=range []string{"matching","corrupt","missing","completed","conflict","changed-source"}{
		t.Run(mode,func(t *testing.T){
			var stage,target []byte
			switch mode{
			case "matching","corrupt":stage=bytes.Clone(data[:fleetFileChunkSize]);if mode=="corrupt"{stage[0]^=1}
			case "completed","conflict":target=bytes.Clone(data);if mode=="conflict"{target[0]^=1}
			}
			writes:=0
			dst:=&http.Client{Transport:fileTransferRoundTripper(func(r *http.Request)(*http.Response,error){
				switch r.URL.Path{
				case "/api/v2/files/batch/check":
					items:=[]nativeFileInfo{{Path:"/backup",IsDir:true}}
					if stage!=nil{items=append(items,nativeFileInfo{Path:stagePath,Size:int64(len(stage))})}
					if target!=nil{items=append(items,nativeFileInfo{Path:"/backup/test.bin",Size:int64(len(target))})}
					raw,_:=json.Marshal(map[string]any{"code":200,"data":items})
					return response(raw,r)
				case "/api/v2/files/download":
					if r.URL.Query().Get("path")==stagePath{return response(stage,r)}
					return response(target,r)
				case "/api/v2/files/chunkupload":
					writes++
					_,params,e:=mime.ParseMediaType(r.Header.Get("Content-Type"));if e!=nil{t.Fatal(e)}
					mr:=multipart.NewReader(r.Body,params["boundary"])
					fields:=map[string]string{};var chunk []byte
					for{part,e:=mr.NextPart();if e==io.EOF{break};if e!=nil{t.Fatal(e)};b,_:=io.ReadAll(part);if part.FormName()=="chunk"{chunk=b}else{fields[part.FormName()]=string(b)}}
					if fields["uploadID"]!=id||fields["overwrite"]!="false"{t.Fatalf("unexpected upload fields %+v",fields)}
					offset,e:=strconv.Atoi(fields["offset"]);if e!=nil||offset>len(stage){t.Fatalf("bad offset %d",offset)}
					if end:=offset+len(chunk);end>len(stage){stage=append(stage,make([]byte,end-len(stage))...)}
					copy(stage[offset:],chunk)
					if len(stage)==len(data){target=stage;stage=nil}
					return response([]byte(`{"code":200}`),r)
				default:t.Fatalf("unexpected %s",r.URL);return nil,nil
				}
			})}
			expected:=digest
			if mode=="changed-source"{expected=strings.Repeat("0",64)}
			var last int64;checkpointed:=false
			out,err:=RemoteDurableFileCopy(context.Background(),src,srcEP,dst,dstEP,"admin","/data/test.bin","/backup",id,int64(len(data)),expected,func(d string)error{checkpointed=true;if d!=digest{t.Fatal("wrong digest")};return nil},func(total,ack int64)error{
				if !checkpointed||ack<last||ack>total{t.Fatal("invalid checkpoint")};last=ack;return nil
			})
			if mode=="conflict"||mode=="changed-source"{if err==nil||writes!=0{t.Fatalf("unsafe mutation %d %v",writes,err)};return}
			want:=2;if mode=="matching"{want=1};if mode=="completed"{want=0}
			if err!=nil||out.SHA256!=digest||writes!=want||!bytes.Equal(target,data)||last!=int64(len(data)){t.Fatalf("mode %s: result %+v writes %d expected %d progress %d err %v",mode,out,writes,want,last,err)}
		})
	}
}
