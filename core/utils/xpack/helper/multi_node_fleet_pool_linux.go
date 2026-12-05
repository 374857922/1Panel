//go:build linux && !xpack && !enterprise

package helper

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"gorm.io/gorm"
)

const (
	fleetProxyCacheSize = 128
	fleetProxyCacheTTL  = time.Minute
)

var fleetProxyClients = fleetProxyPool{entries: make(map[string]fleetProxyEntry)}

type fleetProxyPool struct {
	mu      sync.Mutex
	entries map[string]fleetProxyEntry
}

type fleetProxyKey struct {
	target registry.NativeProxyTarget
	db     *gorm.DB
	cp     string
	dir    string
}

type fleetProxyEntry struct {
	key      fleetProxyKey
	client   *http.Client
	endpoint fleet.AgentEndpoint
	expires  time.Time
}

type fleetProxyError struct {
	status  int
	message string
}

func (p *fleetProxyPool) client(ctx context.Context, db *gorm.DB, name string) (fleetProxyEntry, *fleetProxyError) {
	store := registry.NewManagement(db)
	target, err := store.GetNativeProxyTarget(ctx, name)
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			p.evict(name)
		}
		return fleetProxyEntry{}, &fleetProxyError{http.StatusForbidden, "Fleet node is not approved"}
	}
	if target.Fingerprint == "" {
		p.evict(name)
		return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet node certificate unavailable"}
	}
	key := fleetProxyKey{
		target: target, db: db,
		cp:  os.Getenv("1PANEL_FLEET_CONTROL_PLANE_ID"),
		dir: os.Getenv("1PANEL_FLEET_CA_DIR"),
	}
	previous, exists := p.entries[name]
	if exists && previous.key == key && now.Before(previous.expires) {
		return previous, nil
	}

	p.evict(name)
	entry, buildErr := buildFleetProxyEntry(ctx, store, key, now)
	if buildErr != nil {
		return fleetProxyEntry{}, buildErr
	}
	for name, entry := range p.entries {
		if !now.Before(entry.expires.Add(fleetProxyCacheTTL)) {
			p.evict(name)
		}
	}
	if len(p.entries) >= fleetProxyCacheSize {
		for name := range p.entries {
			p.evict(name)
			break
		}
	}
	breaker := &fleet.CircuitBreaker{OnTransition: func(open bool) { reportFleetCircuit(target.ID, open) }}
	if exists && previous.key == key {
		breaker = previous.client.Transport.(*fleet.CircuitTransport).Breaker
	}
	entry.client.Transport = &fleet.CircuitTransport{Transport: entry.client.Transport, Breaker: breaker}
	p.entries[name] = entry
	return entry, nil
}

func (p *fleetProxyPool) evict(name string) {
	if entry, ok := p.entries[name]; ok {
		entry.client.CloseIdleConnections()
		delete(p.entries, name)
	}
}

func buildFleetProxyEntry(ctx context.Context, store *registry.Management, key fleetProxyKey, now time.Time) (fleetProxyEntry, *fleetProxyError) {
	target := key.target
	ca, err := fleet.LoadStoredCA(key.dir, key.cp, now)
	if err != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusServiceUnavailable, "Fleet CA unavailable"}
	}
	roots := ca.CertificatePEM()
	credential, err := store.GetCertificate(ctx, target.ID)
	if err != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet node certificate unavailable"}
	}
	endpoint, err := fleet.ParseAgentEndpoint(target.Endpoint)
	if err != nil || endpoint.URL() != target.Endpoint ||
		fleet.VerifyAgentCertificate(credential.Certificate, roots, key.cp, target.ID, endpoint.Address(), now) != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet node certificate invalid"}
	}
	fingerprint, err := fleet.CertificateFingerprint(credential.Certificate)
	if err != nil || fingerprint != credential.Fingerprint || fingerprint != target.Fingerprint {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet node certificate changed"}
	}
	if _, err = fleet.PrepareCoreClient(key.dir, key.cp, target.ID, ca, now.UTC().Truncate(time.Second)); err != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusServiceUnavailable, "Fleet client credential unavailable"}
	}
	cert, privateKey, err := fleet.LoadCoreClient(key.dir, key.cp, target.ID, roots, now)
	if err != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusServiceUnavailable, "Fleet client credential unavailable"}
	}
	client, err := fleet.NewPooledCoreStreamingHTTPClient(roots, cert, privateKey, key.cp, target.ID, endpoint, fingerprint, store.AuthorizeAgentPeer)
	if err != nil {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusBadGateway, "Fleet transport unavailable"}
	}
	expires := now.Add(fleetProxyCacheTTL)
	// All three PEM blocks have already passed validation.
	for _, certificate := range [][]byte{roots, cert, credential.Certificate} {
		block, _ := pem.Decode(certificate)
		if block == nil {
			return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet certificate invalid"}
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet certificate invalid"}
		}
		if leaf.NotAfter.Before(expires) {
			expires = leaf.NotAfter
		}
	}
	if !time.Now().Before(expires) {
		return fleetProxyEntry{}, &fleetProxyError{http.StatusConflict, "Fleet certificate expired"}
	}
	return fleetProxyEntry{key: key, client: client, endpoint: endpoint, expires: expires}, nil
}
