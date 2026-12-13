package app

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"

	"github.com/openclaw/wacli/internal/out"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func channelJID(user string) types.JID {
	return types.JID{User: user, Server: types.NewsletterServer}
}

func channelMeta(jid types.JID, name string, viewer *types.NewsletterViewerMetadata) *types.NewsletterMetadata {
	return &types.NewsletterMetadata{
		ID:         jid,
		ThreadMeta: types.NewsletterThreadMetadata{Name: types.NewsletterText{Text: name}},
		ViewerMeta: viewer,
	}
}

func wantChannelMuted(t *testing.T, a *App, jid types.JID, want *bool) {
	t.Helper()
	c, err := a.db.GetChat(jid.String())
	if err != nil {
		t.Fatalf("GetChat %s: %v", jid, err)
	}
	switch {
	case want == nil && c.ChannelMuted != nil:
		t.Fatalf("%s channel_muted = %v, want unknown", jid, *c.ChannelMuted)
	case want != nil && c.ChannelMuted == nil:
		t.Fatalf("%s channel_muted unknown, want %v", jid, *want)
	case want != nil && *c.ChannelMuted != *want:
		t.Fatalf("%s channel_muted = %v, want %v", jid, *c.ChannelMuted, *want)
	}
	if c.MutedUntil != 0 {
		t.Fatalf("%s muted_until = %d, channel mute must not touch the app-state mute", jid, c.MutedUntil)
	}
}

func TestRefreshNewslettersStoresChannelMute(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	yes, no := true, false

	muted, unmuted := channelJID("1"), channelJID("2")
	noViewer, unknownState, unknownKept := channelJID("3"), channelJID("4"), channelJID("5")
	f.news[muted] = channelMeta(muted, "Muted", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOn})
	f.news[unmuted] = channelMeta(unmuted, "Unmuted", &types.NewsletterViewerMetadata{Mute: types.NewsletterMuteOff})
	f.news[noViewer] = channelMeta(noViewer, "No viewer meta", nil)
	f.news[unknownState] = channelMeta(unknownState, "Unknown state", &types.NewsletterViewerMetadata{Mute: "paused"})
	f.news[unknownKept] = channelMeta(unknownKept, "Unknown keeps value", &types.NewsletterViewerMetadata{})
	if err := a.db.SetChatChannelMuted(unknownKept.String(), true); err != nil {
		t.Fatalf("SetChatChannelMuted: %v", err)
	}

	if err := a.refreshNewsletters(context.Background()); err != nil {
		t.Fatalf("refreshNewsletters: %v", err)
	}
	wantChannelMuted(t, a, muted, &yes)
	wantChannelMuted(t, a, unmuted, &no)
	wantChannelMuted(t, a, noViewer, nil)
	wantChannelMuted(t, a, unknownState, nil)
	wantChannelMuted(t, a, unknownKept, &yes)

	// A later refresh follows the owner changing the mute, and a missing
	// state does not erase what was learned.
	f.mu.Lock()
	f.news[muted].ViewerMeta.Mute = types.NewsletterMuteOff
	f.news[unmuted].ViewerMeta = nil
	f.mu.Unlock()
	if err := a.refreshNewsletters(context.Background()); err != nil {
		t.Fatalf("second refreshNewsletters: %v", err)
	}
	wantChannelMuted(t, a, muted, &no)
	wantChannelMuted(t, a, unmuted, &no)
}

func newMuteTestHandler(t *testing.T, a *App, f *fakeWA) {
	t.Helper()
	var messagesStored, lastEvent atomic.Int64
	handlerID, _ := a.addSyncEventHandler(
		context.Background(),
		SyncOptions{Mode: SyncModeFollow},
		&messagesStored,
		&lastEvent,
		make(chan struct{}, 1),
		make(chan struct{}, 1),
		make(chan staleReconnectRequest, 1),
		func(string, string) {},
		nil,
		nil,
		&syncPresence{},
		nil,
	)
	t.Cleanup(func() { f.RemoveEventHandler(handlerID) })
}

func TestNewsletterMuteChangeEventStoresChannelMute(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	newMuteTestHandler(t, a, f)
	yes, no := true, false
	jid := channelJID("42")

	f.emit(&events.NewsletterMuteChange{ID: jid, Mute: types.NewsletterMuteOn})
	wantChannelMuted(t, a, jid, &yes)

	f.emit(&events.NewsletterMuteChange{ID: jid, Mute: types.NewsletterMuteOff})
	wantChannelMuted(t, a, jid, &no)

	// A state WhatsApp did not define leaves the stored value alone.
	f.emit(&events.NewsletterMuteChange{ID: jid, Mute: types.NewsletterMuteState("paused")})
	wantChannelMuted(t, a, jid, &no)
}

func TestNewsletterMuteChangeIgnoresNonChannelJIDs(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	newMuteTestHandler(t, a, f)

	for _, jid := range []types.JID{
		{User: "15550000001", Server: types.DefaultUserServer},
		{User: "120363000000000000", Server: types.GroupServer},
	} {
		f.emit(&events.NewsletterMuteChange{ID: jid, Mute: types.NewsletterMuteOn})
		if _, err := a.db.GetChat(jid.String()); err == nil {
			t.Fatalf("mute change for %s created a chat row", jid)
		}
	}
}

func TestNewsletterMuteChangeWriteFailureWarns(t *testing.T) {
	a := newTestApp(t)
	f := newFakeWA()
	a.wa = f
	var eventsOut bytes.Buffer
	a.opts.Events = out.NewEventWriter(&eventsOut, true)
	newMuteTestHandler(t, a, f)

	if err := a.db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	f.emit(&events.NewsletterMuteChange{ID: channelJID("42"), Mute: types.NewsletterMuteOn})

	evt := findEventByName(t, eventsOut.String(), "warning")
	data, _ := evt["data"].(map[string]any)
	if data["code"] != "chat_state_store_failed" || data["kind"] != "channel_mute" {
		t.Fatalf("warning = %#v, want chat_state_store_failed for channel_mute", data)
	}
}
