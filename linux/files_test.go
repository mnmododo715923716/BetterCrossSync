package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const testFileTarget = "2dbb9259-f241-4c71-81f4-15255123b0bf"

func fileTestMeta(name string, payload []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(name)))
	b = append(b, name...)
	b = binary.BigEndian.AppendUint64(b, uint64(len(payload)))
	sum := sha256.Sum256(payload)
	return hex.AppendEncode(b, sum[:])
}

func fileTestNoop(byte, byte, []byte) error { return nil }

func TestFileRoundTrip(t *testing.T) {
	for _, size := range []int{0, 1, 65536, 131083} {
		dir := t.TempDir()
		dest := filepath.Join(dir, "downloads")
		src := filepath.Join(dir, "文档.bin")
		payload := bytes.Repeat([]byte{42}, size)
		if err := os.WriteFile(src, payload, 0600); err != nil {
			t.Fatal(err)
		}
		r := newFileReceiver(dest)
		for _, name := range []string{"文档.bin", "文档 (1).bin"} {
			var routed bool
			var saved string
			err := sendFile(t.Context(), src, testFileTarget, func(kind, flags byte, data []byte) error {
				if kind == 0x0f {
					var route struct {
						PC bool
						To []string
					}
					if json.Unmarshal(data, &route) != nil || route.PC || len(route.To) != 1 || route.To[0] != testFileTarget {
						t.Fatal("unexpected route")
					}
					routed = true
					return nil
				}
				if !routed || len(data) > 65536 {
					t.Fatal("missing route or oversized packet")
				}
				if kind == 0x04 && !bytes.Equal(data, fileTestMeta("文档.bin", payload)) {
					t.Fatal("invalid metadata")
				}
				var err error
				saved, err = r.handle(kind, flags, data, fileTestNoop)
				return err
			})
			if err != nil || saved != filepath.Join(dest, name) {
				t.Fatalf("size %d: saved %q, error %v", size, saved, err)
			}
			if got, err := os.ReadFile(saved); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("size %d: bad payload", size)
			}
		}
	}
}

func TestFileReceiverCleanup(t *testing.T) {
	dir := t.TempDir()
	r := newFileReceiver(dir)
	meta := fileTestMeta("item.txt", []byte("abc"))
	for _, tc := range []struct {
		kind, flags byte
		body        []byte
		wantErr     bool
	}{
		{0x05, 1, []byte("abc!"), true},
		{0x05, 1, []byte("ab"), true},
		{0x05, 1, []byte("bad"), true},
		{0x05, 0, []byte("abc"), true},
		{0x04, 0, meta, true},
		{0x0a, 0, append([]byte{0}, meta[len(meta)-64:]...), false},
		{0x05, 0, []byte("ab"), false},
	} {
		if _, err := r.handle(0x04, 0, meta, fileTestNoop); err != nil {
			t.Fatal(err)
		}
		if _, err := r.handle(tc.kind, tc.flags, tc.body, fileTestNoop); (err != nil) != tc.wantErr {
			t.Fatalf("unexpected error for kind %d: %v", tc.kind, err)
		}
		r.close() // also exercises disconnection mid-file
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("partial file left on disk")
		}
	}
}

func TestFileReceiverPaths(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "inbox")
	r := newFileReceiver(dst)
	for _, raw := range []string{"../../", "..", ".", "x\x00", string([]byte{0xff})} {
		if _, err := r.handle(0x04, 0, fileTestMeta(raw, nil), fileTestNoop); err == nil {
			t.Fatal("unsafe file name accepted")
		}
	}
	if _, err := r.handle(0x04, 0, fileTestMeta("../..\\child.txt", nil), fileTestNoop); err != nil {
		t.Fatal(err)
	}
	got, err := r.handle(0x05, 1, nil, fileTestNoop)
	if err != nil || got != filepath.Join(dst, "child.txt") {
		t.Fatalf("did not confine name: %q %v", got, err)
	}
	link := filepath.Join(dst, "link")
	if err := os.Symlink(got, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := sendFile(t.Context(), link, testFileTarget, fileTestNoop); err == nil {
		t.Fatal("followed symlink during send")
	}
	if _, err := r.handle(0x04, 0, fileTestMeta("link", []byte("a")), fileTestNoop); err != nil {
		t.Fatal(err)
	}
	saved, err := r.handle(0x05, 1, []byte("a"), fileTestNoop)
	if err != nil || saved != link+" (1)" {
		t.Fatalf("symlink target not protected: %q %v", saved, err)
	}
	if err := os.Symlink(dst, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	r = newFileReceiver(filepath.Join(dir, "alias", "subdir"))
	if _, err := r.handle(0x04, 0, fileTestMeta("x", nil), fileTestNoop); err == nil {
		t.Fatal("followed a directory symlink")
	}
}

func TestFileCancel(t *testing.T) {
	src := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(src, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := sendFile(t.Context(), src, "", fileTestNoop); err == nil {
		t.Fatal("accepted missing target")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cancelled bool
	err := sendFile(ctx, src, testFileTarget, func(kind, flags byte, data []byte) error {
		switch kind {
		case 0x04:
			cancel()
		case 0x0a:
			cancelled = len(data) == 65 && data[0] == 0
		case 0x05:
			t.Fatal("sent file after cancellation")
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || !cancelled {
		t.Fatal("missing sender cancellation")
	}
	r := newFileReceiver("")
	var refused bool
	_, err = r.handle(0x04, 0, fileTestMeta("empty", nil), func(kind, flags byte, data []byte) error {
		refused = kind == 0x0a && len(data) == 65 && data[0] == 1
		return nil
	})
	if err != nil || !refused {
		t.Fatal("missing receiver cancellation")
	}
}
