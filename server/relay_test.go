package main

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrossPlatformToken(t *testing.T) {
	// Same public test vector as Android's PairingCredentialTest.
	key, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	pin := strings.Repeat("ab", 32)
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	token := "9bf5eaf872f9645adc424a5526e898eced0cfd711f7853f8cf23ad104fe30f1b"
	if !validToken(key, pin, id, token) || validToken(key, pin, id+"0", token) ||
		validToken(key, strings.Repeat("cd", 32), id, token) || validToken(key, pin, id, token[:62]) {
		t.Fatal("device or certificate binding failed")
	}
	key[0]++
	if validToken(key, pin, id, token) {
		t.Fatal("old token accepted after key rotation")
	}
}

func TestIdentityPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.pem")
	_, pin, err := identity(path, true)
	if err != nil || len(pin) != 64 {
		t.Fatalf("create: %v", err)
	}
	_, again, err := identity(path, true)
	if err != nil || pin != again {
		t.Fatal("pin changed on restart")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := identity(path, true); err == nil {
		t.Fatal("silently replaced a broken identity")
	}
}

func TestLoginBoundary(t *testing.T) {
	var b bytes.Buffer
	for _, f := range []frame{{kind: clipText, data: []byte("hello")}, {kind: fileChunk}, {kind: ping}} {
		b.Reset()
		if err := f.write(&b); err != nil {
			t.Fatal(err)
		}
		if _, err := readFrame(&b, true); err == nil {
			t.Fatal("pre-login frame accepted")
		}
	}
	for _, f := range []frame{{kind: handshake}, {kind: fileMeta, flags: 1}, {kind: clipImage, data: []byte{255}}, {kind: fileChunk, data: make([]byte, 65537)}, {kind: deviceList}} {
		b.Reset()
		if err := f.write(&b); err != nil {
			t.Fatal(err)
		}
		if _, err := readFrame(&b, false); err == nil {
			t.Fatal("invalid frame accepted")
		}
	}
}

func TestLimitBySource(t *testing.T) {
	l := limiter{records: make(map[string]failure)}
	for i := 0; i < 10; i++ {
		l.failed("one")
	}
	if !l.blocked("one") || l.blocked("another") {
		t.Fatal("incorrect per-IP throttling")
	}
}
