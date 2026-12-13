package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openclaw/wacli/internal/wa"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func runFollowSync(t *testing.T, a *App, opts SyncOptions) (cancel func(), done <-chan error) {
	t.Helper()
	ctx, cancelCtx := context.WithCancel(context.Background())
	t.Cleanup(cancelCtx)
	opts.Mode = SyncModeFollow
	opts.RefreshChannels = true
	ch := make(chan error, 1)
	go func() {
		_, err := a.Sync(ctx, opts)
		ch <- err
	}()
	return cancelCtx, ch
}

func waitForChannelRefreshes(t *testing.T, f *fakeWA, done <-chan error, want int) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for f.newsletterListCallCount() < want {
		select {
		case err := <-done:
			t.Fatalf("Sync returned early: %v", err)
		case <-deadline:
			t.Fatalf("channel refreshes = %d, want at least %d", f.newsletterListCallCount(), want)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func waitForSyncStop(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Sync: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Sync did not stop after cancel")
	}
}

func TestSyncFollowRefreshesChannelsAfterReconnect(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	jid := channelJID("7")
	f.news[jid] = channelMeta(jid, "Ticker", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOff})

	cancel, done := runFollowSync(t, a, SyncOptions{})
	waitForChannelRefreshes(t, f, done, 1)
	// Nothing but a reconnect triggers another refresh.
	time.Sleep(50 * time.Millisecond)
	if got := f.newsletterListCallCount(); got != 1 {
		t.Fatalf("refreshes before any reconnect = %d, want 1", got)
	}

	// The mute changed while the connection was down; the keepalive-stale and
	// Disconnected paths both end in the follow loop's reconnect.
	f.mu.Lock()
	f.news[jid] = channelMeta(jid, "Ticker", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOn})
	f.mu.Unlock()
	f.Disconnect()
	f.emit(&events.Disconnected{})
	waitForChannelRefreshes(t, f, done, 2)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		if c, err := a.db.GetChat(jid.String()); err == nil && c.ChannelMuted != nil && *c.ChannelMuted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reconnect refresh never stored the new mute state")
		}
	}

	// whatsmeow's own auto-reconnect reports only a Connected event.
	f.emit(&events.Connected{})
	waitForChannelRefreshes(t, f, done, 3)

	cancel()
	waitForSyncStop(t, done)
}

