package fleet

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

// PeerAuthorizer must fail closed on unknown, revoked or replaced credentials.
// The fingerprint is SHA-256 over the presented leaf DER. Implementations
// must be concurrency-safe and consult current authorization state.
type PeerAuthorizer func(context.Context, string, string) error

var ErrPeerDenied = errors.New("Fleet peer authorization denied")

func authorize(ctx context.Context, check PeerAuthorizer, nodeID string, leaf *x509.Certificate) error {
	if check == nil || leaf == nil {
		return ErrPeerDenied
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	sum := sha256.Sum256(leaf.Raw)
	if err := check(ctx, nodeID, hex.EncodeToString(sum[:])); err != nil {
		return ErrPeerDenied
	}
	return nil
}

func peerLeaf(state tls.ConnectionState) *x509.Certificate {
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) != 1 {
		return nil
	}
	return state.PeerCertificates[0]
}

func leafPEM(leaf *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
}

// NewCoreTLSConfig uses standard chain/IP validation plus exact node identity
// and explicit authorization. It never uses the system trust store.
func NewCoreTLSConfig(roots, cert, key []byte, controlPlaneID, nodeID string, endpoint AgentEndpoint, check PeerAuthorizer) (*tls.Config, error) {
	if endpoint.URL() == "" || check == nil {
		return nil, ErrPeerDenied
	}
	roots = append([]byte(nil), roots...)
	pool, err := parseRootPool(roots)
	if err != nil { return nil, err }
	if err := VerifyControlPlaneClientCertificate(cert, roots, controlPlaneID, nodeID, time.Now()); err != nil { return nil, err }
	pair, err := tls.X509KeyPair(cert,key)
	if err != nil { return nil, err }
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs: pool,
		ServerName: endpoint.Address().String(),
		Certificates: []tls.Certificate{pair},
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			leaf := peerLeaf(state)
			if leaf == nil { return ErrPeerDenied }
			if err := VerifyAgentCertificate(leafPEM(leaf),roots,controlPlaneID,nodeID,endpoint.Address(),time.Now()); err != nil { return err }
			ctx,cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return authorize(ctx,check,nodeID,leaf)
		},
	},nil
}

// NewAgentTLSConfig authenticates only the paired Core credential for this node.
func NewAgentTLSConfig(roots, cert, key []byte, controlPlaneID, nodeID string, endpoint AgentEndpoint, check PeerAuthorizer) (*tls.Config,error) {
	if endpoint.URL() == "" || check == nil { return nil, ErrPeerDenied }
	roots = append([]byte(nil),roots...)
	pool,err := parseRootPool(roots)
	if err != nil { return nil,err }
	if err := VerifyAgentCertificate(cert,roots,controlPlaneID,nodeID,endpoint.Address(),time.Now()); err != nil { return nil,err }
	pair,err := tls.X509KeyPair(cert,key)
	if err != nil { return nil,err }
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: pool,
		Certificates: []tls.Certificate{pair},
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			leaf:=peerLeaf(state)
			if leaf==nil { return ErrPeerDenied }
			if err:=VerifyControlPlaneClientCertificate(leafPEM(leaf),roots,controlPlaneID,nodeID,time.Now());err!=nil{return err}
			ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
			defer cancel()
			return authorize(ctx,check,nodeID,leaf)
		},
	},nil
}

// GuardAgentRequests rechecks identity, validity and authorization for every
// request, including reused connections. Long-running handlers receive a
// canceled context when the authority denies their credential.
func GuardAgentRequests(next http.Handler, roots []byte, controlPlaneID,nodeID string, check PeerAuthorizer) http.Handler {
	roots=append([]byte(nil),roots...)
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.TLS==nil { http.Error(w,"forbidden",http.StatusForbidden);return }
		leaf:=peerLeaf(*r.TLS)
		if leaf==nil || VerifyControlPlaneClientCertificate(leafPEM(leaf),roots,controlPlaneID,nodeID,time.Now())!=nil {
			http.Error(w,"forbidden",http.StatusForbidden);return
		}
		ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second)
		err:=authorize(ctx,check,nodeID,leaf)
		cancel()
		if err!=nil || next==nil { http.Error(w,"forbidden",http.StatusForbidden);return }
		watch, stop := WatchAuthorization(r.Context(), 5*time.Second, func(ctx context.Context) error {
			if VerifyControlPlaneClientCertificate(leafPEM(leaf), roots, controlPlaneID, nodeID, time.Now()) != nil {
				return ErrPeerDenied
			}
			return authorize(ctx, check, nodeID, leaf)
		})
		defer stop()
		next.ServeHTTP(w, r.WithContext(watch))
	})
}

