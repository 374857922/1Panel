package service

import (
	"errors"
	"time"

	"github.com/1Panel-dev/1Panel/agent/global"
	"github.com/google/uuid"
)

const networkGuardWindow=90*time.Second

type pendingNetworkChange struct{
	token string
	deadline time.Time
	undo func()error
	timer *time.Timer
	failed bool
}
type networkChangeGuard struct{pending *pendingNetworkChange}
var networkGuard networkChangeGuard

func validNetworkGuardToken(token string)bool{
	id,err:=uuid.Parse(token)
	return err==nil&&id!=uuid.Nil&&id.String()==token
}

// All guard transitions are serialized by hostNetworkMu, including local
// native network changes. The timer belongs to the Agent, not the HTTP request.
func(g *networkChangeGuard)arm(token string,undo func()error){
	p:=&pendingNetworkChange{token:token,deadline:time.Now().Add(networkGuardWindow),undo:undo}
	g.pending=p
	p.timer=time.AfterFunc(networkGuardWindow,func(){
		hostNetworkMu.Lock();defer hostNetworkMu.Unlock()
		if err:=g.expire(p);err!=nil&&global.LOG!=nil{global.LOG.Errorf("guarded host network rollback failed: %v",err)}
	})
}
func(g *networkChangeGuard)expire(p *pendingNetworkChange)error{
	if g.pending!=p||p.failed{return nil}
	if err:=p.undo();err!=nil{p.failed=true;return err}
	g.pending=nil
	return nil
}
func(g *networkChangeGuard)confirm(token string)error{
	p:=g.pending
	if p==nil||p.token!=token||p.failed||!time.Now().Before(p.deadline){return errors.New("network guard missing, expired or rollback failed")}
	p.timer.Stop()
	g.pending=nil
	return nil
}
func(s *HostNetworkService) ConfirmNetworkGuard(token string)error{
	if !validNetworkGuardToken(token){return errors.New("invalid network guard token")}
	hostNetworkMu.Lock();defer hostNetworkMu.Unlock()
	return networkGuard.confirm(token)
}
