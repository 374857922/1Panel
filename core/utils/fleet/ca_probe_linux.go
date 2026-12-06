//go:build linux

package fleet

import(
 "context"
 "crypto/tls"
 "net"
 "net/http"
 "os"
 "path/filepath"
 "time"
)

// ServeCARolloutProbe creates a temporary health-only listener with the new
// root. The running Agent, original pairing, leases and disk state are not
// touched. The caller must provide a bounded context and independently
// verified candidate fingerprint from the local console.
func ServeCARolloutProbe(ctx context.Context,dir,renewalDir,expectedNew string,b CARolloutBundle)error{
 now:=time.Now()
 old,key,err:=LoadAgentPairingWithRenewal(dir,renewalDir,now);if err!=nil{return err}
 ep,err:=b.ValidateForProbe(old,expectedNew,now);if err!=nil{return err}
 p:=b.Pairing
 if _,err=tls.X509KeyPair([]byte(p.AgentCertificate),key);err!=nil{return ErrInvalidCertificate}
 base,err:=PinnedCoreAuthorizer(p);if err!=nil{return err}
 check:=func(ctx context.Context,node,fp string)error{
  if time.Now().Unix()>=b.Transition.EndsAt{return ErrPeerDenied}
  if _,e:=os.Lstat(filepath.Join(dir,"core-revoked"));!os.IsNotExist(e){return ErrPeerDenied}
  return base(ctx,node,fp)
 }
 cfg,err:=NewAgentTLSConfig([]byte(p.CA),[]byte(p.AgentCertificate),key,p.ControlPlaneID,p.NodeID,ep,check);if err!=nil{return err}
 listener,err:=net.Listen("tcp",net.JoinHostPort(ep.Address().String(),CARolloutProbePort));if err!=nil{return err}
 defer listener.Close()
 deadline:=now.Add(10*time.Minute)
 if end:=time.Unix(b.Transition.EndsAt,0);end.Before(deadline){deadline=end}
 ctx,cancel:=context.WithDeadline(ctx,deadline);defer cancel()
 srv:=&http.Server{TLSConfig:cfg,Handler:HealthHandler(p,check),ReadHeaderTimeout:3*time.Second,ReadTimeout:5*time.Second,WriteTimeout:5*time.Second,IdleTimeout:5*time.Second,MaxHeaderBytes:8<<10}
 stop:=context.AfterFunc(ctx,func(){_ = srv.Close()});defer stop()
 err=srv.ServeTLS(listener,"","")
 if err==http.ErrServerClosed{return nil};return err
}
