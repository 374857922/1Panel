package fleet

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFleetMutualTLS(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	endpoint,err:=ParseAgentEndpoint("https://10.147.17.8:9443")
	if err!=nil{t.Fatal(err)}
	ca,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	agentKey,csr,err:=GenerateAgentKeyAndCSR()
	if err!=nil{t.Fatal(err)}
	agentCert,err:=ca.IssueAgentCertificate(csr,testControlPlaneID,testNodeID,endpoint.Address(),now,24*time.Hour)
	if err!=nil{t.Fatal(err)}
	coreCert,coreKey,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testNodeID,now,24*time.Hour)
	if err!=nil{t.Fatal(err)}
	otherCert,otherKey,err:=ca.IssueControlPlaneClientCertificate(testControlPlaneID,testOtherNodeID,now,24*time.Hour)
	if err!=nil{t.Fatal(err)}
	fingerprint:=func(data []byte)string{
		leaf,err:=parseLeafCertificate(data);if err!=nil{t.Fatal(err)}
		digest:=sha256.Sum256(leaf.Raw);return hex.EncodeToString(digest[:])
	}
	agentFP,coreFP:=fingerprint(agentCert),fingerprint(coreCert)
	var denied atomic.Bool
	coreCheck:=func(_ context.Context,id,fp string)error{
		if id!=testNodeID||fp!=agentFP{return ErrPeerDenied};return nil
	}
	agentCheck:=func(_ context.Context,id,fp string)error{
		if denied.Load()||id!=testNodeID||fp!=coreFP{return ErrPeerDenied};return nil
	}
	roots:=ca.CertificatePEM()
	clientCfg,err:=NewCoreTLSConfig(roots,coreCert,coreKey,testControlPlaneID,testNodeID,endpoint,coreCheck)
	if err!=nil{t.Fatal(err)}
	serverCfg,err:=NewAgentTLSConfig(roots,agentCert,agentKey,testControlPlaneID,testNodeID,endpoint,agentCheck)
	if err!=nil{t.Fatal(err)}
	handler:=GuardAgentRequests(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){io.WriteString(w,"ok")}),roots,testControlPlaneID,testNodeID,agentCheck)
	server:=httptest.NewUnstartedServer(handler)
	server.TLS=serverCfg
	server.StartTLS()
	defer server.Close()
	transport:=&http.Transport{TLSClientConfig:clientCfg}
	defer transport.CloseIdleConnections()
	client:=&http.Client{Transport:transport,Timeout:5*time.Second}
	resp,err:=client.Get(server.URL)
	if err!=nil{t.Fatal(err)}
	body,err:=io.ReadAll(resp.Body);resp.Body.Close()
	if err!=nil||resp.StatusCode!=200||string(body)!="ok"{t.Fatalf("valid peer: %s %v",body,err)}
	denied.Store(true)
	resp,err=client.Get(server.URL)
	if err==nil{resp.Body.Close();if resp.StatusCode!=403{t.Fatal("revoked request allowed")}}
	denied.Store(false)
	// Force a fresh handshake with a valid CA-signed but wrong-node key.
	wrong:=clientCfg.Clone()
	pair,err:=tls.X509KeyPair(otherCert,otherKey)
	if err!=nil{t.Fatal(err)}
	wrong.Certificates=[]tls.Certificate{pair}
	bad:=&http.Transport{TLSClientConfig:wrong}
	defer bad.CloseIdleConnections()
	resp,err=(&http.Client{Transport:bad,Timeout:5*time.Second}).Get(server.URL)
	if err==nil{resp.Body.Close();t.Fatal("wrong-node client accepted")}
	noCert:=clientCfg.Clone();noCert.Certificates=nil
	empty:=&http.Transport{TLSClientConfig:noCert}
	defer empty.CloseIdleConnections()
	resp,err=(&http.Client{Transport:empty,Timeout:5*time.Second}).Get(server.URL)
	if err==nil{resp.Body.Close();t.Fatal("missing client certificate accepted")}
	rec:=httptest.NewRecorder()
	handler.ServeHTTP(rec,httptest.NewRequest("GET","http://example.invalid/",nil))
	if rec.Code!=403{t.Fatal("plaintext request accepted")}
	bound,err:=NewCoreHTTPClient(roots,coreCert,coreKey,testControlPlaneID,testNodeID,endpoint,coreCheck)
	if err!=nil{t.Fatal(err)}
	for _,target:=range []string{"https://127.0.0.1:9443/","https://10.147.17.9:9443/","http://10.147.17.8:9443/"}{
		resp,err:=bound.Get(target)
		if err==nil{resp.Body.Close();t.Fatalf("unbound destination accepted: %s",target)}
		if !strings.Contains(err.Error(),ErrInvalidAgentEndpoint.Error()){t.Fatalf("unexpected destination error: %v",err)}
	}
	t.Run("pooled requests keep the pin and recheck authorization", func(t *testing.T) {
		var revoked atomic.Bool
		check := func(ctx context.Context, id, fp string) error {
			if revoked.Load() {
				return ErrPeerDenied
			}
			return coreCheck(ctx, id, fp)
		}
		pooled, err := NewPooledCoreStreamingHTTPClient(roots, coreCert, coreKey, testControlPlaneID, testNodeID, endpoint, agentFP, check)
		if err != nil {
			t.Fatal(err)
		}
		defer pooled.CloseIdleConnections()
		pooled.Transport.(*boundTransport).base.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		}

		for _, wantReuse := range []bool{false, true, false} {
			req, err := http.NewRequest(http.MethodGet, endpoint.URL(), nil)
			if err != nil {
				t.Fatal(err)
			}
			var reused bool
			trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
			resp, err := pooled.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || reused != wantReuse {
				t.Fatalf("status=%d reused=%t, want reuse=%t: %v", resp.StatusCode, reused, wantReuse, err)
			}
			if wantReuse {
				pooled.CloseIdleConnections()
			}
		}
		revoked.Store(true)
		if resp, err := pooled.Get(endpoint.URL()); !errors.Is(err, ErrPeerDenied) {
			if resp != nil {
				resp.Body.Close()
			}
			t.Fatalf("reused peer authorization: %v", err)
		}
	})
	// The integration server uses a loopback listener while TLS validates
	// the registered private IP in the certificate, not the test socket.
	if _,_,err:=net.SplitHostPort(server.Listener.Addr().String());err!=nil{t.Fatal(err)}
}
