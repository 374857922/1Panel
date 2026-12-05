package registry

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setup(t *testing.T) (*Store, *gorm.DB, []byte) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fleet.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil { t.Fatal(err) }
	sqlDB, err := db.DB()
	if err != nil { t.Fatal(err) }
	// The upstream SQLite deployment serializes writes. A single pooled
	// connection also makes race tests deterministic without lock retries.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func(){ _ = sqlDB.Close() })
	if err := Migrate(db); err != nil { t.Fatal(err) }
	if err := Migrate(db); err != nil { t.Fatal(err) }
	_, csr, err := fleet.GenerateAgentKeyAndCSR()
	if err != nil { t.Fatal(err) }
	s := New(db)
	s.now = func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }
	return s, db, csr
}

func issue(t *testing.T, s *Store, name, endpoint string) IssuedInvitation {
	t.Helper()
	i, err := s.Issue(context.Background(), name, endpoint, "admin", 10*time.Minute)
	if err != nil { t.Fatal(err) }
	return i
}

func TestEnrollmentLifecycle(t *testing.T) {
	s, db, csr := setup(t)
	ctx := context.Background()
	i := issue(t, s, "edge-01", "https://10.0.0.2:9443/")
	var row Invitation
	if err := db.First(&row, "id = ?", i.Invitation.ID).Error; err != nil { t.Fatal(err) }
	if row.TokenHash == "" || row.TokenHash == i.Token || i.Invitation.TokenHash != "" { t.Fatal("token storage/exposure") }
	j, _ := json.Marshal(row)
	if strings.Contains(string(j), row.TokenHash) { t.Fatal("digest leaked") }
	n, err := s.Consume(ctx, i.Token, csr)
	if err != nil { t.Fatal(err) }
	if n.State != Pending || n.Endpoint != "https://10.0.0.2:9443" || n.Name != "edge-01" || len(n.CSR) != 0 { t.Fatalf("bad node: %+v", n) }
	if _, err := s.Consume(ctx, i.Token, csr); !errors.Is(err, ErrInvitationUnavailable) { t.Fatalf("replay: %v", err) }
	if err := s.Approve(ctx, n.ID, strings.Repeat("0",64), "admin"); !errors.Is(err, ErrStateConflict) { t.Fatalf("wrong fingerprint: %v", err) }
	if err := s.Approve(ctx, n.ID, n.CSRFingerprint, "admin"); err != nil { t.Fatal(err) }
	got, err := s.Get(ctx,n.ID)
	if err != nil || got.State != Approved || got.ApprovedBy != "admin" || len(got.CSR) != 0 { t.Fatalf("approval: %+v %v", got,err) }
	if err := s.Revoke(ctx,n.ID,"admin"); err != nil { t.Fatal(err) }
	if err := s.Approve(ctx,n.ID,n.CSRFingerprint,"admin"); !errors.Is(err,ErrStateConflict) { t.Fatalf("reactivated: %v",err) }
	got,err = s.Get(ctx,n.ID)
	if err != nil || got.State != Revoked { t.Fatalf("revocation: %+v %v",got,err) }
	nodes,err := s.List(ctx,"",1)
	if err != nil || len(nodes)!=1 || len(nodes[0].CSR)!=0 { t.Fatalf("list: %v %v",nodes,err) }
	nodes,err = s.List(ctx,n.ID,1)
	if err != nil || len(nodes)!=0 { t.Fatalf("cursor: %v %v",nodes,err) }
}

func TestConcurrentConsume(t *testing.T) {
	s, _, csr := setup(t)
	i := issue(t,s,"edge","https://10.0.0.2:9443")
	results := make(chan error,16)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func(){ defer wg.Done(); _,err:=s.Consume(context.Background(),i.Token,csr); results<-err }()
	}
	wg.Wait()
	close(results)
	count:=0
	for err:=range results {
		if err==nil { count++; continue }
		if !errors.Is(err,ErrInvitationUnavailable) { t.Fatalf("unexpected error: %v",err) }
	}
	if count!=1 { t.Fatalf("success count: %d",count) }
}

func TestExpiryRevocationAndRollback(t *testing.T) {
	s,db,csr:=setup(t)
	ctx:=context.Background()
	expired:=issue(t,s,"expired","https://10.0.0.2:9443")
	s.now=func()time.Time{return expired.Invitation.ExpiresAt}
	if _,err:=s.Consume(ctx,expired.Token,csr); !errors.Is(err,ErrInvitationUnavailable) {t.Fatalf("expiry: %v",err)}
	i:=issue(t,s,"revoked","https://10.0.0.2:9443")
	if err:=s.RevokeInvitation(ctx,i.Invitation.ID); err!=nil {t.Fatal(err)}
	if _,err:=s.Consume(ctx,i.Token,csr); !errors.Is(err,ErrInvitationUnavailable){t.Fatalf("revoked invitation: %v",err)}
	a:=issue(t,s,"edge","https://10.0.0.2:9443")
	b:=issue(t,s,"duplicate","https://10.0.0.2:9443/")
	if _,err:=s.Consume(ctx,a.Token,[]byte("invalid")); !errors.Is(err,ErrInvalidInput){t.Fatalf("bad CSR: %v",err)}
	if _,err:=s.Consume(ctx,a.Token,csr);err!=nil{t.Fatal(err)}
	if _,err:=s.Consume(ctx,b.Token,csr);err==nil{t.Fatal("duplicate endpoint accepted")}
	var row Invitation
	if err:=db.First(&row,"id = ?",b.Invitation.ID).Error;err!=nil{t.Fatal(err)}
	if row.ConsumedAt!=nil{t.Fatal("failed enrollment consumed invitation")}
}

func TestInvalidIssue(t *testing.T) {
	s,_,_:=setup(t)
	for _,tc:=range []struct{name,endpoint,actor string; ttl time.Duration}{
		{"local","https://10.0.0.2:9443","admin",time.Minute},
		{"edge","https://8.8.8.8:9443","admin",time.Minute},
		{"edge","https://10.0.0.2:9443","",time.Minute},
		{"edge","https://10.0.0.2:9443","admin",time.Hour},
	}{
		if _,err:=s.Issue(context.Background(),tc.name,tc.endpoint,tc.actor,tc.ttl);!errors.Is(err,ErrInvalidInput){t.Fatalf("invalid issue: %v",err)}
	}
}
