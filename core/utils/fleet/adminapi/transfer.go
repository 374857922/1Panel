package adminapi

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
)

type fileTransferRequest struct {
	SourceNodeID string `json:"sourceNodeId"`
	DestinationNodeID string `json:"destinationNodeId"`
	SourcePath string `json:"sourcePath"`
	DestinationDir string `json:"destinationDir"`
	Overwrite bool `json:"overwrite"`
	Confirm bool `json:"confirm"`
	DryRun bool `json:"dryRun"`
	Background bool `json:"background"`
}
func validTransferPath(v string)bool{return v!=""&&len(v)<=4096&&strings.HasPrefix(v,"/")&&path.Clean(v)==v&&!strings.ContainsRune(v,0)&&v!="/"&&!strings.Contains(v,"/../")}
func(a API)transferFile(c *gin.Context){
	var req fileTransferRequest;if !read(c,&req){return}
	if req.SourceNodeID==req.DestinationNodeID||!validTransferPath(req.SourcePath)||!validTransferPath(req.DestinationDir)||!req.DryRun&&!req.Confirm{fail(c,400,"FLEET_INVALID_INPUT");return}
	if req.Background&&!req.DryRun&&!a.FileJobsEnabled{fail(c,503,"FLEET_FILE_WORKER_DISABLED");return}
	src,_,err:=a.eligibleNode(c.Request.Context(),req.SourceNodeID,"panel-proxy");if err!=nil{fail(c,409,"FLEET_SOURCE_NODE_UNAVAILABLE");return}
	dst,_,err:=a.eligibleNode(c.Request.Context(),req.DestinationNodeID,"panel-proxy");if err!=nil{fail(c,409,"FLEET_DESTINATION_NODE_UNAVAILABLE");return}
	srcClient,srcEndpoint,err:=a.clientForNode(c.Request.Context(),src);if err!=nil{fail(c,503,"FLEET_SOURCE_UNAVAILABLE");return};defer srcClient.CloseIdleConnections()
	dstClient,dstEndpoint,err:=a.clientForNode(c.Request.Context(),dst);if err!=nil{fail(c,503,"FLEET_DESTINATION_UNAVAILABLE");return};defer dstClient.CloseIdleConnections()
	watch,stop:=srcClient.watch(c.Request.Context(),dstClient)
	defer stop()
	check,cancelCheck:=context.WithTimeout(watch,20*time.Second)
	preview,err:=fleet.CheckRemoteFileCopy(check,srcClient.Client,srcEndpoint,dstClient.Client,dstEndpoint,actor(c),req.SourcePath,req.DestinationDir,req.Overwrite)
	cancelCheck()
	if err!=nil{
		switch{
		case errors.Is(err,fleet.ErrFileCopySource):fail(c,409,"FLEET_FILE_SOURCE_INVALID")
		case errors.Is(err,fleet.ErrFileCopyDestination):fail(c,409,"FLEET_FILE_DESTINATION_INVALID")
		case errors.Is(err,fleet.ErrFileCopyConflict):fail(c,409,"FLEET_FILE_DESTINATION_EXISTS")
		case errors.Is(err,fleet.ErrFileCopySize):fail(c,413,"FLEET_FILE_TOO_LARGE")
		default:fail(c,502,"FLEET_FILE_PREFLIGHT_FAILED")
		}
		return
	}
	if req.DryRun{ok(c,gin.H{"state":"ready","sourceNodeId":src.ID,"destinationNodeId":dst.ID,"fileName":preview.FileName,"size":preview.Size,"destinationExists":preview.DestinationExists});return}
	if req.Background{
		job,err:=a.Store.EnqueueFileJob(watch,actor(c),src,dst,req.SourcePath,req.DestinationDir,req.Overwrite,preview.Size)
		if err!=nil{result(c,nil,err);return}
		ok(c,gin.H{"state":job.State,"jobId":job.ID,"sourceOperationId":job.SourceOperationID,"destinationOperationId":job.DestinationOperationID,"fileName":preview.FileName,"size":preview.Size})
		return
	}
	outOp,err:=a.Store.BeginNativeOperation(c.Request.Context(),actor(c),src,"file","copy-out","");if err!=nil{result(c,nil,err);return}
	inOp,err:=a.Store.BeginNativeOperation(c.Request.Context(),actor(c),dst,"file","copy-in","");if err!=nil{finishOperation(a.Store,c,outOp.ID,"rejected");result(c,nil,err);return}
	ctx,cancel:=context.WithTimeout(watch,30*time.Minute)
	copied,copyErr:=fleet.RemoteFileCopyWithProgress(ctx,srcClient.Client,srcEndpoint,dstClient.Client,dstEndpoint,actor(c),req.SourcePath,req.DestinationDir,req.Overwrite,func(total,acknowledged int64)error{
		return a.Store.RecordFileProgress(ctx,outOp.ID,inOp.ID,total,acknowledged)
	})
	cancel()
	state:="confirmed";if copyErr!=nil{state="unknown"}
	finishCtx,finishCancel:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),3*time.Second)
	defer finishCancel()
	outErr:=a.Store.FinishOperation(finishCtx,outOp.ID,state)
	inErr:=a.Store.FinishOperation(finishCtx,inOp.ID,state)
	if outErr!=nil||inErr!=nil{copyErr=errors.New("file transfer audit unconfirmed")}
	if copyErr!=nil{c.JSON(http.StatusBadGateway,gin.H{"code":502,"message":"FLEET_FILE_TRANSFER_UNCONFIRMED","data":gin.H{"sourceOperationId":outOp.ID,"destinationOperationId":inOp.ID}});return}
	ok(c,gin.H{"state":"confirmed","sourceOperationId":outOp.ID,"destinationOperationId":inOp.ID,"fileName":copied.FileName,"size":copied.Size,"sha256":copied.SHA256})
}
func finishOperation(store *registry.Management,c *gin.Context,id,state string){ctx,cancel:=context.WithTimeout(context.WithoutCancel(c.Request.Context()),3*time.Second);defer cancel();_ = store.FinishOperation(ctx,id,state)}

func(a API)fileJob(c *gin.Context){job,err:=a.Store.FileJob(c.Request.Context(),c.Param("id"));result(c,job,err)}
func(a API)cancelFileJob(c *gin.Context){result(c,nil,a.Store.CancelFileJob(c.Request.Context(),c.Param("id")))}

func(a API)resumeFileJob(c *gin.Context){
	if !a.FileJobsEnabled{fail(c,503,"FLEET_FILE_WORKER_DISABLED");return}
	result(c,nil,a.Store.ResumeFileJob(c.Request.Context(),actor(c),c.Param("id")))
}
