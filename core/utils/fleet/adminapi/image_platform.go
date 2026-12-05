package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type localImagePlatform struct{
	Image string `json:"image"`
	State string `json:"state"`
	OS string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
	Variant string `json:"variant,omitempty"`
	ID string `json:"id,omitempty"`
}
type localPlatformReport struct{
	EngineOS string `json:"engineOS"`
	EngineArch string `json:"engineArch"`
	Images []localImagePlatform `json:"images"`
}
type nodePlatformReport struct{
	NodeID string `json:"nodeId"`
	State string `json:"state"`
	Code string `json:"code,omitempty"`
	Report *localPlatformReport `json:"report,omitempty"`
}
func validLocalPlatformReport(report localPlatformReport,images []string)bool{
	if len(report.Images)!=len(images)||len(report.EngineArch)>32||len(report.EngineOS)>32{return false}
	for i,row:=range report.Images{
		if row.Image!=images[i]||len(row.OS)>32||len(row.Arch)>32||len(row.Variant)>32||len(row.ID)>128{return false}
		switch row.State{case "match","mismatch","not_local","unknown","variant_unverified":default:return false}
	}
	return true
}

func(a API) imagePlatformCheck(c *gin.Context){
	var req struct{Targets []string `json:"targets"`;Images []string `json:"images"`}
	if !read(c,&req){return}
	if len(req.Targets)==0||len(req.Targets)>registry.MaxBatchNodes||len(req.Images)==0||len(req.Images)>32{fail(c,400,"FLEET_INVALID_INPUT");return}
	seen:=map[string]bool{}
	for _,id:=range req.Targets{parsed,e:=uuid.Parse(id);if e!=nil||parsed==uuid.Nil||parsed.String()!=id||seen[id]{fail(c,400,"FLEET_INVALID_INPUT");return};seen[id]=true}
	seen=map[string]bool{}
	for _,name:=range req.Images{if name==""||len(name)>255||strings.ContainsAny(name," \t\r\n")||seen[name]{fail(c,400,"FLEET_INVALID_INPUT");return};seen[name]=true}
	body,_:=json.Marshal(map[string][]string{"images":req.Images})
	out:=make([]nodePlatformReport,len(req.Targets));var wg sync.WaitGroup;sem:=make(chan struct{},4)
	ctx,who:=c.Request.Context(),actor(c)
	for i,id:=range req.Targets{wg.Add(1);go func(i int,id string){
		defer wg.Done()
		row:=nodePlatformReport{NodeID:id,State:"unavailable",Code:"NODE_UNAVAILABLE"}
		defer func(){out[i]=row}()
		select{case sem<-struct{}{}:case <-ctx.Done():row.Code="REQUEST_CANCELLED";return};defer func(){<-sem}()
		n,_,err:=a.eligibleNode(ctx,id,"panel-proxy");if err!=nil{return}
		q,cancel:=context.WithTimeout(ctx,25*time.Second);defer cancel()
		client,endpoint,err:=a.clientForNode(q,n);if err!=nil{row.Code="FLEET_CLIENT_UNAVAILABLE";return};defer client.CloseIdleConnections()
		watch,stop:=client.watch(q);defer stop()
		var report localPlatformReport
		err=nativeJSON(watch,client.Client,endpoint,who,http.MethodPost,"/api/v2/containers/image/platform/check",body,&report)
		if err!=nil||!validLocalPlatformReport(report,req.Images){row.Code="IMAGE_PLATFORM_CHECK_UNAVAILABLE";return}
		row.State="checked";row.Code="";row.Report=&report
	}(i,id)}
	wg.Wait();ok(c,out)
}
