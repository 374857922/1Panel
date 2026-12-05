package v2

import (
	"context"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/agent/app/api/v2/helper"
	"github.com/1Panel-dev/1Panel/agent/utils/docker"
	"github.com/distribution/reference"
	"github.com/docker/docker/errdefs"
	"github.com/gin-gonic/gin"
)

type fleetImagePlatform struct{
	Image string `json:"image"`
	State string `json:"state"`
	OS string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
	Variant string `json:"variant,omitempty"`
	ID string `json:"id,omitempty"`
}

func canonicalDockerArch(v string)string{
	switch v{case "x86_64","amd64":return "amd64";case "aarch64","arm64":return "arm64";default:return v}
}
func localPlatformMatch(os,arch,variant,hostOS,hostArch string)string{
	if os==""||arch==""||hostOS==""||hostArch==""{return "unknown"}
	if os!=hostOS||canonicalDockerArch(arch)!=canonicalDockerArch(hostArch){return "mismatch"}
	// v8 is the normal ARM64 baseline; other variants may require a
	// different CPU feature level. Do not advertise compatibility.
	if variant!=""&&(canonicalDockerArch(arch)!="arm64"||variant!="v8"){return "variant_unverified"}
	return "match"
}

// FleetImagePlatform is an offline, read-only check of the configured Docker
// engine. It never pulls images, accesses a user-supplied URL or returns the
// image configuration/env/labels. Missing images are UNKNOWN, not incompatible.
func(b *BaseApi) FleetImagePlatform(c *gin.Context){
	c.Request.Body=http.MaxBytesReader(c.Writer,c.Request.Body,16<<10)
	var req struct{Images []string `json:"images"`}
	if err:=c.ShouldBindJSON(&req);err!=nil||len(req.Images)==0||len(req.Images)>32{c.JSON(400,gin.H{"code":400,"message":"invalid image list"});return}
	seen:=map[string]bool{}
	for _,name:=range req.Images{
		if len(name)==0||len(name)>255||seen[name]{c.JSON(400,gin.H{"code":400,"message":"invalid image reference"});return}
		if _,err:=reference.ParseNormalizedNamed(name);err!=nil{c.JSON(400,gin.H{"code":400,"message":"invalid image reference"});return}
		seen[name]=true
	}
	ctx,cancel:=context.WithTimeout(c.Request.Context(),20*time.Second);defer cancel()
	client,err:=docker.NewDockerClientWithContext(ctx)
	if err!=nil{helper.InternalServer(c,err);return};defer client.Close()
	info,err:=client.Info(ctx)
	if err!=nil{helper.InternalServer(c,err);return}
	out:=make([]fleetImagePlatform,0,len(req.Images))
	for _,name:=range req.Images{
		row:=fleetImagePlatform{Image:name,State:"unknown"}
		if ctx.Err()==nil{
			image,err:=client.ImageInspect(ctx,name)
			if errdefs.IsNotFound(err){row.State="not_local"}else if err==nil{
				row.OS,row.Arch,row.Variant,row.ID=image.Os,canonicalDockerArch(image.Architecture),image.Variant,image.ID
				row.State=localPlatformMatch(row.OS,row.Arch,row.Variant,info.OSType,info.Architecture)
			}
		}
		out=append(out,row)
	}
	helper.SuccessWithData(c,gin.H{"engineOS":info.OSType,"engineArch":canonicalDockerArch(info.Architecture),"images":out})
}
