package registry

import (
 "context"
 "encoding/json"
 "errors"
 "time"

 "github.com/1Panel-dev/1Panel/core/utils/fleet"
 "github.com/google/uuid"
 "gorm.io/gorm"
)

// Only public material is journaled. A plan does not change the active CA,
// node pins, client keys, or normal management routes.
type CARollout struct {
 ID string `gorm:"primaryKey;size:36" json:"id"`
 ControlPlaneID string `json:"controlPlaneId"`
 OldFingerprint string `json:"oldFingerprint"`
 NewFingerprint string `json:"newFingerprint"`
 Manifest []byte `json:"-"`
 State string `gorm:"index" json:"state"`
 EndsAt time.Time `json:"endsAt"`
 CreatedAt time.Time `json:"createdAt"`
}
func(CARollout)TableName()string{return "fleet_ca_rollouts"}
type CARolloutNode struct{
 RolloutID string `gorm:"primaryKey;size:36" json:"rolloutId"`
 NodeID string `gorm:"primaryKey;size:36" json:"nodeId"`
 Name string `json:"name"`
 Endpoint string `json:"endpoint"`
 OldFingerprint string `json:"oldFingerprint"`
 CandidateFingerprint string `json:"candidateFingerprint,omitempty"`
 Candidate []byte `json:"-"`
 State string `json:"state"`
 VerifiedAt *time.Time `json:"verifiedAt,omitempty"`
}
func(CARolloutNode)TableName()string{return "fleet_ca_rollout_nodes"}
func MigrateCARollouts(db *gorm.DB)error{return db.AutoMigrate(&CARollout{},&CARolloutNode{})}

