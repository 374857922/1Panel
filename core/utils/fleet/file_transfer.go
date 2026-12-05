package fleet

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"time"
)

const maxFleetFileCopySize int64 = (4<<30)-(1<<20)
const fleetFileChunkSize int64 = 8<<20
const fleetFileChunkRetries = 3

type FileCopyResult struct {
	FileName string `json:"fileName"`
	Size int64 `json:"size"`
	SHA256 string `json:"sha256"`
}

func fileRequest(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,method,route string,body io.Reader)(*http.Response,error){
	if client==nil||endpoint.URL()==""||actor==""{return nil,ErrPeerDenied}
	u,err:=url.ParseRequestURI(route);if err!=nil||u.IsAbs()||u.Host!=""||!PanelAgentRequestAllowed(method,u,http.Header{}){return nil,ErrPeerDenied}
	target:=endpoint.URL()+u.EscapedPath();if u.RawQuery!=""{target+="?"+u.RawQuery}
	req,err:=http.NewRequestWithContext(ctx,method,target,body);if err!=nil{return nil,err}
	req.Header.Set("X-Panel-User",actor);req.Header.Set("User-Agent","1Panel-Fleet-FileCopy/1")
	return client.Do(req)
}
func fileRangeRequest(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,route,rangeHeader,lastModified string)(*http.Response,error){
	u,err:=url.ParseRequestURI(route);if err!=nil||!PanelAgentRequestAllowed(http.MethodGet,u,http.Header{}){return nil,ErrPeerDenied}
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint.URL()+u.EscapedPath()+"?"+u.RawQuery,nil);if err!=nil{return nil,err}
	req.Header.Set("X-Panel-User",actor);req.Header.Set("User-Agent","1Panel-Fleet-FileCopy/1");req.Header.Set("Range",rangeHeader)
	if lastModified!=""{req.Header.Set("If-Range",lastModified)}
	return client.Do(req)
}
func fileMultipartRequest(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,route,contentType string,body io.Reader)(*http.Response,error){
	u,err:=url.ParseRequestURI(route);if err!=nil||!PanelAgentRequestAllowed(http.MethodPost,u,http.Header{}){return nil,ErrPeerDenied}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,endpoint.URL()+u.EscapedPath(),body);if err!=nil{return nil,err}
	req.Header.Set("X-Panel-User",actor);req.Header.Set("User-Agent","1Panel-Fleet-FileCopy/1");req.Header.Set("Content-Type",contentType)
	return client.Do(req)
}
func getSourceChunk(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,sourcePath,lastModified string,start,end,total int64)([]byte,error){
	q:=url.Values{"path":[]string{sourcePath}}
	resp,err:=fileRangeRequest(ctx,client,endpoint,actor,"/api/v2/files/download?"+q.Encode(),fmt.Sprintf("bytes=%d-%d",start,end),lastModified)
	if err!=nil{return nil,err}
	defer resp.Body.Close()
	expected:=end-start+1
	want:=fmt.Sprintf("bytes %d-%d/%d",start,end,total)
	if resp.StatusCode!=http.StatusPartialContent||resp.Header.Get("Content-Range")!=want{return nil,fmt.Errorf("source range mismatch: %d %q",resp.StatusCode,resp.Header.Get("Content-Range"))}
	if lastModified!=""&&resp.Header.Get("Last-Modified")!=lastModified{return nil,errors.New("source file changed during transfer")}
	data,err:=io.ReadAll(io.LimitReader(resp.Body,expected+1))
	if err!=nil||int64(len(data))!=expected{return nil,errors.New("source chunk length mismatch")}
	return data,nil
}
func uploadFileChunk(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,uploadID,filename,destinationDir string,overwrite bool,index,count int,size,offset int64,chunk []byte)error{
	var last error
	for attempt:=0;attempt<fleetFileChunkRetries;attempt++{
		var body bytes.Buffer;form:=multipart.NewWriter(&body)
		fields:=map[string]string{
			"filename":filename,"chunkIndex":strconv.Itoa(index),"chunkCount":strconv.Itoa(count),
			"uploadID":uploadID,"fileSize":strconv.FormatInt(size,10),"offset":strconv.FormatInt(offset,10),
			"path":destinationDir,"overwrite":strconv.FormatBool(overwrite),
		}
		for key,value:=range fields{if err:=form.WriteField(key,value);err!=nil{return err}}
		part,err:=form.CreateFormFile("chunk",filename);if err!=nil{return err}
		if _,err=part.Write(chunk);err!=nil{return err}
		if err=form.Close();err!=nil{return err}
		resp,err:=fileMultipartRequest(ctx,client,endpoint,actor,"/api/v2/files/chunkupload",form.FormDataContentType(),bytes.NewReader(body.Bytes()))
		if err!=nil{last=err;continue}
		raw,readErr:=io.ReadAll(io.LimitReader(resp.Body,64<<10));resp.Body.Close()
		if readErr!=nil{last=readErr;continue}
		if resp.StatusCode>=400&&resp.StatusCode<500{return fmt.Errorf("destination rejected chunk: HTTP %d",resp.StatusCode)}
		if resp.StatusCode>=500{last=fmt.Errorf("destination chunk HTTP %d",resp.StatusCode);continue}
		var envelope struct{Code int `json:"code"`}
		if resp.StatusCode>=200&&resp.StatusCode<300&&json.Unmarshal(raw,&envelope)==nil&&envelope.Code==200{return nil}
		return errors.New("destination Agent did not confirm chunk")
	}
	if last==nil{last=errors.New("chunk retry budget exhausted")}
	return last
}
func uploadEmptyFile(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,filename,destinationDir string,overwrite bool)error{
	var body bytes.Buffer;form:=multipart.NewWriter(&body)
	_ = form.WriteField("path",destinationDir);_ = form.WriteField("overwrite",strconv.FormatBool(overwrite))
	part,err:=form.CreateFormFile("file",filename);if err!=nil{return err}
	_ = part
	if err=form.Close();err!=nil{return err}
	resp,err:=fileMultipartRequest(ctx,client,endpoint,actor,"/api/v2/files/upload",form.FormDataContentType(),bytes.NewReader(body.Bytes()))
	if err!=nil{return err};defer resp.Body.Close()
	raw,err:=io.ReadAll(io.LimitReader(resp.Body,64<<10));if err!=nil||resp.StatusCode<200||resp.StatusCode>=300{return errors.New("destination empty-file upload failed")}
	var envelope struct{Code int `json:"code"`};if json.Unmarshal(raw,&envelope)!=nil||envelope.Code!=200{return errors.New("destination Agent did not confirm empty-file upload")}
	return nil
}
func verifyDestinationFile(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,destinationPath string,maxSize int64)(int64,string,error){
	q:=url.Values{"path":[]string{destinationPath}}
	resp,err:=fileRequest(ctx,client,endpoint,actor,http.MethodGet,"/api/v2/files/download?"+q.Encode(),nil)
	if err!=nil{return 0,"",err};defer resp.Body.Close()
	if resp.StatusCode!=http.StatusOK{return 0,"",fmt.Errorf("destination verification HTTP %d",resp.StatusCode)}
	h:=sha256.New();size,err:=io.Copy(h,io.LimitReader(resp.Body,maxSize+1))
	if err!=nil||size>maxSize{return 0,"",errors.New("destination verification failed")}
	return size,hex.EncodeToString(h.Sum(nil)),nil
}
func stopRemoteChunkUpload(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor,uploadID string){
	body,_:=json.Marshal(map[string]string{"key":uploadID})
	_,_,_ = RemotePanelRequest(ctx,client,endpoint,actor,http.MethodPost,"/api/v2/files/chunkupload/stop",body)
}

