package fleet

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"
)

// Explicit transition TLS builders. Never used by default routing. The
// caller must supply the independently verified transition and the live
// registry pin/lease authorizer; a valid CA alone is not authorization.
func(t *CATransitionTrust) NewCoreTLSConfig(cert,key []byte,node string,ep AgentEndpoint,check PeerAuthorizer)(*tls.Config,error){
	now:=time.Now()
	if check==nil||ep.URL()==""||t.VerifyCore(cert,node,now)!=nil{return nil,ErrPeerDenied}
	pool,err:=t.rootPool(now);if err!=nil{return nil,err}
	pair,err:=tls.X509KeyPair(cert,key);if err!=nil{return nil,err}
	return &tls.Config{MinVersion:tls.VersionTLS13,RootCAs:pool,ServerName:ep.Address().String(),Certificates:[]tls.Certificate{pair},SessionTicketsDisabled:true,
		VerifyConnection:func(state tls.ConnectionState)error{
			leaf:=peerLeaf(state)
			if leaf==nil||t.VerifyAgent(leafPEM(leaf),node,ep.Address(),time.Now())!=nil{return ErrPeerDenied}
			ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
			return authorize(ctx,check,node,leaf)
		}},nil
}
func(t *CATransitionTrust) NewAgentTLSConfig(cert,key []byte,node string,ep AgentEndpoint,check PeerAuthorizer)(*tls.Config,error){
	now:=time.Now()
	if check==nil||ep.URL()==""||t.VerifyAgent(cert,node,ep.Address(),now)!=nil{return nil,ErrPeerDenied}
	pool,err:=t.rootPool(now);if err!=nil{return nil,err}
	pair,err:=tls.X509KeyPair(cert,key);if err!=nil{return nil,err}
	return &tls.Config{MinVersion:tls.VersionTLS13,ClientAuth:tls.RequireAndVerifyClientCert,ClientCAs:pool,Certificates:[]tls.Certificate{pair},SessionTicketsDisabled:true,
		VerifyConnection:func(state tls.ConnectionState)error{
			leaf:=peerLeaf(state)
			if leaf==nil||t.VerifyCore(leafPEM(leaf),node,time.Now())!=nil{return ErrPeerDenied}
			ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
			return authorize(ctx,check,node,leaf)
		}},nil
}
// GuardRequests revalidates dual trust and the caller's current policy on
// every request and while it is running, including reused connections.
func(t *CATransitionTrust) GuardRequests(next http.Handler,node string,check PeerAuthorizer)http.Handler{
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.TLS==nil||next==nil||check==nil{http.Error(w,"forbidden",403);return}
		leaf:=peerLeaf(*r.TLS)
		validate:=func(ctx context.Context)error{
			if leaf==nil||t.VerifyCore(leafPEM(leaf),node,time.Now())!=nil{return ErrPeerDenied}
			return authorize(ctx,check,node,leaf)
		}
		ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second)
		err:=validate(ctx);cancel()
		if err!=nil{http.Error(w,"forbidden",403);return}
		watch,stop:=WatchAuthorization(r.Context(),5*time.Second,validate);defer stop()
		next.ServeHTTP(w,r.WithContext(watch))
	})
}
