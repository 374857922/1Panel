//go:build linux && !xpack && !enterprise

package server

import (
	"context"
	"net/http"
	"time"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/monitor"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/adminapi"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/1Panel-dev/1Panel/core/utils/xpack/helper"
)

func startFleetMonitor(ctx context.Context){
	if global.CONF.Base.IsDemo||global.DB==nil||fleet.Env("MONITOR")!="true"{return}
	dir,cp:=fleet.Env("CA_DIR"),fleet.Env("CONTROL_PLANE_ID")
	if _,err:=fleet.LoadStoredCA(dir,cp,time.Now());err!=nil{
		global.LOG.Warnf("Fleet monitor not started: CA unavailable")
		return
	}
	m:=monitor.Monitor{Store:registry.NewManagement(global.DB),OnHealthEvent:helper.ReportFleetHealth,
		LoadCA:func()(string,*fleet.CertificateAuthority,error){ca,e:=fleet.LoadStoredCA(dir,cp,time.Now());return cp,ca,e},
		LoadRevocationClient:func(cp,id string,roots []byte)([]byte,[]byte,error){
			return fleet.LoadCoreClient(dir,cp,id,roots,time.Now())
		},
		LoadClient:func(cp,id string,roots []byte)([]byte,[]byte,error){
			ca,e:=fleet.LoadStoredCA(dir,cp,time.Now())
			if e!=nil{return nil,nil,e}
			if _,e=fleet.PrepareCoreClient(dir,cp,id,ca,time.Now().UTC().Truncate(time.Second));e!=nil{return nil,nil,e}
			return fleet.LoadCoreClient(dir,cp,id,roots,time.Now())
		},
	}
	go m.Run(ctx,30*time.Second,func(error){global.LOG.Warnf("Fleet monitoring sweep failed")})
	if fleet.Env("AUTHORIZATION_LEASES")=="true"{
		go m.RunAuthorizationLeases(ctx,func(id string,_ error){global.LOG.Warnf("Fleet authorization lease not confirmed for node %s",id)})
	}
	if fleet.Env("AUTO_RENEW")=="true"{
		go m.RunCertificateRenewal(ctx,func(id string,_ error){global.LOG.Warnf("Fleet certificate renewal not confirmed for node %s",id)})
	}
	a:=adminapi.API{Store:m.Store,LoadCA:m.LoadCA,LoadClient:m.LoadClient}
	if fleet.Env("TASK_SCHEDULER")=="true"{
		go a.RunTaskScheduler(ctx,func(error){global.LOG.Warnf("Fleet scheduler attempt not confirmed")})
		go a.RunScheduledReconciler(ctx,func(error){global.LOG.Warnf("Fleet scheduler receipt reconciliation failed")})
	}
	go a.RunNativeReconciler(ctx,func(error){global.LOG.Warnf("Fleet native task reconciliation failed")})
	go a.RunFileWorker(ctx, func(err error) { global.LOG.Warnf("Fleet file job worker failed: %v", err) })
}

func wrapFleetNativeMaintenance(h http.Handler)http.Handler{return adminapi.WrapNativeCoreMaintenance(h)}
