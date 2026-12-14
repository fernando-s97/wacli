//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSecret = "fake-hmac-secret-123"

func writeSecretFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSyncCommandWebhookSecretFile(t *testing.T) {
	good := writeSecretFile(t, testSecret+"\n", 0o600)
	loose := writeSecretFile(t, testSecret, 0o644)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"mutually exclusive", []string{"--webhook", "https://example.test/h", "--webhook-secret", "x", "--webhook-secret-file", good}, "mutually exclusive"},
		{"exclusive even with empty secret", []string{"--webhook", "https://example.test/h", "--webhook-secret", "", "--webhook-secret-file", good}, "mutually exclusive"},
		{"requires webhook", []string{"--webhook-secret-file", good}, "--webhook-secret-file requires --webhook"},
		{"empty path", []string{"--webhook", "https://example.test/h", "--webhook-secret-file", ""}, "needs a path"},
		{"loose mode", []string{"--webhook", "https://example.test/h", "--webhook-secret-file", loose}, "accessible by group or others"},
		// A readable secret passes validation, so the next check (stale threshold) is reached.
		{"valid file proceeds", []string{"--webhook", "https://example.test/h", "--webhook-secret-file", good, "--stale-threshold", "2m20s"}, "--stale-threshold must be less than"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newSyncCmd(&rootFlags{})
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Fatalf("error leaks secret: %v", err)
			}
		})
	}
}

func TestSyncHelpListsWebhookSecretFile(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	if !strings.Contains(cmd.UsageString(), "--webhook-secret-file") {
		t.Fatal("sync --help does not list --webhook-secret-file")
	}
}
