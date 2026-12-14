package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// maxWebhookSecretFileSize caps the secret file so a wrong path cannot pull a
// large file into memory.
const maxWebhookSecretFileSize = 4 << 10

// ReadWebhookSecretFile reads the webhook HMAC secret from path once. It strips
// exactly one trailing "\n" or "\r\n" (what `echo` or an editor appends) and
// keeps every other byte, so the secret matches what a verifier reads from the
// same file. Errors never include the file content.
func ReadWebhookSecretFile(path string) (string, error) {
	// O_NONBLOCK keeps open from hanging on a FIFO; the fstat check below then
	// rejects it without ever reading.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("--webhook-secret-file: cannot open %s: %w", path, errors.Unwrap(err))
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("--webhook-secret-file: cannot stat %s: %w", path, errors.Unwrap(err))
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("--webhook-secret-file: %s is not a regular file", path)
	}
	// Windows has no meaningful Unix permission bits.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("--webhook-secret-file: %s is accessible by group or others (mode %04o); run chmod 600 on it", path, info.Mode().Perm())
	}
	if info.Size() > maxWebhookSecretFileSize {
		return "", fmt.Errorf("--webhook-secret-file: %s is larger than %d bytes", path, maxWebhookSecretFileSize)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxWebhookSecretFileSize+1))
	if err != nil {
		return "", fmt.Errorf("--webhook-secret-file: cannot read %s: %w", path, errors.Unwrap(err))
	}
	if len(data) > maxWebhookSecretFileSize {
		return "", fmt.Errorf("--webhook-secret-file: %s is larger than %d bytes", path, maxWebhookSecretFileSize)
	}
	secret := strings.TrimSuffix(string(data), "\n")
	secret = strings.TrimSuffix(secret, "\r")
	// A blank secret would make the webhook silently go unsigned.
	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("--webhook-secret-file: %s is empty", path)
	}
	return secret, nil
}
