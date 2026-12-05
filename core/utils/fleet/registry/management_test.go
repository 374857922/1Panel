package registry

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func TestManagementLifecycle(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateCredentials(db);err!=nil{t.Fatal(err)}
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s}
	ctx:=context.Background()
	actor:="admin"
	i,err:=m.Issue(ctx,actor,"edge","https://10.0.0.2:9443",10*time.Minute)
	if err!=nil{t.Fatal(err)}
	n,err:=m.Consume(ctx,actor,i.Token,csr)
	if err!=nil{t.Fatal(err)}
	if err:=m.UpdateMetadata(ctx,actor,n.ID,Metadata{DisplayName:"US A",Group:"America",Remark:"test"});err!=nil{t.Fatal(err)}
	list,err:=m.List(ctx,Search{Group:"America",State:Pending,Limit:10})
	if err!=nil||len(list)!=1||list[0].DisplayName!="US A"||len(list[0].CSR)!=0{t.Fatalf("list: %v %v",list,err)}
	searched,err:=m.List(ctx,Search{Query:"us a",Limit:10})
	if err!=nil||len(searched)!=1||searched[0].ID!=n.ID{t.Fatalf("search by display name: %v %v",searched,err)}
	groups,err:=m.Groups(ctx)
	if err!=nil||len(groups)!=1||groups[0]!="America"{t.Fatalf("groups: %v %v",groups,err)}
	if _,err:=m.List(ctx,Search{Query:strings.Repeat("x",129),Limit:10});!errors.Is(err,ErrInvalidInput){t.Fatalf("oversized query accepted: %v",err)}
	if _,err:=m.List(ctx,Search{Connectivity:"bogus",Limit:10});!errors.Is(err,ErrInvalidInput){t.Fatalf("invalid connectivity accepted: %v",err)}
	if err:=m.SetEnabled(ctx,actor,n.ID,true);!errors.Is(err,ErrStateConflict){t.Fatalf("pending enabled: %v",err)}
	if _,err:=m.GetApprovedByName(ctx,"edge");!errors.Is(err,ErrNotFound){t.Fatalf("pending node resolved: %v",err)}
	if err:=m.Approve(ctx,actor,n.ID,n.CSRFingerprint);err!=nil{t.Fatal(err)}
	unknown,err:=m.List(ctx,Search{Connectivity:"unknown",Limit:10})
	if err!=nil||len(unknown)!=1||unknown[0].Connectivity!="unknown"{t.Fatalf("unknown connectivity filter: %v %v",unknown,err)}
	summary,err:=m.Summary(ctx)
	if err!=nil||summary.Total!=1||summary.Approved!=1||summary.Unknown!=1{t.Fatalf("summary: %+v %v",summary,err)}
	resolved,err:=m.GetApprovedByName(ctx,"edge");if err!=nil||resolved.ID!=n.ID{t.Fatalf("approved node resolve: %v %v",resolved,err)}
	if _,err:=m.GetApprovedByName(ctx,"../edge");!errors.Is(err,ErrInvalidInput){t.Fatalf("invalid name accepted: %v",err)}
	if err:=m.CheckNativeProxyIdentity(ctx,"edge",NativeProxyTarget{ID:n.ID},"");err!=nil{t.Fatalf("initial legacy name: %v",err)}
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	ca,err:=fleet.NewCertificateAuthority(cp,s.now(),5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	if _,err:=m.IssueCertificate(ctx,actor,n.ID,cp,ca,24*time.Hour);err!=nil{t.Fatal(err)}
	cred,err:=m.GetCertificate(ctx,n.ID)
	if err!=nil{t.Fatal(err)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,cred.Fingerprint);err!=nil{t.Fatal(err)}
	if err:=m.SetEnabled(ctx,actor,n.ID,false);err!=nil{t.Fatal(err)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,cred.Fingerprint);err==nil{t.Fatal("disabled authorized")}
	if _,err:=m.GetCertificate(ctx,n.ID);!errors.Is(err,ErrNotFound){t.Fatalf("disabled certificate: %v",err)}
	if err:=m.DeleteRevoked(ctx,actor,n.ID);!errors.Is(err,ErrStateConflict){t.Fatalf("disabled deleted: %v",err)}
	if err:=m.SetEnabled(ctx,actor,n.ID,true);err!=nil{t.Fatal(err)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,cred.Fingerprint);err!=nil{t.Fatal(err)}
	if err:=m.SetEnabled(ctx,actor,n.ID,false);err!=nil{t.Fatal(err)}
	if err:=m.Revoke(ctx,actor,n.ID);err!=nil{t.Fatal(err)}
	if err:=m.SetEnabled(ctx,actor,n.ID,true);!errors.Is(err,ErrStateConflict){t.Fatalf("revoked reenabled: %v",err)}
	if err:=m.DeleteRevoked(ctx,actor,n.ID);err!=nil{t.Fatal(err)}
	if _,err:=m.Get(ctx,n.ID);!errors.Is(err,ErrNotFound){t.Fatalf("deleted found: %v",err)}
	if err:=s.AuthorizeAgentPeer(ctx,n.ID,cred.Fingerprint);err==nil{t.Fatal("deleted authorized")}
	inv,err:=m.ListInvitations(ctx,"",10)
	if err!=nil||len(inv)!=1||inv[0].TokenHash!=""||inv[0].ConsumedAt==nil{t.Fatalf("invitation history: %v %v",inv,err)}
	i2,err:=m.Issue(ctx,actor,"edge","https://10.0.0.2:9443",10*time.Minute)
	if err!=nil{t.Fatal(err)}
	n2,err:=m.Consume(ctx,actor,i2.Token,csr)
	if err!=nil||n2.ID==n.ID{t.Fatalf("replacement: %v %v",n2,err)}
	// A replacement may reuse the name, never the old request identity.
	target:=NativeProxyTarget{ID:n2.ID}
	for _,expected:=range []string{"",n.ID,"invalid"} {
		if err:=m.CheckNativeProxyIdentity(ctx,"edge",target,expected);err==nil{t.Fatalf("stale identity accepted: %q",expected)}
	}
	if err:=m.CheckNativeProxyIdentity(ctx,"edge",target,n2.ID);err!=nil{t.Fatal(err)}
	events,err:=m.Audit(ctx,0,100)
	if err!=nil||len(events)!=12{t.Fatalf("audit count %d: %v",len(events),err)}
	b,_:=json.Marshal(events)
	if strings.Contains(string(b),i.Token)||strings.Contains(string(b),n.CSRFingerprint){t.Fatal("audit leaked secret or CSR fingerprint")}
}

func TestAuditFailureRollsBack(t *testing.T){
	s,db,_:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s}
	if err:=db.Exec("DROP TABLE fleet_audit_events").Error;err!=nil{t.Fatal(err)}
	if i,err:=m.Issue(context.Background(),"admin","edge","https://10.0.0.2:9443",10*time.Minute);err==nil||i.Token!=""{t.Fatal("unaudited issuance succeeded")}
	var count int64
	if err:=db.Model(&Invitation{}).Count(&count).Error;err!=nil||count!=0{t.Fatalf("rollback count %d: %v",count,err)}
}