type boundTransport struct {
	base *http.Transport
	endpoint AgentEndpoint
	nodeID string
	check PeerAuthorizer
}

// RoundTrip refuses other destinations before dialing and rechecks current
// peer authorization before returning a response, including on reused connections.
func (t *boundTransport) RoundTrip(r *http.Request) (*http.Response,error) {
	if r==nil || r.URL==nil || r.URL.Scheme!="https" || r.URL.User!=nil || r.URL.Opaque!="" || r.URL.Fragment!="" || (r.Host!="" && r.Host!=r.URL.Host) {
		return nil,ErrInvalidAgentEndpoint
	}
	target,err:=ParseAgentEndpoint((&url.URL{Scheme:r.URL.Scheme,Host:r.URL.Host}).String())
	if err!=nil || target.URL()!=t.endpoint.URL() || r.URL.Host!=(&url.URL{Host:net.JoinHostPort(t.endpoint.Address().String(), portString(t.endpoint))}).Host {
		return nil,ErrInvalidAgentEndpoint
	}
	resp,err:=t.base.RoundTrip(r)
	if err!=nil{return nil,err}
	if resp.TLS==nil || authorize(r.Context(),t.check,t.nodeID,peerLeaf(*resp.TLS))!=nil {
		resp.Body.Close()
		return nil,ErrPeerDenied
	}
	return resp,nil
}

func portString(endpoint AgentEndpoint) string {
	u,_:=url.Parse(endpoint.URL())
	return u.Port()
}

// NewCoreHTTPClient pins the destination, disables environment proxies,
// redirects and connection reuse. It is a bounded MVP client for short
// request/response APIs, not a streaming or WebSocket transport.
func NewCoreHTTPClient(roots,cert,key []byte,controlPlaneID,nodeID string,endpoint AgentEndpoint,check PeerAuthorizer)(*http.Client,error){
	cfg,err:=NewCoreTLSConfig(roots,cert,key,controlPlaneID,nodeID,endpoint,check)
	if err!=nil{return nil,err}
	host:=net.JoinHostPort(endpoint.Address().String(),portString(endpoint))
	dialer:=&net.Dialer{Timeout:5*time.Second}
	base:=&http.Transport{
		TLSClientConfig:cfg,
		DialContext:func(ctx context.Context,network,address string)(net.Conn,error){
			if address!=host {return nil,ErrInvalidAgentEndpoint}
			return dialer.DialContext(ctx,"tcp",host)
		},
		DisableKeepAlives:true,
		TLSHandshakeTimeout:8*time.Second,
		ResponseHeaderTimeout:35*time.Second,
		MaxConnsPerHost:8,
		MaxResponseHeaderBytes:64<<10,
	}
	return &http.Client{Transport:&boundTransport{base:base,endpoint:endpoint,nodeID:nodeID,check:check},Timeout:20*time.Second,
		CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}},nil
}


// NewCoreStreamingHTTPClient retains the pinned, node-scoped mTLS transport
// but lets the incoming Core request context control long uploads/downloads.
func NewCoreStreamingHTTPClient(roots,cert,key []byte,controlPlaneID,nodeID string,endpoint AgentEndpoint,check PeerAuthorizer)(*http.Client,error){
	client,err:=NewCoreHTTPClient(roots,cert,key,controlPlaneID,nodeID,endpoint,check)
	if err!=nil{return nil,err}
	client.Timeout=0
	if bound,ok:=client.Transport.(*boundTransport);ok{bound.base.ResponseHeaderTimeout=10*time.Minute}
	return client,nil
}

// CloseIdleConnections lets the owning client release pooled connections.
func (t *boundTransport) CloseIdleConnections() {
	t.base.CloseIdleConnections()
}

// NewPooledCoreStreamingHTTPClient allows reuse within a single pinned Agent
// identity. The caller must check current registry state before each request.
func NewPooledCoreStreamingHTTPClient(roots, cert, key []byte, controlPlaneID, nodeID string, endpoint AgentEndpoint, fingerprint string, check PeerAuthorizer) (*http.Client, error) {
	if check == nil {
		return nil, ErrPeerDenied
	}
	client, err := NewCoreStreamingHTTPClient(roots, cert, key, controlPlaneID, nodeID, endpoint, func(ctx context.Context, id, presented string) error {
		if presented != fingerprint {
			return ErrPeerDenied
		}
		return check(ctx, id, presented)
	})
	if err != nil {
		return nil, err
	}
	base := client.Transport.(*boundTransport).base
	base.DisableKeepAlives = false
	base.MaxConnsPerHost = 0
	base.MaxIdleConnsPerHost = 4
	base.IdleConnTimeout = 30 * time.Second
	return client, nil
}
