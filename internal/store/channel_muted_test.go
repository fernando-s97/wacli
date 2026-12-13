package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

const channelMutedMigrationName = "chat channel_muted column"

func TestOpenMigratesChatChannelMutedColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wacli.db")

	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		);
		CREATE TABLE chats (
			jid TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			name TEXT,
			last_message_ts INTEGER,
			archived INTEGER NOT NULL DEFAULT 0,
			pinned INTEGER NOT NULL DEFAULT 0,
			muted_until INTEGER NOT NULL DEFAULT 0,
			unread INTEGER NOT NULL DEFAULT 0,
			unread_count INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO chats(jid, kind, name, muted_until) VALUES ('123@newsletter', 'newsletter', 'Old channel', -1);
	`); err != nil {
		_ = raw.Close()
		t.Fatalf("create old schema: %v", err)
	}
	for _, m := range schemaMigrations {
		if m.name == channelMutedMigrationName {
			continue
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, 1)`, m.version, m.name); err != nil {
			_ = raw.Close()
			t.Fatalf("mark migration %d: %v", m.version, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	cols, err := tableColumns(db.sql, "chats")
	if err != nil {
		t.Fatalf("tableColumns: %v", err)
	}
	if !cols["channel_muted"] {
		t.Fatalf("chats columns = %v, want channel_muted", cols)
	}
	old, err := db.GetChat("123@newsletter")
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if old.ChannelMuted != nil || !old.Muted() {
		t.Fatalf("migrated row = %+v, want channel_muted unknown and app-state mute kept", old)
	}
	if err := db.SetChatChannelMuted("123@newsletter", true); err != nil {
		t.Fatalf("SetChatChannelMuted: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Forget the migration: running it again must keep the column and its data.
	raw, err = sql.Open("sqlite3", path)
	if err != nil {
		t.Fatalf("reopen raw: %v", err)
	}
	if _, err := raw.Exec(`DELETE FROM schema_migrations WHERE name = ?`, channelMutedMigrationName); err != nil {
		_ = raw.Close()
		t.Fatalf("forget migration: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatalf("Open with migration replayed: %v", err)
	}
	defer db.Close()
	again, err := db.GetChat("123@newsletter")
	if err != nil {
		t.Fatalf("GetChat after replay: %v", err)
	}
	if again.ChannelMuted == nil || !*again.ChannelMuted {
		t.Fatalf("channel_muted after replay = %v, want true", again.ChannelMuted)
	}
}

func TestOpenRestoresChatChannelMutedColumnMissingDespiteVersionRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wacli.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// An interrupted or pre-release store: the version row exists, the column does not.
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`ALTER TABLE chats DROP COLUMN channel_muted`); err != nil {
		_ = raw.Close()
		t.Fatalf("drop column: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	cols, err := tableColumns(db.sql, "chats")
	if err != nil {
		t.Fatalf("tableColumns: %v", err)
	}
	if !cols["channel_muted"] {
		t.Fatalf("chats columns = %v, want channel_muted restored", cols)
	}
}

func TestOpenCreatesChatChannelMutedColumn(t *testing.T) {
	db := openTestDB(t)
	cols, err := tableColumns(db.sql, "chats")
	if err != nil {
		t.Fatalf("tableColumns: %v", err)
	}
	if !cols["channel_muted"] {
		t.Fatalf("fresh chats columns = %v, want channel_muted", cols)
	}
}

func TestChatChannelMutedIsSeparateFromAppStateMute(t *testing.T) {
	db := openTestDB(t)
	const jid = "123@newsletter"

	if err := db.UpsertChat(jid, "newsletter", "Launch Notes", time.Unix(100, 0)); err != nil {
		t.Fatalf("UpsertChat: %v", err)
	}
	c, err := db.GetChat(jid)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if c.ChannelMuted != nil {
		t.Fatalf("channel_muted before any write = %v, want nil", *c.ChannelMuted)
	}

	if err := db.SetChatChannelMuted(jid, true); err != nil {
		t.Fatalf("SetChatChannelMuted true: %v", err)
	}
	c, _ = db.GetChat(jid)
	if c.ChannelMuted == nil || !*c.ChannelMuted {
		t.Fatalf("channel_muted = %v, want true", c.ChannelMuted)
	}
	if c.MutedUntil != 0 || c.Muted() {
		t.Fatalf("channel mute leaked into muted_until: %+v", c)
	}

	// Ordinary chat writes must not forget or change the channel mute.
	if err := db.UpsertChat(jid, "newsletter", "Launch Notes 2", time.Unix(200, 0)); err != nil {
		t.Fatalf("UpsertChat again: %v", err)
	}
	if err := db.SetChatMutedUntil(jid, 0); err != nil {
		t.Fatalf("SetChatMutedUntil: %v", err)
	}
	c, _ = db.GetChat(jid)
	if c.ChannelMuted == nil || !*c.ChannelMuted {
		t.Fatalf("channel_muted after other writes = %v, want true", c.ChannelMuted)
	}

	if err := db.SetChatChannelMuted(jid, false); err != nil {
		t.Fatalf("SetChatChannelMuted false: %v", err)
	}
	c, _ = db.GetChat(jid)
	if c.ChannelMuted == nil || *c.ChannelMuted {
		t.Fatalf("channel_muted = %v, want false", c.ChannelMuted)
	}
}

func TestSetChatChannelMutedCreatesNewsletterRow(t *testing.T) {
	db := openTestDB(t)
	if err := db.SetChatChannelMuted("999@newsletter", true); err != nil {
		t.Fatalf("SetChatChannelMuted: %v", err)
	}
	c, err := db.GetChat("999@newsletter")
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if c.Kind != "newsletter" || c.ChannelMuted == nil || !*c.ChannelMuted {
		t.Fatalf("created chat = %+v", c)
	}
}

func TestChatChannelMutedJSONIsNullFalseTrue(t *testing.T) {
	db := openTestDB(t)
	for _, jid := range []string{"unknown@newsletter", "off@newsletter", "on@newsletter"} {
		if err := db.UpsertChat(jid, "newsletter", jid, time.Unix(100, 0)); err != nil {
			t.Fatalf("UpsertChat %s: %v", jid, err)
		}
	}
	if err := db.SetChatChannelMuted("off@newsletter", false); err != nil {
		t.Fatal(err)
	}
	if err := db.SetChatChannelMuted("on@newsletter", true); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"unknown@newsletter": "null",
		"off@newsletter":     "false",
		"on@newsletter":      "true",
	}
	check := func(source string, chats []Chat) {
		t.Helper()
		if len(chats) != len(want) {
			t.Fatalf("%s returned %d chats, want %d", source, len(chats), len(want))
		}
		for _, c := range chats {
			raw, err := json.Marshal(c)
			if err != nil {
				t.Fatalf("%s marshal %s: %v", source, c.JID, err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatalf("%s unmarshal %s: %v", source, c.JID, err)
			}
			got, ok := fields["channel_muted"]
			if !ok || string(got) != want[c.JID] {
				t.Fatalf("%s %s channel_muted = %s (present=%v), want %s in %s", source, c.JID, got, ok, want[c.JID], raw)
			}
		}
	}

	list, err := db.ListChatsFiltered(ChatListFilter{})
	if err != nil {
		t.Fatalf("ListChatsFiltered: %v", err)
	}
	check("list", list)

	var shown []Chat
	for jid := range want {
		c, err := db.GetChat(jid)
		if err != nil {
			t.Fatalf("GetChat %s: %v", jid, err)
		}
		shown = append(shown, c)
	}
	check("show", shown)

	old, err := db.ListChatsOlderThan(1)
	if err != nil {
		t.Fatalf("ListChatsOlderThan: %v", err)
	}
	check("cleanup", old)
}