// RemoteFileCopy uses the native resumable chunk-upload API. Each chunk is
// range-read from the source, retried idempotently at the destination, and
// the completed file is read back for a full SHA-256 verification.
func RemoteFileCopy(ctx context.Context,srcClient *http.Client,srcEndpoint AgentEndpoint,dstClient *http.Client,dstEndpoint AgentEndpoint,actor,sourcePath,destinationDir string,overwrite bool)(FileCopyResult,error){
	return RemoteFileCopyWithProgress(ctx,srcClient,srcEndpoint,dstClient,dstEndpoint,actor,sourcePath,destinationDir,overwrite,nil)
}

// FileCopyProgress reports acknowledged bytes, not bytes merely sent. A
// complete byte count is not proof of success: readback verification follows.
type FileCopyProgress func(total, acknowledged int64) error

func RemoteFileCopyWithProgress(ctx context.Context,srcClient *http.Client,srcEndpoint AgentEndpoint,dstClient *http.Client,dstEndpoint AgentEndpoint,actor,sourcePath,destinationDir string,overwrite bool,progress FileCopyProgress)(FileCopyResult,error){
	var out FileCopyResult
	if !strings.HasPrefix(sourcePath,"/")||path.Clean(sourcePath)!=sourcePath||sourcePath=="/"||!strings.HasPrefix(destinationDir,"/")||path.Clean(destinationDir)!=destinationDir||destinationDir=="/"{return out,ErrPeerDenied}
	name:=path.Base(sourcePath);if name=="."||name=="/"||strings.ContainsAny(name,"/\\"){return out,ErrPeerDenied}
	q:=url.Values{"path":[]string{sourcePath}}
	probe,err:=fileRequest(ctx,srcClient,srcEndpoint,actor,http.MethodGet,"/api/v2/files/download?"+q.Encode(),nil)
	if err!=nil{return out,err}
	if probe.StatusCode!=http.StatusOK{probe.Body.Close();return out,fmt.Errorf("source file read rejected: %d",probe.StatusCode)}
	size:=probe.ContentLength;lastModified:=probe.Header.Get("Last-Modified");probe.Body.Close()
	if size<0||size>maxFleetFileCopySize{return out,errors.New("source file size unavailable or exceeds Fleet transfer limit")}
	if progress!=nil{if err=progress(size,0);err!=nil{return out,err}}
	if size==0{
		if err=uploadEmptyFile(ctx,dstClient,dstEndpoint,actor,name,destinationDir,overwrite);err!=nil{return out,err}
		destinationSize,digest,verifyErr:=verifyDestinationFile(ctx,dstClient,dstEndpoint,actor,path.Join(destinationDir,name),maxFleetFileCopySize)
		if verifyErr!=nil||destinationSize!=0||digest!=hex.EncodeToString(sha256.New().Sum(nil)){return out,errors.New("empty file checksum verification failed")}
		return FileCopyResult{FileName:name,Size:0,SHA256:digest},nil
	}
	var idBytes [16]byte;if _,err=rand.Read(idBytes[:]);err!=nil{return out,err};uploadID:=hex.EncodeToString(idBytes[:])
	complete:=false
	defer func(){if !complete{cleanup,cancel:=context.WithTimeout(context.WithoutCancel(ctx),5*time.Second);defer cancel();stopRemoteChunkUpload(cleanup,dstClient,dstEndpoint,actor,uploadID)}}()
	count:=int((size+fleetFileChunkSize-1)/fleetFileChunkSize)
	if count<1||count>512{return out,errors.New("invalid chunk count")}
	hash:=sha256.New()
	for index,offset:=0,int64(0);offset<size;index++{
		end:=offset+fleetFileChunkSize-1;if end>=size{end=size-1}
		var chunk []byte
		var readErr error
		for attempt:=0;attempt<fleetFileChunkRetries;attempt++{chunk,readErr=getSourceChunk(ctx,srcClient,srcEndpoint,actor,sourcePath,lastModified,offset,end,size);if readErr==nil{break}}
		if readErr!=nil{return out,readErr}
		if _,err=hash.Write(chunk);err!=nil{return out,err}
		if err=uploadFileChunk(ctx,dstClient,dstEndpoint,actor,uploadID,name,destinationDir,overwrite,index,count,size,offset,chunk);err!=nil{return out,err}
		offset=end+1
		if progress!=nil{if err=progress(size,offset);err!=nil{return out,err}}
	}
	sourceDigest:=hex.EncodeToString(hash.Sum(nil))
	destinationSize,destinationDigest,err:=verifyDestinationFile(ctx,dstClient,dstEndpoint,actor,path.Join(destinationDir,name),maxFleetFileCopySize)
	if err!=nil||destinationSize!=size||destinationDigest!=sourceDigest{return out,errors.New("cross-node file checksum mismatch")}
	complete=true
	return FileCopyResult{FileName:name,Size:size,SHA256:sourceDigest},nil
}

