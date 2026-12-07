//go:build linux

// fleet-agent is a standalone, opt-in Fleet bootstrap and health listener.
// It never proxies arbitrary commands or starts the privileged 1Panel Agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func run()error{
	dir:=flag.String("dir","","existing absolute 0700 directory")
	requireLease:=flag.Bool("require-lease",fleet.Env("REQUIRE_LEASE")=="true","require fresh CA-signed authorization for management requests")
	releaseDir:=flag.String("release-dir",fleet.Env("AGENT_RELEASE_DIR"),"optional protected release package cache")
	taskDir:=flag.String("task-dir",fleet.Env("AGENT_TASK_DIR"),"optional protected durable Docker task receipt directory")
	renewalDir:=flag.String("renewal-dir",fleet.Env("AGENT_RENEWAL_DIR"),"optional protected writable directory for same-CA leaf renewal")
	caFP:=flag.String("ca-fingerprint","","independently verified SHA-256 root certificate fingerprint")
	dockerEnabled:=flag.Bool("docker",false,"enable typed local Docker management (root-equivalent socket access)")
	panelEnabled:=flag.Bool("panel-proxy",false,"enable allowlisted native 1Panel Agent API proxy over the local Unix socket")
	updateKeyFile:=flag.String("update-pubkey-file","/etc/1panel/fleet-agent/update.pub","optional Ed25519 public key for signed Fleet Agent self-updates")
	updateBinary:=flag.String("update-binary","/usr/local/sbin/fleet-agent","Fleet Agent executable path for atomic signed updates")
	flag.Parse()
	if flag.NArg()!=1{return errors.New("usage: fleet-agent -dir PATH [-ca-fingerprint HASH] [-docker] [-panel-proxy] init|csr|install|rotate|serve|platform|environment|check-pairing")}
	switch flag.Arg(0){
	case "probe-transition":
		data,err:=io.ReadAll(io.LimitReader(os.Stdin,96<<10+1))
		if err!=nil||len(data)>96<<10{return errors.New("invalid transition bundle")}
		var b fleet.CARolloutBundle
		if err=json.Unmarshal(data,&b);err!=nil{return errors.New("invalid transition bundle")}
		ctx,stop:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM)
		defer stop()
		return fleet.ServeCARolloutProbe(ctx,*dir,*renewalDir,*caFP,b)
	case "platform":
		return json.NewEncoder(os.Stdout).Encode(fleet.CurrentPlatform())
	case "environment":
		return json.NewEncoder(os.Stdout).Encode(fleet.CurrentEnvironment())
	case "init","csr":
		var csr []byte
		var err error
		if flag.Arg(0)=="init"{csr,err=fleet.InitAgentIdentity(*dir)}else{csr,err=fleet.AgentCSR(*dir)}
		if err!=nil{return err}
		_,fp,err:=fleet.ValidateEnrollmentCSR(csr)
		if err!=nil{return err}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"csr":string(csr),"fingerprint":fp})
	case "install", "rotate":
		data,err:=io.ReadAll(io.LimitReader(os.Stdin,262145))
		if err!=nil||len(data)>262144{return errors.New("invalid pairing input")}
		var p fleet.Pairing
		if err=json.Unmarshal(data,&p);err!=nil{return errors.New("invalid pairing JSON")}
		if flag.Arg(0) == "rotate" {
			if err := fleet.RotateAgentPairing(*dir, p, *caFP, time.Now()); err != nil {
				return err
			}
			fmt.Println("Fleet pairing replaced; a hot-reload capable Fleet Agent activates a newer same-CA leaf on the next TLS handshake. Older agents or root changes require a restart.")
			return nil
		}
		if err=fleet.InstallAgentPairing(*dir,p,*caFP,time.Now());err!=nil{return err}
		fmt.Println("Fleet pairing installed")
		return nil
	case "check-pairing":
		// Verify stored certificates and matching local private key without
		// exposing credentials or starting a listener.
		p,_,err:=fleet.LoadAgentPairingWithRenewal(*dir,*renewalDir,time.Now())
		if err!=nil{return err}
		if _,err=fleet.PinnedCoreAuthorizer(p);err!=nil{return err}
		if _,err=fleet.ParseAgentEndpoint(p.Endpoint);err!=nil{return err}
		if _,err=os.Lstat(filepath.Join(*dir,"core-revoked"));!os.IsNotExist(err){return errors.New("Fleet pairing locally revoked or revocation status unavailable")}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"nodeId":p.NodeID,"endpoint":p.Endpoint,"state":"valid"})
	case "serve":
		p,key,err:=fleet.LoadAgentPairingWithRenewal(*dir,*renewalDir,time.Now())
		if err!=nil{return err}
		endpoint,err:=fleet.ParseAgentEndpoint(p.Endpoint)
		if err!=nil{return err}
		pinned,err:=fleet.PinnedCoreAuthorizer(p)
		if err!=nil{return err}
		// A local operator can revoke this pairing immediately without restarting
		// the Agent. Any result other than a missing marker fails closed.
		revokedFile := filepath.Join(*dir, "core-revoked")
		check := func(ctx context.Context, nodeID, fingerprint string) error {
			if _, err := os.Lstat(revokedFile); !os.IsNotExist(err) {
				return fleet.ErrPeerDenied
			}
			return pinned(ctx, nodeID, fingerprint)
		}
		cfg,err:=fleet.NewAgentTLSConfig([]byte(p.CA),[]byte(p.AgentCertificate),key,p.ControlPlaneID,p.NodeID,endpoint,check)
		if err!=nil{return err}
		reloader,err:=fleet.NewAgentCertificateReloaderWithRenewal(*dir,*renewalDir,p,key)
		if err!=nil{return err}
		cfg.GetCertificate=reloader.GetCertificate
		// Clear static fallback so every new handshake uses the validated source.
		cfg.Certificates=nil
		addr:=net.JoinHostPort(endpoint.Address().String(),fmt.Sprint(endpoint.Port()))
		listener,err:=net.Listen("tcp",addr)
		if err!=nil{return err}
		defer listener.Close()
		var docker fleet.DockerBackend
		if *dockerEnabled{
			docker,err=fleet.NewLocalDockerBackend()
			if err!=nil{return err}
		}
		var journal *fleet.DockerTaskJournal
		if *taskDir!=""{
			if *taskDir==*dir||*taskDir==*renewalDir{return errors.New("task directory must be separate")}
			journal,err=fleet.OpenDockerTaskJournal(*taskDir,p,docker)
			if err!=nil{return err}
			defer journal.Close()
			docker=journal
		}
		var panel http.Handler
		if *panelEnabled{
			st,e:=os.Lstat(fleet.DefaultPanelAgentSocket)
			if e!=nil||st.Mode()&os.ModeSocket==0{return errors.New("panel proxy requires the local 1Panel Agent Unix socket at "+fleet.DefaultPanelAgentSocket)}
			panel=fleet.NewLocalPanelProxy(fleet.DefaultPanelAgentSocket)
		}
		var upgrade http.Handler
		if *updateKeyFile!=""&&fleet.Env("UPDATER_ENABLED")!="true"{
			if _,e:=os.Lstat(*updateKeyFile);e==nil{
				pub,e:=fleet.LoadUpdatePublicKey(*updateKeyFile);if e!=nil{return e}
				upgrade=fleet.NewAgentUpgradeHandler(*updateBinary,pub,func(){_ = syscall.Kill(os.Getpid(),syscall.SIGTERM)})
			}else if !os.IsNotExist(e){return e}
		}
		ctx,stop:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM)
		defer stop()
		handler:=fleet.WrapAgentLeafRenewal(p,check,fleet.AgentHandlerWithPanelProxy(p,check,docker,panel,upgrade),reloader)
		var maintenanceCache *fleet.ReleaseCache
		if *releaseDir!=""{
			if *releaseDir==*dir||*releaseDir==*taskDir||*releaseDir==*renewalDir{return errors.New("release directory must be separate")}
			pub,e:=fleet.LoadUpdatePublicKey(*updateKeyFile);if e!=nil{return e}
			cache:=fleet.ReleaseCache{Dir:*releaseDir,PublicKey:pub}
			if _,e=cache.List();e!=nil{fmt.Fprintln(os.Stderr,"Fleet release cache unavailable; package import will fail closed:",e)}
			handler=fleet.WrapReleaseImport(p,check,handler,cache)
			handler=fleet.WrapReleaseResume(p,check,handler,cache)
			if fleet.Env("UPDATER_ENABLED")=="true"{handler=fleet.WrapUpgradeQueue(p,check,handler,cache);maintenanceCache=&cache}
		}
		if *requireLease{
			gate,e:=fleet.NewAuthorizationLeaseGate(p)
			if e!=nil{return e}
			handler=fleet.WrapAsyncDockerTaskJournal(ctx,p,check,handler,journal,gate)
			handler=fleet.WrapAuthorizationLeases(p,check,handler,gate)
		}else{handler=fleet.WrapDockerTaskJournal(p,check,handler,journal)}
		if maintenanceCache!=nil{handler=fleet.WrapUpgradeMaintenance(handler,*maintenanceCache,journal)}
		server:=&http.Server{TLSConfig:cfg,Handler:handler,ReadHeaderTimeout:5*time.Second,ReadTimeout:30*time.Minute,WriteTimeout:30*time.Minute,IdleTimeout:60*time.Second,MaxHeaderBytes:16<<10}
		done:=make(chan struct{})
		go func(){
			select{case <-ctx.Done():
				timeout,cancel:=context.WithTimeout(context.Background(),5*time.Second)
				defer cancel()
				_ = server.Shutdown(timeout)
			case <-done:}
		}()
		defer close(done)
		fmt.Println("Fleet health listener:",addr)
		err=server.ServeTLS(listener,"","")
		if errors.Is(err,http.ErrServerClosed){return nil}
		return err
	default:return errors.New("unknown operation")
	}
}
func main(){if err:=run();err!=nil{fmt.Fprintln(os.Stderr,"Fleet agent operation failed:",err);os.Exit(1)}}
