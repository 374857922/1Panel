package fleet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type circuitTestTransport func(*http.Request) (*http.Response, error)

func (f circuitTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCircuitOpensAndRecovers(t *testing.T) {
	connectionErr := errors.New("dial failed")
	calls := 0
	var transitions []bool
	transport := &CircuitTransport{
		Transport: circuitTestTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls <= circuitFailureLimit {
				return nil, connectionErr
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
		Breaker: &CircuitBreaker{OnTransition: func(open bool) { transitions = append(transitions, open) }},
	}
	request, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(request.Context())
	cancel()
	for range circuitFailureLimit {
		transport.RoundTrip(request.WithContext(cancelled))
	}
	if len(transitions) != 0 {
		t.Fatal("caller cancellations opened the circuit")
	}
	calls = 0
	for range circuitFailureLimit {
		if _, err := transport.RoundTrip(request); !errors.Is(err, connectionErr) {
			t.Fatalf("expected underlying failure, got %v", err)
		}
	}
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrCircuitOpen) || calls != circuitFailureLimit {
		t.Fatalf("open circuit made an upstream request: %v", err)
	}
	transport.Breaker.until = time.Now().Add(-time.Second)
	resp, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(transitions) != 2 || !transitions[0] || transitions[1] {
		t.Fatalf("unexpected transitions: %v", transitions)
	}
}
