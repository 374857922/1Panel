package fleet

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestWatchAuthorizationCancelsWhenCredentialIsDenied(t *testing.T) {
	var denied atomic.Bool
	watch, stop := WatchAuthorization(context.Background(), 10*time.Millisecond, func(context.Context) error {
		if denied.Load() {
			return ErrPeerDenied
		}
		return nil
	})
	defer stop()
	if watch.Err() != nil {
		t.Fatal("request canceled before revocation")
	}
	denied.Store(true)
	select {
	case <-watch.Done():
	case <-time.After(time.Second):
		t.Fatal("revoked request was not canceled")
	}
}
