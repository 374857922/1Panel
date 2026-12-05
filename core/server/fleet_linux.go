//go:build linux && !xpack && !enterprise

package server

import (
	"context"
	"os"
	"time"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/monitor"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/adminapi"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/1Panel-dev/1Panel/core/utils/xpack/helper"
)

func startFleetMonitor(ctx context.Context){
	if global.CONF.Base.IsDemo||global.DB==nil||os.Getenv("1PANEL_FLEET_MONITOR")!="true"{return}
	dir,cp:=os.Getenv("1PANEL_FLEET_CA_DIR"),os.Getenv("1PANEL_FLEET_CONTROL_PLANE_ID")
	if _,err:=fleet.LoadStoredCA(dir,cp,time.Now());err!=nil{
		global.LOG.Warnf("Fleet monitor not started: CA unavailable")
		return
	}
	m:=monitor.Monitor{Store:registry.NewManagement(global.DB),OnHealthEvent:helper.ReportFleetHealth,
		LoadCA:func()(string,*fleet.CertificateAuthority,error){ca,e:=fleet.LoadStoredCA(dir,cp,time.Now());return cp,ca,e},
		LoadClient:func(cp,id string,roots []byte)([]byte,[]byte,error){
			ca,e:=fleet.LoadStoredCA(dir,cp,time.Now())
			if e!=nil{return nil,nil,e}
			if _,e=fleet.PrepareCoreClient(dir,cp,id,ca,time.Now().UTC().Truncate(time.Second));e!=nil{return nil,nil,e}
			return fleet.LoadCoreClient(dir,cp,id,roots,time.Now())
		},
	}
	go m.Run(ctx,30*time.Second,func(error){global.LOG.Warnf("Fleet monitoring sweep failed")})
	a:=adminapi.API{Store:m.Store,LoadCA:m.LoadCA,LoadClient:m.LoadClient}
	go a.RunNativeReconciler(ctx,func(error){global.LOG.Warnf("Fleet native task reconciliation failed")})
	go a.RunFileWorker(ctx,func(error){global.LOG.Warnf("Fleet file job worker failed")})
}
