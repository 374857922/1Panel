package fleet

import (
	"errors"
	"net/http"
	"sync"
	"time"
)

var ErrCircuitOpen = errors.New("Fleet node circuit is open")

// CircuitBreaker tracks failures for one node identity across transport refreshes.
type CircuitBreaker struct {
	OnTransition func(open bool)

	mu       sync.Mutex
	failures int
	until    time.Time
	probing  bool
	epoch    uint64
}

// CircuitTransport permits one recovery attempt after a node's cooldown.
type CircuitTransport struct {
	Transport http.RoundTripper
	Breaker   *CircuitBreaker
}

const circuitFailureLimit = 3
const circuitCooldown = 15 * time.Second

func (t *CircuitTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b := t.Breaker
	b.mu.Lock()
	probe := !b.until.IsZero()
	if probe && (time.Now().Before(b.until) || b.probing) {
		b.mu.Unlock()
		return nil, ErrCircuitOpen
	}
	b.probing = probe
	epoch := b.epoch
	b.mu.Unlock()

	resp, err := t.Transport.RoundTrip(r)
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return resp, err
	}
	if r.Context().Err() != nil || errors.Is(err, ErrPeerDenied) || errors.Is(err, ErrInvalidAgentEndpoint) {
		b.probing = false
		return resp, err
	}
	if err == nil {
		b.failures = 0
		if probe {
			b.transition(false)
		}
	} else {
		b.failures++
		if probe || b.failures >= circuitFailureLimit {
			b.transition(true)
		}
	}
	return resp, err
}

func (b *CircuitBreaker) transition(open bool) {
	wasOpen := !b.until.IsZero()
	b.epoch++
	b.probing = false
	b.until = time.Time{}
	if open {
		b.until = time.Now().Add(circuitCooldown)
	}
	if open != wasOpen && b.OnTransition != nil {
		b.OnTransition(open)
	}
}

func (t *CircuitTransport) CloseIdleConnections() {
	if transport, ok := t.Transport.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}