func(m *Management) BeginCARollout(ctx context.Context,actor,cp,oldFP,newFP string,v fleet.CATransition)(CARollout,error){
 if _,err:=fleet.VerifyCATransition(v,cp,oldFP,newFP,m.store.now());err!=nil{return CARollout{},ErrInvalidInput}
 data,err:=json.Marshal(v);if err!=nil{return CARollout{},err}
 return mutate(m,ctx,actor,"ca.rollout.begin",func(s *Store)(CARollout,string,error){
  var count int64
  // Acquire the database write lock before snapshotting membership.
  p:=CARollout{ID:uuid.NewString(),ControlPlaneID:cp,OldFingerprint:oldFP,NewFingerprint:newFP,Manifest:data,State:"preparing",EndsAt:time.Unix(v.EndsAt,0).UTC(),CreatedAt:s.now().UTC()}
  if e:=s.db.Create(&p).Error;e!=nil{return p,p.ID,e}
  if e:=s.db.Model(&CARollout{}).Where("state = ?","preparing").Count(&count).Error;e!=nil{return p,p.ID,e}
  if count!=1{return p,p.ID,ErrStateConflict}
  var nodes []Node
  if e:=s.db.Omit("csr").Where("state <> ?",Revoked).Order("id").Find(&nodes).Error;e!=nil{return p,p.ID,e}
  for _,n:=range nodes{
   row:=CARolloutNode{RolloutID:p.ID,NodeID:n.ID,Name:n.Name,Endpoint:n.Endpoint,State:"pending"}
   var c AgentCredential
   e:=s.db.Where("node_id = ?",n.ID).Take(&c).Error
   if e==nil{row.OldFingerprint=c.Fingerprint}else if !errors.Is(e,gorm.ErrRecordNotFound){return p,p.ID,e}
   if n.State!=Approved||row.OldFingerprint==""{row.State="blocked"}
   if e:=s.db.Create(&row).Error;e!=nil{return p,p.ID,e}
  }
  return p,p.ID,nil
 })
}
func(m *Management) GetCARollout(ctx context.Context,id string)(CARollout,error){
 var p CARollout
 if !validID(id){return p,ErrInvalidInput}
 e:=m.store.db.WithContext(ctx).Where("id = ?",id).Take(&p).Error
 if errors.Is(e,gorm.ErrRecordNotFound){e=ErrNotFound}
 return p,e
}
func(m *Management) ListCARollouts(ctx context.Context,limit int)([]CARollout,error){
 v:=make([]CARollout,0)
 if limit<1||limit>100{return nil,ErrInvalidInput}
 e:=m.store.db.WithContext(ctx).Order("created_at DESC,id DESC").Limit(limit).Find(&v).Error
 return v,e
}
func(m *Management) CARolloutNodes(ctx context.Context,id,after string,limit int)([]CARolloutNode,error){
 v:=make([]CARolloutNode,0)
 if !validID(id)||(after!=""&&!validID(after))||limit<1||limit>100{return nil,ErrInvalidInput}
 q:=m.store.db.WithContext(ctx).Omit("candidate").Where("rollout_id = ?",id).Order("node_id").Limit(limit)
 if after!=""{q=q.Where("node_id > ?",after)}
 e:=q.Find(&v).Error
 return v,e
}
func(m *Management) StageCARolloutNode(ctx context.Context,actor,id,node string,ca *fleet.CertificateAuthority)(CARolloutNode,error){
 if !validID(id)||!validID(node)||ca==nil{return CARolloutNode{},ErrInvalidInput}
 return mutate(m,ctx,actor,"ca.rollout.stage",func(s *Store)(CARolloutNode,string,error){
  var row CARolloutNode
  now:=s.now().UTC()
  if e:=transition(s.db.Model(&CARollout{}).Where("id = ? AND state = ? AND ends_at > ?",id,"preparing",now).Update("state","preparing"));e!=nil{return row,node,e}
  var p CARollout
  if e:=s.db.Where("id = ?",id).Take(&p).Error;e!=nil{return row,node,e}
  var manifest fleet.CATransition
  if json.Unmarshal(p.Manifest,&manifest)!=nil{return row,node,ErrStateConflict}
  fp,e:=fleet.CertificateFingerprint(ca.CertificatePEM())
  if e!=nil||fp!=p.NewFingerprint{return row,node,ErrStateConflict}
  if _,e=fleet.VerifyCATransition(manifest,p.ControlPlaneID,p.OldFingerprint,p.NewFingerprint,now);e!=nil{return row,node,ErrStateConflict}
  if e=s.db.Where("rollout_id = ? AND node_id = ?",id,node).Take(&row).Error;e!=nil{return row,node,e}
  var n Node
  if e=s.db.Where("id = ? AND state = ?",node,Approved).Take(&n).Error;e!=nil{return row,node,ErrStateConflict}
  var old AgentCredential
  if e=s.db.Where("node_id = ? AND fingerprint = ?",node,row.OldFingerprint).Take(&old).Error;e!=nil||n.Endpoint!=row.Endpoint{return row,node,ErrStateConflict}
  ep,e:=fleet.ParseAgentEndpoint(n.Endpoint);if e!=nil{return row,node,e}
  at:=now;if !at.Before(old.NotAfter){at=old.NotAfter.Add(-time.Second)}
  if fleet.VerifyAgentCertificate(old.Certificate,[]byte(manifest.OldRoot),p.ControlPlaneID,node,ep.Address(),at)!=nil{return row,node,ErrStateConflict}
  if row.State=="staged"||row.State=="probe_verified"{
   actual,e:=fleet.CertificateFingerprint(row.Candidate)
   if e!=nil||actual!=row.CandidateFingerprint||fleet.VerifyAgentCertificate(row.Candidate,ca.CertificatePEM(),p.ControlPlaneID,node,ep.Address(),now)!=nil{return row,node,ErrStateConflict}
   return row,node,nil
  }
  if row.State!="pending"{return row,node,ErrStateConflict}
  csr,fp,e:=fleet.ValidateEnrollmentCSR(n.CSR);if e!=nil||fp!=n.CSRFingerprint{return row,node,ErrStateConflict}
  cert,e:=ca.IssueAgentCertificate(csr,p.ControlPlaneID,node,ep.Address(),now,90*24*time.Hour);if e!=nil{return row,node,e}
  fp,e=fleet.CertificateFingerprint(cert);if e!=nil{return row,node,e}
  row.Candidate=cert;row.CandidateFingerprint=fp;row.State="staged"
  e=transition(s.db.Model(&CARolloutNode{}).Where("rollout_id = ? AND node_id = ? AND state = ?",id,node,"pending").Updates(map[string]any{"candidate":cert,"candidate_fingerprint":fp,"state":"staged"}))
  return row,node,e
 })
}

