package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/openclaw/wacli/internal/store"
)

func TestChatsShowAndListJSONReportChannelMuted(t *testing.T) {
	storeDir := t.TempDir()
	db, err := store.Open(filepath.Join(storeDir, "wacli.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, jid := range []string{"1@newsletter", "2@newsletter", "3@newsletter"} {
		if err := db.UpsertChat(jid, "newsletter", jid, time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetChatChannelMuted("2@newsletter", false); err != nil {
		t.Fatal(err)
	}
	if err := db.SetChatChannelMuted("3@newsletter", true); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	want := map[string]any{"1@newsletter": nil, "2@newsletter": false, "3@newsletter": true}
	check := func(source, jid string, raw map[string]any) {
		t.Helper()
		got, present := raw["channel_muted"]
		if !present || got != want[jid] {
			t.Fatalf("%s %s channel_muted = %v (present=%v), want %v", source, jid, got, present, want[jid])
		}
		if raw["muted_until"] != float64(0) {
			t.Fatalf("%s %s muted_until = %v, channel mute must not change it", source, jid, raw["muted_until"])
		}
	}

	for jid := range want {
		cmd := newChatsShowCmd(&rootFlags{storeDir: storeDir, readOnly: true, asJSON: true})
		cmd.SetArgs([]string{"--jid", jid})
		stdout := captureRootStdout(t, func() {
			if err := cmd.Execute(); err != nil {
				t.Fatalf("chats show %s: %v", jid, err)
			}
		})
		var res struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(stdout), &res); err != nil {
			t.Fatalf("unmarshal %q: %v", stdout, err)
		}
		check("show", jid, res.Data)
	}

	cmd := newChatsListCmd(&rootFlags{storeDir: storeDir, readOnly: true, asJSON: true})
	stdout := captureRootStdout(t, func() {
		if err := cmd.Execute(); err != nil {
			t.Fatalf("chats list: %v", err)
		}
	})
	var res struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", stdout, err)
	}
	if len(res.Data) != len(want) {
		t.Fatalf("chats list returned %d rows, want %d", len(res.Data), len(want))
	}
	for _, row := range res.Data {
		jid, _ := row["jid"].(string)
		check("list", jid, row)
	}
}
