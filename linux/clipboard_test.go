package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Only run the commands in the test directory. Never inspect a user's clipboard.
func fakeClipboard(t *testing.T, backend string) (*clipboard, func(string, []byte)) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux clipboard helpers")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("FAKE_CLIP", dir)
	t.Setenv("CROSSSYNC_LOGIN_KEY", "never pass to helper")
	t.Setenv("DISPLAY", ":fake")
	t.Setenv("WAYLAND_DISPLAY", "")
	bins := []string{"xclip"}
	if backend == "wayland" {
		t.Setenv("WAYLAND_DISPLAY", "wayland-fake")
		bins = []string{"wl-copy", "wl-paste"}
	}
	const script = `#!/bin/sh
set -eu
cd "$FAKE_CLIP"
test -z "${CROSSSYNC_LOGIN_KEY:-}"
case "$*" in
    '--list-types'|'-selection clipboard -out -target TARGETS') /bin/cat type ;;
    '--no-newline --type '*|'-selection clipboard -out -target '*)
        test "${*##* }" = "$(/bin/cat type)"
        /bin/cat data ;;
    '--type '*|'-selection clipboard -in -target '*)
        printf '%s' "${*##* }" > type
        /bin/cat > data ;;
    *) exit 1 ;;
esac
`
	for _, bin := range bins {
		if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	c, err := newClipboard("auto")
	if err != nil || c.wayland != (backend == "wayland") {
		t.Fatalf("backend selection: %v", err)
	}
	return c, func(mime string, data []byte) {
		t.Helper()
		for name, payload := range map[string][]byte{"type": []byte(mime), "data": data} {
			if err := os.WriteFile(filepath.Join(dir, name), payload, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestClipboardChanges(t *testing.T) {
	for _, backend := range []string{"wayland", "x11"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			c, copyLocal := fakeClipboard(t, backend)
			expectSilent := func() {
				t.Helper()
				if kind, _ := c.sample(ctx); kind != 0 {
					t.Fatal("unexpected clipboard broadcast")
				}
			}
			copyLocal("UTF8_STRING", []byte("already present at startup"))
			expectSilent()
			plain := []byte("Hello 中文\n")
			copyLocal("text/plain", plain)
			if kind, got := c.sample(ctx); kind != 2 || !bytes.Equal(got, plain) {
				t.Fatal("lost local text or trailing newline")
			}
			expectSilent()
			for _, s := range []string{strings.Repeat("A1", 32), "export CROSSSYNC_LOGIN_KEY=private\n"} {
				copyLocal("UTF8_STRING", []byte(s))
				expectSilent()
			}
			if err := c.receive(ctx, 2, []byte("from phone")); err != nil {
				t.Fatal(err)
			}
			expectSilent()
			for _, mime := range clipImages {
				prefix := append([]byte{byte(len(mime))}, mime...)
				copyLocal(mime, []byte{0, 4, 250})
				if kind, got := c.sample(ctx); kind != 3 || !bytes.Equal(got, append(prefix, 0, 4, 250)) {
					t.Fatal("lost image or incorrect MIME prefix")
				}
				if err := c.receive(ctx, 3, append(prefix, 255, 0)); err != nil {
					t.Fatal(err)
				}
				expectSilent()
			}
		})
	}
}

func TestClipboardBoundaries(t *testing.T) {
	if kind, _ := clipTarget([]byte("text/plain\nx-kde-passwordManagerHint\n")); kind != 0 {
		t.Fatal("password manager hint ignored")
	}
	buf := clipBuffer{limit: 2}
	if _, err := buf.Write([]byte("abc")); err == nil || buf.buf.Len() != 0 {
		t.Fatal("oversized clipboard read")
	}
	c := &clipboard{}
	for _, data := range [][]byte{nil, {255, 0}, []byte("\x09image/png"), []byte("\x09image/svgX")} {
		if err := c.receive(t.Context(), 3, data); err == nil {
			t.Fatal("malformed image accepted")
		}
	}
}

func TestClipboardHelperCancellation(t *testing.T) {
	c, _ := fakeClipboard(t, "x11")
	if err := os.WriteFile(c.reader, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := c.run(ctx, func(byte, []byte) error { return nil }); err != context.DeadlineExceeded {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("hung clipboard helper blocked cancellation")
	}
}
