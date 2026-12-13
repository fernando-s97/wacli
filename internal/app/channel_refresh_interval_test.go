package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
)

func TestSyncFollowRefreshesChannelsOnInterval(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	jid := channelJID("7")
	f.news[jid] = channelMeta(jid, "Ticker", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOff})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.Sync(ctx, SyncOptions{
			Mode:                SyncModeFollow,
			RefreshChannels:     true,
			ChannelRefreshEvery: 10 * time.Millisecond,
		})
		done <- err
	}()

	// The connect-time refresh plus at least two interval refreshes.
	deadline := time.After(10 * time.Second)
	for f.newsletterListCallCount() < 3 {
		select {
		case err := <-done:
			t.Fatalf("Sync returned early: %v", err)
		case <-deadline:
			t.Fatalf("channel refreshes = %d, want at least 3", f.newsletterListCallCount())
		case <-time.After(5 * time.Millisecond):
		}
	}

	// The interval keeps following the owner's mute on the same connection.
	f.mu.Lock()
	f.news[jid] = channelMeta(jid, "Ticker", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOn})
	f.mu.Unlock()
	yes := true
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c, err := a.db.GetChat(jid.String()); err == nil && c.ChannelMuted != nil && *c.ChannelMuted == yes {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("interval refresh never stored the new mute state")
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Sync did not stop after cancel")
	}
	stopped := f.newsletterListCallCount()
	time.Sleep(60 * time.Millisecond)
	if got := f.newsletterListCallCount(); got != stopped {
		t.Fatalf("channel refresh kept running after Sync returned: %d -> %d", stopped, got)
	}
}

func TestSyncOnceIgnoresChannelRefreshInterval(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Sync(ctx, SyncOptions{
		Mode:                SyncModeOnce,
		IdleExit:            100 * time.Millisecond,
		RefreshChannels:     true,
		ChannelRefreshEvery: time.Millisecond,
	}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := f.newsletterListCallCount(); got != 1 {
		t.Fatalf("one-shot sync refreshed channels %d times, want 1", got)
	}
}

func TestSyncFollowChannelRefreshFailureOnlyWarns(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	f.getSubscribedNewslettersErr = errors.New("channels offline")
	a.wa = f

	raw := captureStderr(t, func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := a.Sync(ctx, SyncOptions{
				Mode:                SyncModeFollow,
				RefreshChannels:     true,
				ChannelRefreshEvery: 10 * time.Millisecond,
			})
			done <- err
		}()
		for deadline := time.Now().Add(10 * time.Second); f.newsletterListCallCount() < 3; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("failing refresh was not retried on the interval")
			}
		}
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Sync: %v", err)
		}
	})
	if n := strings.Count(raw, "warning: failed to refresh channels: channels offline\n"); n < 3 {
		t.Fatalf("got %d refresh_channels_failed warnings, want at least 3 in:\n%q", n, raw)
	}
}
