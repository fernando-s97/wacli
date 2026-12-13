package app

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// channelRefreshRetryDelay is how long a failed channel refresh waits before
// it is tried again.
const channelRefreshRetryDelay = 60 * time.Second

// channelRefresher refreshes channel metadata (including each channel's own
// mute state) in follow mode: once per reconnect, and again after
// channelRefreshRetryDelay for as long as the last attempt failed and the
// connection is still up. A single goroutine runs the refreshes, so they never
// overlap, and triggers that arrive meanwhile coalesce into one more refresh.
type channelRefresher struct {
	app   *App
	delay time.Duration
	wake  chan struct{}
}

func newChannelRefresher(a *App, delay time.Duration) *channelRefresher {
	if delay <= 0 {
		delay = channelRefreshRetryDelay
	}
	return &channelRefresher{app: a, delay: delay, wake: make(chan struct{}, 1)}
}

// trigger asks for a refresh after a reconnect. It never blocks, so the event
// loop is safe to call it.
func (r *channelRefresher) trigger() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// start runs the refresher until ctx ends. failed says the refresh made while
// connecting failed, so the first retry is already due. The returned function
// stops the goroutine and waits for it.
func (r *channelRefresher) start(ctx context.Context, failed bool) (stop func()) {
	loopCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.loop(loopCtx, failed)
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

func (r *channelRefresher) loop(ctx context.Context, failed bool) {
	for {
		if failed {
			timer := time.NewTimer(r.delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-r.wake:
				// A reconnect: refresh now instead of waiting out the retry.
				timer.Stop()
			case <-timer.C:
				if !r.app.wa.IsConnected() {
					// The connection dropped. The next Connected event
					// triggers a fresh refresh.
					failed = false
					continue
				}
			}
		} else {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
			}
		}
		failed = !r.app.refreshChannels(ctx)
		if ctx.Err() != nil {
			return
		}
	}
}

// refreshChannels reports whether the refresh succeeded. It warns instead of
// failing: a channel refresh never stops sync. A refresh cut short by ctx
// counts as a failure without a warning.
func (a *App) refreshChannels(ctx context.Context) bool {
	err := a.refreshNewsletters(ctx)
	if err == nil {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	a.emitWarning(
		"refresh_channels_failed",
		fmt.Sprintf("warning: failed to refresh channels: %v", err),
		map[string]any{"error": err.Error()},
	)
	return false
}