func TestSyncOnceRefreshesChannelsOnlyOnConnect(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Sync(ctx, SyncOptions{
		Mode:            SyncModeOnce,
		IdleExit:        100 * time.Millisecond,
		RefreshChannels: true,
	}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := f.newsletterListCallCount(); got != 1 {
		t.Fatalf("one-shot sync refreshed channels %d times, want 1", got)
	}
}

func TestSyncFollowRetriesFailedChannelRefreshUntilSuccess(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	var calls atomic.Int32
	f.newsletterListHook = func(context.Context) error {
		if calls.Add(1) <= 2 {
			return errors.New("channels offline")
		}
		return nil
	}

	var cancel func()
	var done <-chan error
	raw := captureStderr(t, func() {
		cancel, done = runFollowSync(t, a, SyncOptions{channelRefreshRetry: 5 * time.Millisecond})
		waitForChannelRefreshes(t, f, done, 3)
		// The third attempt succeeded: no further attempts.
		time.Sleep(50 * time.Millisecond)
		if got := f.newsletterListCallCount(); got != 3 {
			t.Fatalf("refreshes after success = %d, want 3", got)
		}
		cancel()
		waitForSyncStop(t, done)
	})
	if n := strings.Count(raw, "warning: failed to refresh channels: channels offline\n"); n != 2 {
		t.Fatalf("got %d refresh_channels_failed warnings, want 2 in:\n%q", n, raw)
	}
}

func TestChannelRefresherRetriesEverySixtySecondsUntilSuccess(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	if err := f.Connect(t.Context(), wa.ConnectOptions{}); err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	fail.Store(true)
	f.newsletterListHook = func(context.Context) error {
		if fail.Load() {
			return errors.New("channels offline")
		}
		return nil
	}

	synctest.Test(t, func(t *testing.T) {
		r := newChannelRefresher(a, 0)
		stop := r.start(t.Context(), false)
		r.trigger()
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 1 {
			t.Fatalf("calls after trigger = %d, want 1", got)
		}
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 1 {
			t.Fatalf("calls after 59s = %d, want 1 (retry is due after 60s)", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 2 {
			t.Fatalf("calls after 60s = %d, want 2", got)
		}
		// Still failing: it keeps retrying every 60s.
		time.Sleep(60 * time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 3 {
			t.Fatalf("calls after 120s = %d, want 3", got)
		}
		fail.Store(false)
		time.Sleep(60 * time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 4 {
			t.Fatalf("calls after recovery = %d, want 4", got)
		}
		// A success ends the retries; there is no periodic poll.
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 4 {
			t.Fatalf("calls after success = %d, want 4", got)
		}
		stop()
	})
}

func TestChannelRefresherStartsRetryingWhenTheConnectRefreshFailed(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	if err := f.Connect(t.Context(), wa.ConnectOptions{}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newChannelRefresher(a, 0)
		stop := r.start(t.Context(), true)
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 0 {
			t.Fatalf("calls before the retry is due = %d, want 0", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 1 {
			t.Fatalf("calls after 60s = %d, want 1", got)
		}
		stop()
	})
}

func TestChannelRefresherStopsRetryingWhenConnectionDrops(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	if err := f.Connect(t.Context(), wa.ConnectOptions{}); err != nil {
		t.Fatal(err)
	}
	f.getSubscribedNewslettersErr = errors.New("channels offline")
	synctest.Test(t, func(t *testing.T) {
		r := newChannelRefresher(a, 0)
		stop := r.start(t.Context(), false)
		r.trigger()
		synctest.Wait()
		f.Disconnect()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 1 {
			t.Fatalf("calls while disconnected = %d, want 1", got)
		}
		// The reconnect's Connected event starts a fresh refresh.
		f.getSubscribedNewslettersErr = nil
		if err := f.Connect(t.Context(), wa.ConnectOptions{}); err != nil {
			t.Fatal(err)
		}
		r.trigger()
		synctest.Wait()
		if got := f.newsletterListCallCount(); got != 2 {
			t.Fatalf("calls after reconnect = %d, want 2", got)
		}
		stop()
	})
}

func TestChannelRefresherNeverOverlapsAndCoalesces(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	var running, maxRunning atomic.Int32
	entered := make(chan struct{}, 8)
	release := make(chan struct{})
	f.newsletterListHook = func(ctx context.Context) error {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			m := maxRunning.Load()
			if n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}

	r := newChannelRefresher(a, 0)
	stop := r.start(t.Context(), false)
	defer stop()
	r.trigger()
	<-entered
	// A burst of reconnects while a refresh runs collapses into one more.
	for range 5 {
		r.trigger()
	}
	close(release)
	<-entered
	time.Sleep(50 * time.Millisecond)
	if got := f.newsletterListCallCount(); got != 2 {
		t.Fatalf("refreshes = %d, want 2 (the running one plus one coalesced)", got)
	}
	if got := maxRunning.Load(); got != 1 {
		t.Fatalf("concurrent refreshes = %d, want 1", got)
	}
}

func TestChannelRefresherTriggerNeverBlocks(t *testing.T) {
	r := newChannelRefresher(nil, 0)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for range 100 {
			r.trigger()
		}
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("trigger blocked with no worker running")
	}
}

func TestChannelRefresherStopsOnCancel(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	started := make(chan struct{})
	var once sync.Once
	f.newsletterListHook = func(ctx context.Context) error {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return ctx.Err()
	}

	r := newChannelRefresher(a, time.Millisecond)
	stop := r.start(t.Context(), false)
	r.trigger()
	<-started
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not interrupt an in-flight refresh")
	}
	time.Sleep(30 * time.Millisecond)
	if got := f.newsletterListCallCount(); got != 1 {
		t.Fatalf("refreshes after cancel = %d, want 1 and no retry or warning", got)
	}
}

func TestSyncFollowStopsChannelRefreshRetryOnCancel(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	f.getSubscribedNewslettersErr = errors.New("channels offline")
	a.wa = f

	raw := captureStderr(t, func() {
		cancel, done := runFollowSync(t, a, SyncOptions{channelRefreshRetry: 5 * time.Millisecond})
		waitForChannelRefreshes(t, f, done, 3)
		cancel()
		waitForSyncStop(t, done)
		stopped := f.newsletterListCallCount()
		time.Sleep(50 * time.Millisecond)
		if got := f.newsletterListCallCount(); got != stopped {
			t.Fatalf("channel refresh kept retrying after Sync returned: %d -> %d", stopped, got)
		}
	})
	if strings.Count(raw, "warning: failed to refresh channels: channels offline\n") < 3 {
		t.Fatalf("missing refresh_channels_failed warnings in:\n%q", raw)
	}
}
