package monitor

import (
	"context"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

// RefreshAuthorizationLease binds a short grant to the actual current Core
// client certificate. Approval and Agent pin are checked again before signing
// and sending; disabling/revoking a node stops further grants.
func(m Monitor) RefreshAuthorizationLease(ctx context.Context,n registry.Node)error{
	if n.State!=registry.Approved{return registry.ErrStateConflict}
	if m.Store==nil||m.LoadCA==nil||m.LoadClient==nil{return ErrUnconfigured}
	cp,ca,err:=m.LoadCA()
	if err!=nil||ca==nil{return ErrUnconfigured}
	cred,err:=m.Store.GetCertificate(ctx,n.ID)
	if err!=nil{return err}
	ep,err:=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||ep.URL()!=n.Endpoint{return fleet.ErrInvalidAgentEndpoint}
	roots:=ca.CertificatePEM()
	if err=fleet.VerifyAgentCertificate(cred.Certificate,roots,cp,n.ID,ep.Address(),time.Now());err!=nil{return err}
	fp,err:=fleet.CertificateFingerprint(cred.Certificate)
	if err!=nil||fp!=cred.Fingerprint{return fleet.ErrPeerDenied}
	check:=func(ctx context.Context,id,fp string)error{
		if id!=n.ID||fp!=cred.Fingerprint{return fleet.ErrPeerDenied}
		return m.Store.AuthorizeAgentPeer(ctx,id,fp)
	}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	cert,key,err:=m.LoadClient(cp,n.ID,roots)
	if err!=nil{return err}
	client,err:=fleet.NewCoreHTTPClient(roots,cert,key,cp,n.ID,ep,check)
	if err!=nil{return err}
	defer client.CloseIdleConnections()
	challenge,err:=fleet.FetchAuthorizationLeaseChallenge(ctx,client,ep)
	if err!=nil{return err}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	signed,err:=ca.IssueAuthorizationLease(cp,n.ID,challenge,cert,time.Now())
	if err!=nil{return err}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	return fleet.SendAuthorizationLease(ctx,client,ep,signed)
}

// PushAuthorizationDenial is a best-effort fast path. It cannot issue a
// new client key for a revoked node and never calls a normal management API.
// Loss of connectivity is handled by the original lease deadline.
func(m Monitor) PushAuthorizationDenial(ctx context.Context,n registry.Node)error{
	if n.State!=registry.Disabled&&n.State!=registry.Revoked{return registry.ErrStateConflict}
	if m.Store==nil||m.LoadCA==nil||m.LoadRevocationClient==nil{return ErrUnconfigured}
	cp,ca,err:=m.LoadCA()
	if err!=nil||ca==nil{return ErrUnconfigured}
	cred,err:=m.Store.DenialCredential(ctx,n.ID)
	if err!=nil{return err}
	ep,err:=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||ep.URL()!=n.Endpoint{return fleet.ErrInvalidAgentEndpoint}
	roots:=ca.CertificatePEM()
	if err=fleet.VerifyAgentCertificate(cred.Certificate,roots,cp,n.ID,ep.Address(),time.Now());err!=nil{return err}
	fp,err:=fleet.CertificateFingerprint(cred.Certificate)
	if err!=nil||fp!=cred.Fingerprint{return fleet.ErrPeerDenied}
	check:=func(ctx context.Context,id,fp string)error{
		if id!=n.ID||fp!=cred.Fingerprint{return fleet.ErrPeerDenied}
		return m.Store.AuthorizeDenialPeer(ctx,id,fp)
	}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	cert,key,err:=m.LoadRevocationClient(cp,n.ID,roots)
	if err!=nil{return err}
	client,err:=fleet.NewCoreHTTPClient(roots,cert,key,cp,n.ID,ep,check)
	if err!=nil{return err}
	defer client.CloseIdleConnections()
	challenge,err:=fleet.FetchAuthorizationLeaseChallenge(ctx,client,ep)
	if err!=nil{return err}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	signed,err:=ca.IssueAuthorizationDenial(cp,n.ID,challenge,cert,time.Now())
	if err!=nil{return err}
	if err=check(ctx,n.ID,fp);err!=nil{return err}
	return fleet.SendAuthorizationLease(ctx,client,ep,signed)
}

// SweepAuthorizationLeases isolates unreachable nodes with eight workers and
// short per-node deadlines. Operators must size sweeps below the five-minute
// TTL. There is no overlapping sweep or retry of a stale signed grant.
func(m Monitor) SweepAuthorizationLeases(ctx context.Context,report func(string,error))error{
	if m.Store==nil{return ErrUnconfigured}
	// Prioritize fresh grants; denial is best effort and expiry is the backstop.
	for _,state:=range []string{registry.Approved,registry.Disabled,registry.Revoked}{
		if state!=registry.Approved&&m.LoadRevocationClient==nil{continue}
		if err:=m.sweepLeaseState(ctx,state,report);err!=nil{return err}
	}
	return nil
}

func(m Monitor) sweepLeaseState(ctx context.Context,state string,report func(string,error))error{
	after:=""
	for ctx.Err()==nil{
		nodes,err:=m.Store.List(ctx,registry.Search{After:after,State:state,Limit:100})
		if err!=nil{return err}
		if len(nodes)==0{return nil}
		jobs:=make(chan registry.Node)
		var wg sync.WaitGroup
		for range 8{
			wg.Add(1)
			go func(){
				defer wg.Done()
				for n:=range jobs{
					if ctx.Err()!=nil{return}
					pctx,cancel:=context.WithTimeout(ctx,12*time.Second)
					var err error
					if state==registry.Approved{err=m.RefreshAuthorizationLease(pctx,n)}else{err=m.PushAuthorizationDenial(pctx,n)}
					cancel()
					if err!=nil&&ctx.Err()==nil&&report!=nil{report(n.ID,err)}
				}
			}()
		}
		for _,n:=range nodes{
			// Old disabled/revoked nodes cannot retain a live grant. Avoid
			// repeatedly dialing decommissioned nodes forever.
			if state!=registry.Approved&&time.Since(n.UpdatedAt)>2*fleet.AuthorizationLeaseTTL{continue}
			select{case jobs<-n:case <-ctx.Done():close(jobs);wg.Wait();return ctx.Err()}
		}
		close(jobs)
		wg.Wait()
		after=nodes[len(nodes)-1].ID
		if len(nodes)<100{return ctx.Err()}
	}
	return ctx.Err()
}

func(m Monitor) RunAuthorizationLeases(ctx context.Context,report func(string,error)){
	for ctx.Err()==nil{
		if err:=m.SweepAuthorizationLeases(ctx,report);err!=nil&&ctx.Err()==nil&&report!=nil{report("",err)}
		timer:=time.NewTimer(30*time.Second)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
	}
}
