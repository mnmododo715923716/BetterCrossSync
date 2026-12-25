package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Compose provides just the value of CROSSSYNC_LOGIN_KEY as a secret file.
func loginKey() ([]byte, error) {
	data, err := os.ReadFile("/run/secrets/login_key")
	if errors.Is(err, os.ErrNotExist) {
		// Standalone docker run --env-file, or local development.
		data = []byte(os.Getenv("CROSSSYNC_LOGIN_KEY"))
	} else if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) != 32 || bytes.Equal(key, bytes.Repeat(key[:1], 32)) {
		return nil, errors.New("CROSSSYNC_LOGIN_KEY must be 32 random bytes encoded as 64 hex digits")
	}
	return key, nil
}

func validToken(key []byte, pin, id, token string) bool {
	provided, err := hex.DecodeString(token)
	if err != nil || len(provided) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("CrossSync-v2:" + pin + ":" + id))
	return hmac.Equal(mac.Sum(nil), provided)
}

// TLS is pinned by certificate, including on first login. Never silently
// replace an unreadable or damaged identity, which would change every pin.
func identity(path string, create bool) (tls.Certificate, string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && create {
		if err = createIdentity(path); err != nil {
			return tls.Certificate{}, "", err
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return tls.Certificate{}, "", err
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, "", err
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return tls.Certificate{}, "", errors.New("relay certificate is outside its validity period")
	}
	return cert, fmt.Sprintf("%x", sha256.Sum256(leaf.Raw)), nil
}

func createIdentity(path string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	leaf := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "CrossSync Relay"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0),
		DNSNames:    []string{"localhost"},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	data = append(data, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})...)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	return errors.Join(err, closeErr)
}
