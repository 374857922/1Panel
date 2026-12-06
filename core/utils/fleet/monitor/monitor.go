package monitor

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

var ErrUnconfigured=errors.New("Fleet monitoring credentials unavailable")

type Monitor struct {
	Store *registry.Management
	LoadCA func()(string,*fleet.CertificateAuthority,error)
	LoadClient func(string,string,[]byte)([]byte,[]byte,error)
	// Read-only loader: never issue client credentials for a disabled/revoked node.
	LoadRevocationClient func(string,string,[]byte)([]byte,[]byte,error)
	OnHealthEvent func(string,string,time.Time)
}

// Probe uses only the registered private endpoint, certificate pin and
// live authorization. No caller-supplied URL or privileged route is used.
func (m Monitor) Probe(ctx context.Context,n registry.Node)(registry.HealthStatus,error){
	if n.State!=registry.Approved{return registry.HealthStatus{},registry.ErrStateConflict}
	return m.probe(ctx,n,m.fetch,7*time.Second)
}

func(m Monitor)probe(ctx context.Context,n registry.Node,fetch func(context.Context,registry.Node)(fleet.Health,error),timeout time.Duration)(registry.HealthStatus,error){
	start:=time.Now().UTC()
	pctx,cancel:=context.WithTimeout(ctx,timeout)
	h,err:=fetch(pctx,n)
	if pctx.Err()!=nil{err=pctx.Err()}
	cancel()
	// A child deadline is an unreachable observation, not a reason to
	// discard it. Parent cancellation (shutdown/client disconnect) is.
	if ctx.Err()!=nil{return registry.HealthStatus{},ctx.Err()}
	state:="online"
	var sample *fleet.Health
	if err==nil{sample=&h}else if errors.Is(err,ErrUnconfigured){state="unconfigured"}else{state="unreachable"}
	event,e:=m.Store.RecordProbeTransition(ctx,n,start,state,sample,time.Since(start).Milliseconds());if e!=nil{return registry.HealthStatus{},e}
	if event!=""&&m.OnHealthEvent!=nil{m.OnHealthEvent(n.ID,event,start)}
	v,e:=m.Store.Health(ctx,n.ID)
	if e!=nil{return v,e}
	return v,err
}

func(m Monitor)fetch(ctx context.Context,n registry.Node)(fleet.Health,error){
	if m.LoadCA==nil||m.LoadClient==nil{return fleet.Health{},ErrUnconfigured}
	cp,ca,err:=m.LoadCA()
	if err!=nil||ca==nil{return fleet.Health{},ErrUnconfigured}
	cred,err:=m.Store.GetCertificate(ctx,n.ID)
	if err!=nil{return fleet.Health{},ErrUnconfigured}
	endpoint,err:=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||endpoint.URL()!=n.Endpoint||fleet.VerifyAgentCertificate(cred.Certificate,ca.CertificatePEM(),cp,n.ID,endpoint.Address(),time.Now())!=nil{return fleet.Health{},ErrUnconfigured}
	if err=m.Store.AuthorizeAgentPeer(ctx,n.ID,cred.Fingerprint);err!=nil{return fleet.Health{},ErrUnconfigured}
	cert,key,err:=m.LoadClient(cp,n.ID,ca.CertificatePEM())
	if err!=nil{return fleet.Health{},ErrUnconfigured}
	client,err:=fleet.NewCoreHTTPClient(ca.CertificatePEM(),cert,key,cp,n.ID,endpoint,m.Store.AuthorizeAgentPeer)
	if err!=nil{return fleet.Health{},ErrUnconfigured}
	defer client.CloseIdleConnections()
	return fleet.ProbeHealth(ctx,client,endpoint,n.ID)
}

// Sweep pages approved nodes and runs at most four simultaneous probes.
// No overlap between scheduled sweeps. Per-node failure is isolated.
func(m Monitor)Sweep(ctx context.Context)error{
	after:=""
	for{
		nodes,err:=m.Store.List(ctx,registry.Search{After:after,State:registry.Approved,Limit:100})
		if err!=nil{return err}
		if len(nodes)==0{return nil}
		jobs:=make(chan registry.Node)
		var wg sync.WaitGroup
		for range 4{
			wg.Add(1)
			go func(){defer wg.Done();for n:=range jobs{
				if ctx.Err()!=nil{return}
				pctx,cancel:=context.WithTimeout(ctx,15*time.Second)
				_,_=m.Probe(pctx,n)
				cancel()
			}}()
		}
		for _,n:=range nodes{
			select{case jobs<-n:case <-ctx.Done():close(jobs);wg.Wait();return ctx.Err()}
		}
		close(jobs);wg.Wait()
		after=nodes[len(nodes)-1].ID
		if len(nodes)<100{return ctx.Err()}
	}
}
func(m Monitor)Run(ctx context.Context,interval time.Duration,report func(error)){
	if interval<30*time.Second{return}
	for{
		if ctx.Err()!=nil{return}
		if err:=m.Sweep(ctx);err!=nil&&ctx.Err()==nil&&report!=nil{report(err)}
		timer:=time.NewTimer(interval)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
	}
}
