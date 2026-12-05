package service
import (
	"errors"
	"testing"
	"time"
)
func TestNetworkChangeGuard(t *testing.T){
	token:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	if !validNetworkGuardToken(token)||validNetworkGuardToken("invalid"){t.Fatal("token validation")}
	var g networkChangeGuard
	undos:=0
	g.arm(token,func()error{undos++;return nil})
	p:=g.pending
	if err:=g.confirm("wrong");err==nil{t.Fatal("wrong token accepted")}
	if err:=g.confirm(token);err!=nil{t.Fatal(err)}
	if err:=g.expire(p);err!=nil||undos!=0{t.Fatal("committed guard rolled back")}
	g.arm(token,func()error{undos++;return nil})
	p=g.pending;p.timer.Stop();p.deadline=time.Now().Add(-time.Second)
	if err:=g.confirm(token);err==nil{t.Fatal("expired lease accepted")}
	if err:=g.expire(p);err!=nil||undos!=1||g.pending!=nil{t.Fatal("rollback missing")}
	g.arm(token,func()error{return errors.New("rollback failed")})
	p=g.pending;p.timer.Stop()
	if err:=g.expire(p);err==nil||!p.failed||g.pending==nil{t.Fatal("rollback failure not retained")}
	if err:=g.confirm(token);err==nil{t.Fatal("failed rollback committed")}
}

func TestNetworkChangeGuardCommitFailure(t *testing.T){
	var g networkChangeGuard
	token:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	undos:=0
	g.arm(token,func()error{undos++;return nil},func()error{return errors.New("journal commit failed")})
	p:=g.pending
	p.timer.Stop()
	if err:=g.confirm(token);err==nil||g.pending!=p{t.Fatal("failed journal commit was acknowledged")}
	if err:=g.expire(p);err!=nil||undos!=1||g.pending!=nil{t.Fatal("failed commit did not recover")}
}