// This callback is used exclusively by the isolated read-only new-root probe.
// It cannot replace the active node pin.
func(m *Management) AuthorizeCARolloutProbe(ctx context.Context,rollout,node,fp string)error{
 if !validID(rollout)||!validID(node)||len(fp)!=64{return fleet.ErrPeerDenied}
 var count int64
 e:=m.store.db.WithContext(ctx).Table("fleet_ca_rollout_nodes AS r").
 Joins("JOIN fleet_ca_rollouts AS p ON p.id = r.rollout_id").
 Joins("JOIN fleet_nodes AS n ON n.id = r.node_id AND n.endpoint = r.endpoint").
 Joins("JOIN fleet_agent_credentials AS c ON c.node_id = r.node_id AND c.fingerprint = r.old_fingerprint").
 Where("r.rollout_id = ? AND r.node_id = ? AND r.candidate_fingerprint = ? AND r.state IN ? AND p.state = ? AND p.ends_at > ? AND n.state = ?",rollout,node,fp,[]string{"staged","probe_verified"},"preparing",m.store.now().UTC(),Approved).Count(&count).Error
 if e!=nil||count!=1{return fleet.ErrPeerDenied};return nil
}
func(m *Management) RecordCARolloutProbe(ctx context.Context,actor,rollout,node,fp string)error{
 _,err:=mutate(m,ctx,actor,"ca.rollout.probe",func(s *Store)(bool,string,error){
  if e:=(&Management{store:s}).AuthorizeCARolloutProbe(ctx,rollout,node,fp);e!=nil{return false,node,ErrStateConflict}
  e:=transition(s.db.Model(&CARolloutNode{}).Where("rollout_id = ? AND node_id = ? AND candidate_fingerprint = ?",rollout,node,fp).Updates(map[string]any{"state":"probe_verified","verified_at":s.now().UTC()}))
  return true,node,e
 });return err
}
func(m *Management) CancelCARollout(ctx context.Context,actor,id string)error{
 if !validID(id){return ErrInvalidInput}
 _,err:=mutate(m,ctx,actor,"ca.rollout.cancel",func(s *Store)(bool,string,error){
  e:=transition(s.db.Model(&CARollout{}).Where("id = ? AND state = ?",id,"preparing").Update("state","cancelled"))
  return true,id,e
 });return err
}


// Readiness is a conservative preparation barrier, not permission to retire
// the old root. Recompute against the current registry, never cached UI counts.
type CARolloutReadiness struct{
 Snapshot int64 `json:"snapshot"`
 Verified int64 `json:"verified"`
 Blocked int64 `json:"blocked"`
 Changed int64 `json:"changed"`
 Untracked int64 `json:"untracked"`
 Stale int64 `json:"stale"`
 PreparationReady bool `json:"preparationReady"`
 RetirementAllowed bool `json:"retirementAllowed"`
}
func(m *Management) CARolloutReadiness(ctx context.Context,id string)(CARolloutReadiness,error){
 var v CARolloutReadiness
 if !validID(id){return v,ErrInvalidInput}
 err:=m.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB)error{
  var p CARollout
  if e:=tx.Where("id = ?",id).Take(&p).Error;e!=nil{return e}
  now:=m.store.now().UTC()
  rows:=func()*gorm.DB{return tx.Table("fleet_ca_rollout_nodes AS r").Where("r.rollout_id = ?",id)}
  current:=func()*gorm.DB{return rows().Joins("LEFT JOIN fleet_nodes AS n ON n.id = r.node_id").Joins("LEFT JOIN fleet_agent_credentials AS c ON c.node_id = r.node_id")}
  if e:=rows().Count(&v.Snapshot).Error;e!=nil{return e}
  if e:=rows().Where("r.state = ?","blocked").Count(&v.Blocked).Error;e!=nil{return e}
  if e:=current().Where("n.id IS NULL OR n.state <> ? OR n.endpoint <> r.endpoint OR c.node_id IS NULL OR c.fingerprint <> r.old_fingerprint OR c.not_after <= ? OR c.not_before > ?",Approved,now,now).Count(&v.Changed).Error;e!=nil{return e}
  if e:=rows().Where("r.state = ? AND (r.verified_at IS NULL OR r.verified_at < ? OR r.verified_at > ?)","probe_verified",now.Add(-10*time.Minute),now).Count(&v.Stale).Error;e!=nil{return e}
  if e:=current().Where("r.state = ? AND r.verified_at >= ? AND r.verified_at <= ? AND n.state = ? AND n.endpoint = r.endpoint AND c.fingerprint = r.old_fingerprint AND c.not_before <= ? AND c.not_after > ?","probe_verified",now.Add(-10*time.Minute),now,Approved,now,now).Count(&v.Verified).Error;e!=nil{return e}
  if e:=tx.Table("fleet_nodes AS n").Where("n.state <> ? AND NOT EXISTS (SELECT 1 FROM fleet_ca_rollout_nodes AS r WHERE r.rollout_id = ? AND r.node_id = n.id)",Revoked,id).Count(&v.Untracked).Error;e!=nil{return e}
  v.PreparationReady=p.State=="preparing"&&now.Before(p.EndsAt)&&v.Snapshot>0&&v.Verified==v.Snapshot&&v.Blocked==0&&v.Changed==0&&v.Untracked==0&&v.Stale==0
  // Explicitly false until production cutover, signer migration and active
  // new-root-only proof are implemented. An isolated probe is insufficient.
  v.RetirementAllowed=false
  return nil
 })
 if errors.Is(err,gorm.ErrRecordNotFound){err=ErrNotFound}
 return v,err
}