type FileCopyPreflight struct {
	FileName string `json:"fileName"`
	Size int64 `json:"size"`
	DestinationExists bool `json:"destinationExists"`
}
var (
	ErrFileCopySource=errors.New("source file missing or invalid")
	ErrFileCopyDestination=errors.New("destination directory missing or invalid")
	ErrFileCopyConflict=errors.New("destination already exists")
	ErrFileCopySize=errors.New("source size exceeds transfer limit")
)
type nativeFileInfo struct{
	Path string `json:"path"`
	Size int64 `json:"size"`
	IsDir bool `json:"isDir"`
}
func remoteFileStat(ctx context.Context,client *http.Client,endpoint AgentEndpoint,actor string,paths []string)(map[string]nativeFileInfo,error){
	raw,_:=json.Marshal(map[string]any{"paths":paths})
	status,body,err:=RemotePanelRequest(ctx,client,endpoint,actor,http.MethodPost,"/api/v2/files/batch/check",raw)
	if err!=nil||status!=200{return nil,errors.New("native file check unavailable")}
	var envelope struct{Code int `json:"code"`;Data []nativeFileInfo `json:"data"`}
	if json.Unmarshal(body,&envelope)!=nil||envelope.Code!=200{return nil,errors.New("native file check rejected")}
	out:=make(map[string]nativeFileInfo)
	for _,info:=range envelope.Data{out[info.Path]=info}
	return out,nil
}
// CheckRemoteFileCopy verifies native source metadata and destination
// directory/conflict status. It never writes a file; execution repeats it.
func CheckRemoteFileCopy(ctx context.Context,srcClient *http.Client,srcEndpoint AgentEndpoint,dstClient *http.Client,dstEndpoint AgentEndpoint,actor,sourcePath,destinationDir string,overwrite bool)(FileCopyPreflight,error){
	var out FileCopyPreflight
	if !strings.HasPrefix(sourcePath,"/")||path.Clean(sourcePath)!=sourcePath||sourcePath=="/"||!strings.HasPrefix(destinationDir,"/")||path.Clean(destinationDir)!=destinationDir||destinationDir=="/"{return out,ErrPeerDenied}
	name:=path.Base(sourcePath)
	if name=="."||name=="/"||strings.ContainsAny(name,"/\\"){return out,ErrPeerDenied}
	source,err:=remoteFileStat(ctx,srcClient,srcEndpoint,actor,[]string{sourcePath})
	if err!=nil{return out,err}
	info,exists:=source[sourcePath];if !exists||info.IsDir||info.Size<0{return out,ErrFileCopySource}
	if info.Size>maxFleetFileCopySize{return out,ErrFileCopySize}
	target:=path.Join(destinationDir,name)
	dest,err:=remoteFileStat(ctx,dstClient,dstEndpoint,actor,[]string{destinationDir,target})
	if err!=nil{return out,err}
	dir,exists:=dest[destinationDir];if !exists||!dir.IsDir{return out,ErrFileCopyDestination}
	existing,exists:=dest[target]
	if exists&&(existing.IsDir||!overwrite){return out,ErrFileCopyConflict}
	return FileCopyPreflight{FileName:name,Size:info.Size,DestinationExists:exists},nil
}
