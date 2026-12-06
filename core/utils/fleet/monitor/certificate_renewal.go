package monitor

import (
	"context"
	"errors"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

const autoRenewActor="fleet-auto-renew"
const autoRenewBefore=30*24*time.Hour

// RenewAgentCertificate only operates on due, approved nodes. It reconciles
// an existing candidate before any new writes. A candidate never authorizes
// ordinary native proxy requests.
func(m Monitor) RenewAgentCertificate(ctx context.Context,n registry.Node)error{
	if n.State!=registry.Approved{return registry.ErrStateConflict}
	if m.Store==nil||m.LoadCA==nil||m.LoadClient==nil{return ErrUnconfigured}
	old,err:=m.Store.GetCertificate(ctx,n.ID)
	if errors.Is(err,registry.ErrNotFound){return nil}
	if err!=nil{return err}
	if old.NotAfter.After(time.Now().Add(autoRenewBefore)){return nil}
	cp,ca,err:=m.LoadCA()
	if err!=nil||ca==nil{return ErrUnconfigured}
	ep,err:=fleet.ParseAgentEndpoint(n.Endpoint)
	if err!=nil||ep.URL()!=n.Endpoint{return fleet.ErrInvalidAgentEndpoint}
	roots:=ca.CertificatePEM()
	cert,key,err:=m.LoadClient(cp,n.ID,roots)
	if err!=nil{return err}
	prove:=func(v registry.StagedAgentRotation)error{
		if v.PreviousFingerprint!=old.Fingerprint{return registry.ErrStateConflict}
		if err:=m.Store.AuthorizeStagedAgentProbe(ctx,n.ID,v.Fingerprint);err!=nil{return err}
		// Only the staged leaf is authorized on this fresh read-only client.
		probe,e:=fleet.NewCoreHTTPClient(roots,cert,key,cp,n.ID,ep,m.Store.AuthorizeStagedAgentProbe)
		if e!=nil{return e}
		defer probe.CloseIdleConnections()
		if _,e=fleet.ProbeHealth(ctx,probe,ep,n.ID);e!=nil{return e}
		return m.Store.CommitAgentRotation(ctx,autoRenewActor,n.ID,v.PreviousFingerprint,v.Fingerprint)
	}
	staged,err:=m.Store.GetStagedAgentRotation(ctx,n.ID)
	hasStage:=err==nil
	if err!=nil&&!errors.Is(err,registry.ErrNotFound){return err}
	if hasStage {
		// A previous response may have been lost after the Agent persisted
		// the new leaf. Prove the actual active candidate before retrying.
		if err=prove(staged);err==nil{return nil}
		if ctx.Err()!=nil{return ctx.Err()}
		if staged.PreviousFingerprint!=old.Fingerprint{return registry.ErrStateConflict}
	}
	// An expired old leaf cannot be used to deliver new material. Explicit
	// offline/manual recovery remains available. Never bypass TLS validity.
	if err=m.Store.AuthorizeAgentPeer(ctx,n.ID,old.Fingerprint);err!=nil{return err}
	if err=fleet.VerifyAgentCertificate(old.Certificate,roots,cp,n.ID,ep.Address(),time.Now());err!=nil{return err}
	active,err:=fleet.NewCoreHTTPClient(roots,cert,key,cp,n.ID,ep,func(c context.Context,id,fp string)error{
		if fp!=old.Fingerprint{return fleet.ErrPeerDenied}
		return m.Store.AuthorizeAgentPeer(c,id,fp)
	})
	if err!=nil{return err}
	defer active.CloseIdleConnections()
	// Legacy or opt-out nodes are not sent a new certificate or staged just
	// because they are nearing expiry.
	if err=fleet.CheckAgentLeafRenewal(ctx,active,ep);err!=nil{return err}
	if !hasStage{
		staged,err=m.Store.StageAgentRotation(ctx,autoRenewActor,n.ID,cp,ca,90*24*time.Hour,old.Fingerprint)
		if err!=nil{return err}
	}
	if err=m.Store.AuthorizeStagedAgentProbe(ctx,n.ID,staged.Fingerprint);err!=nil{return err}
	// A write failure may be an unknown outcome. Always reconcile the actual
	// certificate on a fresh connection; never commit on the POST response.
	_ = fleet.RemoteRenewAgentLeaf(ctx,active,ep,fleet.AgentLeafRenewal{PreviousFingerprint:old.Fingerprint,Certificate:string(staged.Certificate)})
	if ctx.Err()!=nil{return ctx.Err()}
	return prove(staged)
}

// RunCertificateRenewal is opt-in on Core. Bound each node attempt and sweep
// sequentially; one offline node cannot block others indefinitely.
func(m Monitor)RunCertificateRenewal(ctx context.Context,report func(string,error)){
	for ctx.Err()==nil{
		after:=""
		for ctx.Err()==nil{
			nodes,err:=m.Store.List(ctx,registry.Search{After:after,State:registry.Approved,Limit:100})
			if err!=nil{if report!=nil{report("",err)};break}
			for _,n:=range nodes{
				if ctx.Err()!=nil{return}
				nodeCtx,cancel:=context.WithTimeout(ctx,60*time.Second)
				err=m.RenewAgentCertificate(nodeCtx,n)
				cancel()
				if err!=nil&&ctx.Err()==nil&&report!=nil{report(n.ID,err)}
			}
			if len(nodes)<100{break}
			after=nodes[len(nodes)-1].ID
		}
		timer:=time.NewTimer(5*time.Minute)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:}
	}
}
