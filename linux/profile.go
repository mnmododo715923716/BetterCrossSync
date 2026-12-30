package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"
)

var uuidPattern = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

type profile struct {
	Server      string `json:"server"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	ID          string `json:"id"`
}

type credentials struct {
	profile
	Token string `json:"token"`
}

func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "bettercrosssync")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return "", fmt.Errorf("use a private configuration directory owned by your account (mode 0700): %s", dir)
	}
	return dir, nil
}

// Login and logout must not replace a credential in use by the running client.
func lockProfile(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("this profile is in use; stop the running client first")
	}
	return f, nil
}

func normalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if net.ParseIP(s) != nil {
		return net.JoinHostPort(s, "45678"), nil
	}
	if !strings.Contains(s, ":") {
		s = net.JoinHostPort(s, "45678")
	}
	host, port, err := net.SplitHostPort(s)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/@?# ") || strings.IndexFunc(host, unicode.IsControl) >= 0 {
		return "", errors.New("expected hostname:port or [IPv6]:port (no URL scheme)")
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func normalizePin(pin string) (string, error) {
	pin = strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(pin, ":", "")), ""))
	if _, err := hex.DecodeString(pin); err != nil || len(pin) != 64 {
		return "", errors.New("expected the full 64-digit SHA-256 fingerprint from your relay")
	}
	return pin, nil
}

func readProfile(dir string) (credentials, error) {
	var c credentials
	path := filepath.Join(dir, "profile.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, errors.New("not signed in; run bettercrosssync login first")
	}
	if err != nil {
		return c, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return c, errors.New("unsafe profile file; use mode 0600 and check its owner")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if json.Unmarshal(raw, &c) != nil {
		return c, errors.New("cannot read profile; sign in again")
	}
	_, e1 := normalizeServer(c.Server)
	pin, e2 := normalizePin(c.Fingerprint)
	_, e3 := hex.DecodeString(c.Token)
	if e1 != nil || e2 != nil || pin != c.Fingerprint || e3 != nil || len(c.Token) != 64 || !uuidPattern.MatchString(c.ID) || !validName(c.Name) {
		return c, errors.New("invalid profile; sign in again")
	}
	return c, nil
}

func saveProfile(dir string, c credentials) error {
	f, err := os.CreateTemp(dir, ".login-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "profile.json"))
}

func newDeviceID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func deriveToken(raw []byte, pin, id string) (string, error) {
	raw = bytes.TrimSpace(raw)
	var key [32]byte
	defer clear(key[:])
	if len(raw) != 64 {
		return "", errors.New("enter the 64 hex digits of CROSSSYNC_LOGIN_KEY")
	}
	if _, err := hex.Decode(key[:], raw); err != nil {
		return "", errors.New("login key must be hexadecimal")
	}
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte("CrossSync-v2:" + pin + ":" + id))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func readSecret() ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "CROSSSYNC_LOGIN_KEY (hidden): ")
		raw, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return raw, err
	}
	line, err := bufio.NewReader(io.LimitReader(os.Stdin, 256)).ReadBytes('\n')
	if err == io.EOF && len(line) > 0 {
		err = nil
	}
	if len(line) >= 256 {
		return nil, errors.New("login key too long")
	}
	return line, err
}
