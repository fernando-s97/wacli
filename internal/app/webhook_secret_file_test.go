//go:build !windows

package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

func TestReadWebhookSecretFileStripsOnlyOneTrailingNewline(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"lf", "abc\n", "abc"},
		{"crlf", "abc\r\n", "abc"},
		{"no newline", "abc", "abc"},
		{"two lf", "abc\n\n", "abc\n"},
		{"spaces kept", " abc ", " abc "},
		{"spaces and lf", " abc \n", " abc "},
		{"leading newline kept", "\nabc\n", "\nabc"},
		{"tab kept", "abc\t\n", "abc\t"},
	} {
		for _, mode := range []os.FileMode{0o600, 0o400} {
			path := writeSecretFile(t, tc.content, mode)
			got, err := ReadWebhookSecretFile(path)
			if err != nil {
				t.Fatalf("%s mode %o: %v", tc.name, mode, err)
			}
			if got != tc.want {
				t.Fatalf("%s mode %o: got %q, want %q", tc.name, mode, got, tc.want)
			}
		}
	}
}

// TestWebhookSignatureFromSecretFile signs a fixed body with the secret read
// from a file through the real flag code path. The relay cross-check in the
// PR description verifies the same signature with the relay's verifier.
func TestWebhookSignatureFromSecretFile(t *testing.T) {
	path := os.Getenv("WACLI_CROSSCHECK_SECRET_FILE") // set by scripts/check-webhook-secret-relay.sh
	if path == "" {
		path = writeSecretFile(t, "fake-secret-123\n", 0o600)
	}
	secret, err := ReadWebhookSecretFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"ChatJID":"123@s.whatsapp.net","Text":"hello"}`)
	req, err := newSyncWebhookRequest(context.Background(), "https://example.test/hook", secret, "test", body)
	if err != nil {
		t.Fatal(err)
	}
	got := req.Header.Get("X-Wacli-Signature")
	mac := hmac.New(sha256.New, []byte("fake-secret-123"))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
	t.Logf("SIGNATURE %s", got)
}

func TestReadWebhookSecretFileFollowsSymlinkToRegularFile(t *testing.T) {
	target := writeSecretFile(t, testSecret, 0o600)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWebhookSecretFile(link)
	if err != nil || got != testSecret {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadWebhookSecretFileRejects(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{"empty", writeSecretFile(t, "", 0o600), "is empty"},
		{"newline only", writeSecretFile(t, "\n", 0o600), "is empty"},
		{"whitespace only", writeSecretFile(t, " \n\t", 0o600), "is empty"},
		{"too large", writeSecretFile(t, strings.Repeat(testSecret, 400), 0o600), "is larger than 4096 bytes"},
		{"group readable", writeSecretFile(t, testSecret, 0o640), "accessible by group or others"},
		{"world readable", writeSecretFile(t, testSecret, 0o604), "accessible by group or others"},
		{"directory", dir, "not a regular file"},
		{"fifo", fifo, "not a regular file"},
		{"device", "/dev/null", "not a regular file"},
		{"missing", filepath.Join(dir, "nope"), "cannot open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReadWebhookSecretFile(tc.path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
			if got != "" || strings.Contains(err.Error(), testSecret) {
				t.Fatalf("secret leaked: value %q, error %q", got, err)
			}
		})
	}
}
