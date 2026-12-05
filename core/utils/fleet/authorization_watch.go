package fleet

import (
	"context"
	"time"
)

// WatchAuthorization checks a previously authorized request until it completes
// or the authority denies it. The returned context cancels downstream I/O.
func WatchAuthorization(parent context.Context, interval time.Duration, check func(context.Context) error) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, done := context.WithTimeout(ctx, interval)
				err := check(checkCtx)
				done()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}
