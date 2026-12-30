package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	errPin      = errors.New("TLS certificate fingerprint mismatch; verify the relay before signing in again")
	errExpired  = errors.New("relay certificate is outside its validity period")
	errLogin    = errors.New("relay rejected login; check the key and sign in again")
	errProtocol = errors.New("invalid CrossSync v2 frame")
)

type packet struct {
	kind, flags byte
	data        []byte
}

func readPacket(r io.Reader, login bool) (packet, error) {
	var h [17]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return packet{}, err
	}
	f := packet{kind: h[4], flags: h[5]}
	if string(h[0:4]) != "CRSY" || h[14]|h[15]|h[16] != 0 || login != (f.kind == 1) || (f.flags != 0 && (f.kind != 5 || f.flags != 1)) {
		return packet{}, errProtocol
	}
	var limit uint64
	switch f.kind {
	case 1, 4, 5, 14:
		limit = 65536
	case 2:
		limit = 16 << 20
	case 3:
		limit = (20 << 20) + 256
	case 10:
		limit = 65
	case 11, 12, 13:
	default:
		return packet{}, errProtocol
	}
	size := binary.BigEndian.Uint64(h[6:14])
	if size > limit {
		return packet{}, errProtocol
	}
	f.data = make([]byte, size)
	if _, err := io.ReadFull(r, f.data); err != nil {
		return packet{}, err
	}
	if (f.kind == 10 && (size != 65 || f.data[0] > 1)) || (f.kind == 2 && !utf8.Valid(f.data)) {
		return packet{}, errProtocol
	}
	if f.kind == 3 && (size < 3 || f.data[0] == 0 || 1+int(f.data[0]) >= len(f.data) || len(f.data)-1-int(f.data[0]) > 20<<20) {
		return packet{}, errProtocol
	}
	return f, nil
}

type wire struct {
	net.Conn
	writeMu sync.Mutex
}

func (w *wire) send(kind, flags byte, data []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	header := [17]byte{'C', 'R', 'S', 'Y', kind, flags}
	binary.BigEndian.PutUint64(header[6:14], uint64(len(data)))
	w.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err := w.Write(header[:])
	if err == nil && len(data) > 0 {
		_, err = w.Write(data)
	}
	if err != nil {
		w.Close()
	}
	return err
}

// Relay identities are self-signed. Only the exact, pre-approved certificate
// is trusted, and it must be in date before any device data can leave.
func relayTLS(pin string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // Replace CA and hostname verification with the out-of-band pin below.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errPin
			}
			leaf := cs.PeerCertificates[0]
			digest := sha256.Sum256(leaf.Raw)
			if hex.EncodeToString(digest[:]) != pin {
				return errPin
			}
			now := time.Now()
			if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return errExpired
			}
			return nil
		},
	}
}

func connect(ctx context.Context, c credentials) (*wire, error) {
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: relayTLS(c.Fingerprint)}
	conn, err := d.DialContext(ctx, "tcp", c.Server)
	if err != nil {
		return nil, err
	}
	w := &wire{Conn: conn}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = w.authenticate(c); err != nil {
		conn.Close()
		return nil, err
	}
	return w, nil
}

func (w *wire) authenticate(c credentials) error {
	data, err := json.Marshal(map[string]any{"name": c.Name, "deviceId": c.ID, "version": 2, "token": c.Token})
	if err != nil {
		return err
	}
	if err = w.send(1, 0, data); err != nil {
		return err
	}
	w.SetReadDeadline(time.Now().Add(12 * time.Second))
	f, err := readPacket(w, true)
	if err != nil {
		return err
	}
	var reply struct {
		Accepted, Relay bool
		Version         int
		Reason          string
	}
	if json.Unmarshal(f.data, &reply) != nil || reply.Version != 2 || !reply.Relay {
		return fmt.Errorf("%w: expected a BetterCrossSync relay", errProtocol)
	}
	if !reply.Accepted {
		if reply.Reason == "server_full" {
			return errors.New("relay is full")
		}
		return errLogin
	}
	return nil
}
