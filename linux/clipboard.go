package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	clipboardTextLimit  = 16 << 20
	clipboardImageLimit = 20 << 20
)

// Hold the lock during desktop I/O, never while sending a frame over the network.
// Retain a fingerprint rather than the previous clipboard contents.
type clipboard struct {
	reader, writer string
	wayland        bool
	mu             sync.Mutex
	last           [32]byte
	initialized    bool
}

func newClipboard(backend string) (*clipboard, error) {
	if backend != "auto" && backend != "wayland" && backend != "x11" {
		return nil, errors.New("clipboard backend must be auto, wayland or x11")
	}
	if backend != "x11" && os.Getenv("WAYLAND_DISPLAY") != "" {
		read, rerr := exec.LookPath("wl-paste")
		write, werr := exec.LookPath("wl-copy")
		if rerr == nil && werr == nil {
			return &clipboard{reader: read, writer: write, wayland: true}, nil
		}
	}
	if backend != "wayland" && os.Getenv("DISPLAY") != "" {
		if path, err := exec.LookPath("xclip"); err == nil {
			return &clipboard{reader: path, writer: path}, nil
		}
	}
	return nil, errors.New("clipboard unavailable: run in a desktop session with wl-clipboard (Wayland) or xclip (X11)")
}

// The clipboard owner controls how much data it offers. Stop reading at the
// wire limit instead of letting a large selection fill the client's memory.
type clipBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *clipBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("clipboard data exceeds limit")
	}
	return b.buf.Write(p)
}

func clipCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = 250 * time.Millisecond
	// The helpers need the desktop session environment, never a relay key.
	cmd.Env = []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CROSSSYNC_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	return cmd
}

func (c *clipboard) read(ctx context.Context, target string, limit int) ([]byte, error) {
	args := []string{"-selection", "clipboard", "-out", "-target", target}
	if c.wayland {
		args = []string{"--no-newline", "--type", target}
		if target == "TARGETS" {
			args = []string{"--list-types"}
		}
	}
	cmd := clipCommand(ctx, c.reader, args...)
	out := clipBuffer{limit: limit}
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

var clipImages = []string{"image/png", "image/jpeg", "image/gif", "image/bmp"}

func clipTarget(types []byte) (byte, string) {
	offered := strings.Fields(string(types))
	for _, t := range offered {
		if strings.EqualFold(t, "x-kde-passwordManagerHint") {
			return 0, ""
		}
	}
	for _, mime := range clipImages {
		if slices.Contains(offered, mime) {
			return 0x03, mime
		}
	}
	for _, want := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING"} {
		for _, t := range offered {
			if strings.EqualFold(t, want) {
				return 0x02, t
			}
		}
	}
	return 0, ""
}

func clipSecret(text []byte) bool {
	if bytes.Contains(text, []byte("CROSSSYNC_LOGIN_KEY")) {
		return true
	}
	trimmed := bytes.TrimSpace(text)
	if len(trimmed) != 64 {
		return false
	}
	var key [32]byte
	_, err := hex.Decode(key[:], trimmed)
	return err == nil
}

func (c *clipboard) sample(parent context.Context) (byte, []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()

	types, err := c.read(ctx, "TARGETS", 64<<10)
	if err != nil {
		// Both helpers exit unsuccessfully when there is no clipboard owner.
		// Never reset the echo guard for a temporarily unavailable selection.
		if ctx.Err() == nil {
			c.initialized = true
		}
		return 0, nil
	}
	kind, target := clipTarget(types)
	if kind == 0 {
		c.initialized = true
		return 0, nil
	}
	limit := clipboardTextLimit
	if kind == 0x03 {
		limit = clipboardImageLimit
	}
	data, err := c.read(ctx, target, limit)
	if err != nil || len(data) == 0 {
		return 0, nil
	}
	if kind == 0x03 {
		payload := make([]byte, 1+len(target)+len(data))
		payload[0] = byte(len(target))
		copy(payload[1:], target)
		copy(payload[1+len(target):], data)
		data = payload
	} else if !utf8.Valid(data) || clipSecret(data) {
		c.initialized = true
		return 0, nil
	}
	hash := sha256.Sum256(data)
	changed := c.initialized && c.last != hash
	c.last, c.initialized = hash, true
	if !changed {
		return 0, nil
	}
	return kind, data
}

func (c *clipboard) run(ctx context.Context, send func(kind byte, data []byte) error) error {
	c.mu.Lock()
	c.initialized = false // re-baseline after each reconnect
	c.mu.Unlock()
	tick := time.NewTicker(800 * time.Millisecond)
	defer tick.Stop()
	for {
		kind, data := c.sample(ctx)
		if kind != 0 && ctx.Err() == nil {
			if err := send(kind, data); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (c *clipboard) receive(parent context.Context, kind byte, data []byte) error {
	target, body := "UTF8_STRING", data
	if c.wayland {
		target = "text/plain;charset=utf-8"
	}
	switch kind {
	case 0x02:
		if len(data) > clipboardTextLimit || !utf8.Valid(data) {
			return errors.New("invalid clipboard text")
		}
	case 0x03:
		if len(data) < 2 || int(data[0])+1 >= len(data) {
			return errors.New("invalid clipboard image")
		}
		start := 1 + int(data[0])
		target, body = string(data[1:start]), data[start:]
		if !slices.Contains(clipImages, target) || len(body) > clipboardImageLimit {
			return errors.New("unsupported clipboard image")
		}
	default:
		return errors.New("invalid clipboard frame type")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	args := []string{"-selection", "clipboard", "-in", "-target", target}
	if c.wayland {
		args = []string{"--type", target}
	}
	cmd := clipCommand(ctx, c.writer, args...)
	cmd.Stdin = bytes.NewReader(body)
	// Leave stdout/stderr on /dev/null. Clipboard owners fork into the
	// background, so waiting on an inherited output pipe would hang here.
	if err := cmd.Run(); err != nil {
		return errors.New("could not write the desktop clipboard")
	}
	c.last, c.initialized = sha256.Sum256(data), true
	return nil
}
