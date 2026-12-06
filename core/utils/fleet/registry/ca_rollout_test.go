package registry

import (
 "context"
 "errors"
 "testing"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "gorm.io/gorm"
)

func TestCARolloutJournal(t *testing.T){
 s,db,csr:=setup(t)
 for _,migrate:=range []func(*gorm.DB)error{MigrateManagement,MigrateCredentials,MigrateCARollouts}{if e:=migrate(db);e!=nil{t.Fatal(e)}}
 m:=&Management{store:s}
 ctx:=context.Background()
 now:=s.now().UTC()
 cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
 old,e:=fleet.NewCertificateAuthority(cp,now.Add(-24*time.Hour),365*24*time.Hour);if e!=nil{t.Fatal(e)}
 next,e:=fleet.NewCertificateAuthority(cp,now,5*365*24*time.Hour);if e!=nil{t.Fatal(e)}
 manifest,e:=fleet.PrepareCATransition(old,next,cp,now,7*24*time.Hour);if e!=nil{t.Fatal(e)}
 i,e:=m.Issue(ctx,"admin","edge","https://10.0.0.2:9443",time.Minute);if e!=nil{t.Fatal(e)}
 n,e:=m.Consume(ctx,"admin",i.Token,csr);if e!=nil{t.Fatal(e)}
 if e=m.Approve(ctx,"admin",n.ID,n.CSRFingerprint);e!=nil{t.Fatal(e)}
 if _,e=m.IssueCertificate(ctx,"admin",n.ID,cp,old,90*24*time.Hour);e!=nil{t.Fatal(e)}
 prior,e:=m.GetCertificate(ctx,n.ID);if e!=nil{t.Fatal(e)}
 p,e:=m.BeginCARollout(ctx,"admin",cp,manifest.OldFingerprint,manifest.NewFingerprint,manifest);if e!=nil{t.Fatal(e)}
 if _,e=m.BeginCARollout(ctx,"admin",cp,manifest.OldFingerprint,manifest.NewFingerprint,manifest);!errors.Is(e,ErrStateConflict){t.Fatal("concurrent rollout allowed",e)}
 if _,e=m.StageCARolloutNode(ctx,"admin",p.ID,n.ID,old);!errors.Is(e,ErrStateConflict){t.Fatal("wrong root accepted",e)}
 candidate,e:=m.StageCARolloutNode(ctx,"admin",p.ID,n.ID,next);if e!=nil{t.Fatal(e)}
 m=NewManagement(db)
 m.store.now=s.now
 again,e:=m.StageCARolloutNode(ctx,"admin",p.ID,n.ID,next);if e!=nil||again.CandidateFingerprint!=candidate.CandidateFingerprint{t.Fatal("lost staged certificate",e)}
 if e=m.AuthorizeAgentPeer(ctx,n.ID,candidate.CandidateFingerprint);e==nil{t.Fatal("candidate accepted by management")}
 if e=m.AuthorizeAgentPeer(ctx,n.ID,prior.Fingerprint);e!=nil{t.Fatal("old active pin lost",e)}
 if e=m.AuthorizeCARolloutProbe(ctx,p.ID,n.ID,candidate.CandidateFingerprint);e!=nil{t.Fatal(e)}
 if e=m.RecordCARolloutProbe(ctx,"admin",p.ID,n.ID,candidate.CandidateFingerprint);e!=nil{t.Fatal(e)}
 rows,e:=m.CARolloutNodes(ctx,p.ID,"",100);if e!=nil||len(rows)!=1||rows[0].State!="probe_verified"||len(rows[0].Candidate)!=0{t.Fatal("proof not recorded or certificate leaked in list",e)}
 ready,e:=m.CARolloutReadiness(ctx,p.ID);if e!=nil||!ready.PreparationReady||ready.RetirementAllowed{t.Fatal("incorrect preparation barrier",ready,e)}
 // A new enrollment is not silently omitted from retirement assessment.
 newInvite,e:=m.Issue(ctx,"admin","new-edge","https://10.0.0.3:9443",time.Minute);if e!=nil{t.Fatal(e)}
 if _,e=m.Consume(ctx,"admin",newInvite.Token,csr);e!=nil{t.Fatal(e)}
 ready,e=m.CARolloutReadiness(ctx,p.ID);if e!=nil||ready.Untracked!=1||ready.PreparationReady{t.Fatal("new node did not block readiness",ready,e)}
 now=now.Add(11*time.Minute)
 m.store.now=func()time.Time{return now}
 ready,e=m.CARolloutReadiness(ctx,p.ID);if e!=nil||ready.Stale!=1||ready.PreparationReady{t.Fatal("stale proof did not block readiness",ready,e)}
 if e=m.SetEnabled(ctx,"admin",n.ID,false);e!=nil{t.Fatal(e)}
 if e=m.AuthorizeCARolloutProbe(ctx,p.ID,n.ID,candidate.CandidateFingerprint);e==nil{t.Fatal("disabled node allowed")}
 if e=m.CancelCARollout(ctx,"admin",p.ID);e!=nil{t.Fatal(e)}
 if e=m.SetEnabled(ctx,"admin",n.ID,true);e!=nil{t.Fatal(e)}
 if e=m.AuthorizeCARolloutProbe(ctx,p.ID,n.ID,candidate.CandidateFingerprint);e==nil{t.Fatal("cancelled plan allowed")}
}
