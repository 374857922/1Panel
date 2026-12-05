package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

const maxFleetFileCopySize int64 = (4<<30)-(1<<20)
type FileCopyResult struct{FileName string `json:"fileName"`;Size int64 `json:"size"`;SHA256 string `json:"sha256"`}
type copyStreamResult struct{size int64;digest string;err error}

func fileRequest(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,method,route string,body io.Reader)(*http.Response,error){
	if client==nil||endpoint.URL()==""||actor==""{return nil,ErrPeerDenied}
	u,err:=url.ParseRequestURI(route);if err!=nil||u.IsAbs()||u.Host!=""||!PanelAgentRequestAllowed(method,u,http.Header{}){return nil,ErrPeerDenied}
	target:=endpoint.URL()+u.EscapedPath();if u.RawQuery!=""{target+="?"+u.RawQuery}
	req,err:=http.NewRequestWithContext(ctx,method,target,body);if err!=nil{return nil,err}
	req.Header.Set("X-Panel-User",actor);req.Header.Set("User-Agent","1Panel-Fleet-FileCopy/1")
	return client.Do(req)
}
func RemoteFileCopy(ctx context.Context,srcClient *http.Client,srcEndpoint AgentEndpoint,dstClient *http.Client,dstEndpoint AgentEndpoint,actor,sourcePath,destinationDir string,overwrite bool)(FileCopyResult,error){
	var out FileCopyResult
	if !strings.HasPrefix(sourcePath,"/")||path.Clean(sourcePath)!=sourcePath||sourcePath=="/"||!strings.HasPrefix(destinationDir,"/")||path.Clean(destinationDir)!=destinationDir||destinationDir=="/"{return out,ErrPeerDenied}
	name:=path.Base(sourcePath);if name=="."||name=="/"||strings.ContainsAny(name,"/\\"){return out,ErrPeerDenied}
	q:=url.Values{"path":[]string{sourcePath}}
	srcResp,err:=fileRequest(ctx,srcClient,srcEndpoint,actor,http.MethodGet,"/api/v2/files/download?"+q.Encode(),nil)
	if err!=nil{return out,err};defer srcResp.Body.Close()
	if srcResp.StatusCode!=http.StatusOK{return out,fmt.Errorf("source file read rejected: %d",srcResp.StatusCode)}
	if srcResp.ContentLength>maxFleetFileCopySize{return out,errors.New("source file exceeds Fleet transfer limit")}
	reader,writer:=io.Pipe();form:=multipart.NewWriter(writer);done:=make(chan copyStreamResult,1)
	go func(){
		h:=sha256.New();res:=copyStreamResult{}
		if err:=form.WriteField("path",destinationDir);err!=nil{res.err=err}
		if res.err==nil{res.err=form.WriteField("overwrite",strconv.FormatBool(overwrite))}
		var part io.Writer
		if res.err==nil{part,res.err=form.CreateFormFile("file",name)}
		if res.err==nil{res.size,res.err=io.Copy(io.MultiWriter(part,h),io.LimitReader(srcResp.Body,maxFleetFileCopySize+1))}
		if res.err==nil&&res.size>maxFleetFileCopySize{res.err=errors.New("source file exceeds Fleet transfer limit")}
		if closeErr:=form.Close();res.err==nil{res.err=closeErr}
		if res.err==nil{res.digest=hex.EncodeToString(h.Sum(nil))}
		_ = writer.CloseWithError(res.err);done<-res
	}()
	dstReq,err:=http.NewRequestWithContext(ctx,http.MethodPost,dstEndpoint.URL()+"/api/v2/files/upload",reader)
	if err!=nil{_ = reader.CloseWithError(err);return out,err}
	dstReq.Header.Set("Content-Type",form.FormDataContentType());dstReq.Header.Set("X-Panel-User",actor);dstReq.Header.Set("User-Agent","1Panel-Fleet-FileCopy/1")
	dstResp,requestErr:=dstClient.Do(dstReq)
	if requestErr!=nil{_ = reader.CloseWithError(requestErr);stream:=<-done;_ = stream;return out,requestErr}
	body,readErr:=io.ReadAll(io.LimitReader(dstResp.Body,64<<10));dstResp.Body.Close()
	stream:=<-done
	if readErr!=nil||stream.err!=nil{return out,errors.New("file upload stream failed")}
	if dstResp.StatusCode<200||dstResp.StatusCode>=300{return out,fmt.Errorf("destination upload rejected: %d",dstResp.StatusCode)}
	var envelope struct{Code int `json:"code"`};if json.Unmarshal(body,&envelope)!=nil||envelope.Code!=200{return out,errors.New("destination Agent did not confirm upload")}
	// Read the destination back and verify bytes; an HTTP 200 upload response alone
	// is not treated as proof that the two nodes contain identical content.
	dq:=url.Values{"path":[]string{path.Join(destinationDir,name)}}
	verifyResp,err:=fileRequest(ctx,dstClient,dstEndpoint,actor,http.MethodGet,"/api/v2/files/download?"+dq.Encode(),nil)
	if err!=nil{return out,err};defer verifyResp.Body.Close()
	if verifyResp.StatusCode!=http.StatusOK{return out,errors.New("destination verification read failed")}
	h:=sha256.New();size,err:=io.Copy(h,io.LimitReader(verifyResp.Body,maxFleetFileCopySize+1))
	if err!=nil||size>maxFleetFileCopySize{return out,errors.New("destination verification failed")}
	digest:=hex.EncodeToString(h.Sum(nil))
	if size!=stream.size||digest!=stream.digest{return out,errors.New("cross-node file checksum mismatch")}
	return FileCopyResult{FileName:name,Size:size,SHA256:digest},nil
}
