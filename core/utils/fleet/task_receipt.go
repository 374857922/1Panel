package fleet

import (
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "time"
)

const TaskReceiptPath="/fleet/v1/tasks/docker"
var ErrTaskReceiptUnavailable=errors.New("Fleet task receipt unavailable")

type DockerTaskIntent struct{
 ID string `json:"id"`
 Action ContainerAction `json:"action"`
}
func(t DockerTaskIntent)Valid()bool{return isFleetUUID(t.ID)&&t.Action.Valid()}

type DockerTaskReceipt struct{
 Intent DockerTaskIntent `json:"intent"`
 ControlPlaneID string `json:"controlPlaneId"`
 NodeID string `json:"nodeId"`
 State string `json:"state"`
 StartedAt time.Time `json:"startedAt"`
 FinishedAt *time.Time `json:"finishedAt,omitempty"`
}
func(r DockerTaskReceipt)Valid()bool{
 if !r.Intent.Valid()||!isFleetUUID(r.ControlPlaneID)||!isFleetUUID(r.NodeID)||r.StartedAt.IsZero(){return false}
 switch r.State{
 case "started":return r.FinishedAt==nil
 case "confirmed","unknown":return r.FinishedAt!=nil&&!r.FinishedAt.Before(r.StartedAt)
 default:return false
 }
}
func CheckDockerTaskReceipts(ctx context.Context,c *http.Client,ep AgentEndpoint)error{
 if c==nil||ep.URL()==""{return ErrTaskReceiptUnavailable}
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,ep.URL()+TaskReceiptPath,nil);if e!=nil{return e}
 resp,e:=c.Do(req);if e!=nil{return e};defer resp.Body.Close()
 if resp.StatusCode!=204{return ErrTaskReceiptUnavailable};return nil
}
func SubmitDockerTask(ctx context.Context,c *http.Client,ep AgentEndpoint,cp,node string,t DockerTaskIntent)(DockerTaskReceipt,error){
 return remoteDockerTask(ctx,c,ep,cp,node,t,http.MethodPost)
}
func QueryDockerTask(ctx context.Context,c *http.Client,ep AgentEndpoint,cp,node string,t DockerTaskIntent)(DockerTaskReceipt,error){
 return remoteDockerTask(ctx,c,ep,cp,node,t,http.MethodGet)
}
func remoteDockerTask(ctx context.Context,c *http.Client,ep AgentEndpoint,cp,node string,t DockerTaskIntent,method string)(DockerTaskReceipt,error){
 var out DockerTaskReceipt
 if c==nil||ep.URL()==""||!t.Valid()||!isFleetUUID(cp)||!isFleetUUID(node){return out,ErrTaskReceiptUnavailable}
 path:=TaskReceiptPath
 var body []byte
 if method==http.MethodGet{path+="/"+t.ID}else{var e error;body,e=json.Marshal(t);if e!=nil{return out,e}}
 req,e:=http.NewRequestWithContext(ctx,method,ep.URL()+path,bytes.NewReader(body));if e!=nil{return out,e}
 if method==http.MethodPost{req.Header.Set("Content-Type","application/json")}
 resp,e:=c.Do(req);if e!=nil{return out,e};defer resp.Body.Close()
 if resp.StatusCode!=200||decodeBounded(resp.Body,4096,&out)!=nil||!out.Valid()||out.Intent!=t||out.ControlPlaneID!=cp||out.NodeID!=node{return DockerTaskReceipt{},ErrTaskReceiptUnavailable}
 return out,nil
}
