package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeviceLogin(t *testing.T) {
	// Public test vector shared with Android and server/relay_test.go.
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	key := []byte("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	pin, err := normalizePin(strings.Repeat("AB:", 31) + "AB")
	if err != nil {
		t.Fatal(err)
	}
	token, err := deriveToken(key, pin, id)
	if err != nil || token != "9bf5eaf872f9645adc424a5526e898eced0cfd711f7853f8cf23ad104fe30f1b" {
		t.Fatal("incompatible relay token")
	}
	if _, err = deriveToken([]byte("123456"), pin, id); err == nil {
		t.Fatal("accepted a LAN code")
	}
	if _, err = normalizePin(pin[:32]); err == nil {
		t.Fatal("accepted partial fingerprint")
	}
	for _, host := range []string{"https://test", "example.org:0", ":45678", "domain:65536"} {
		if _, err = normalizeServer(host); err == nil {
			t.Fatal("invalid address accepted")
		}
	}
	if server, err := normalizeServer("::1"); err != nil || server != "[::1]:45678" {
		t.Fatal("IPv6 address error")
	}
	dir := t.TempDir()
	c := credentials{profile: profile{ID: id, Name: "Linux", Server: "localhost:45678", Fingerprint: pin}, Token: token}
	if err := saveProfile(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := readProfile(dir)
	if err != nil || got != c {
		t.Fatal("saved login failed")
	}
	public, _ := json.Marshal(got.profile)
	path := filepath.Join(dir, "profile.json")
	saved, _ := os.ReadFile(path)
	if bytes.Contains(saved, key) || bytes.Contains(public, []byte(token)) {
		t.Fatal("credential exposed")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = readProfile(dir); err == nil {
		t.Fatal("unsafe profile mode accepted")
	}
}

func TestPinnedCertificate(t *testing.T) {
	cert := &x509.Certificate{Raw: []byte("certificate"), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	digest := sha256.Sum256(cert.Raw)
	cfg := relayTLS(hex.EncodeToString(digest[:]))
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	if cfg.MinVersion != tls.VersionTLS12 || cfg.VerifyConnection(state) != nil {
		t.Fatal("valid pin rejected")
	}
	cert.NotAfter = time.Now().Add(-time.Minute)
	if !errors.Is(cfg.VerifyConnection(state), errExpired) {
		t.Fatal("expired certificate accepted")
	}
	cert.Raw = []byte("other")
	if !errors.Is(cfg.VerifyConnection(state), errPin) {
		t.Fatal("other certificate accepted")
	}
}

func TestRejectMalformedRelayFrames(t *testing.T) {
	for _, tc := range []struct {
		kind, flags byte
		size        uint64
	}{
		{2, 0, 1<<24 + 1}, {3, 0, 1 << 63}, {5, 0, 65537}, {14, 0, 65537}, {10, 0, 0}, {1, 0, 0}, {2, 1, 0}, {11, 0, 1}, {15, 0, 0},
	} {
		header := [17]byte{'C', 'R', 'S', 'Y', tc.kind, tc.flags}
		binary.BigEndian.PutUint64(header[6:14], tc.size)
		if _, err := readPacket(bytes.NewReader(header[:]), false); !errors.Is(err, errProtocol) {
			t.Fatal("unsafe header accepted", tc)
		}
	}
}
