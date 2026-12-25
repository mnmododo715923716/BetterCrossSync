package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	listenAddress = ":45678"
	identityFile  = "/state/identity.pem"
)

type failure struct {
	since, until time.Time
	count        int
}
type limiter struct {
	mu      sync.Mutex
	records map[string]failure
}

func (l *limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.records[ip].until)
}

func (l *limiter) failed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.records) >= 4096 {
		for addr, v := range l.records {
			if now.Sub(v.since) > time.Minute && now.After(v.until) {
				delete(l.records, addr)
			}
		}
		if len(l.records) >= 4096 {
			return
		}
	}
	f := l.records[ip]
	if now.Sub(f.since) > time.Minute {
		f = failure{since: now}
	}
	f.count++
	if f.count >= 10 {
		f.until = now.Add(30 * time.Second)
	}
	l.records[ip] = f
}

type server struct {
	hub
	limiter
	key     []byte
	pin     string
	tls     *tls.Config
	pending chan struct{}
}

func (s *server) accept(raw net.Conn, ip string) {
	conn := tls.Server(raw, s.tls)
	defer raw.Close()
	p := s.login(conn, ip)
	if p == nil {
		return
	}
	defer s.leave(p)
	defer p.stop()
	go p.writeLoop()
	for {
		conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		f, err := readFrame(conn, false)
		if err != nil || f.kind == disconnect || s.relay(p, f) != nil {
			return
		}
	}
}

type request struct {
	Version               int
	DeviceID, Name, Token string
}

type response struct {
	Accepted bool   `json:"accepted"`
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Relay    bool   `json:"relay"`
	Reason   string `json:"reason,omitempty"`
}

func (s *server) login(conn *tls.Conn, ip string) *peer {
	defer func() { <-s.pending }()
	conn.SetDeadline(time.Now().Add(12 * time.Second))
	if conn.Handshake() != nil {
		s.failed(ip)
		return nil
	}
	f, err := readFrame(conn, true)
	if err != nil {
		// A first-time Android connection only reads the certificate.
		if !errors.Is(err, io.EOF) {
			s.failed(ip)
		}
		return nil
	}
	var req request
	var p *peer
	reply := response{Name: "CrossSync Relay", Version: 2, Relay: true}
	switch {
	case json.Unmarshal(f.data, &req) != nil || req.Version != 2:
		reply.Reason = "unsupported_version"
	case !deviceID.MatchString(req.DeviceID) || !validToken(s.key, s.pin, req.DeviceID, req.Token):
		reply.Reason = "invalid_token"
	default:
		name := strings.TrimSpace(req.Name)
		if name == "" || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			name = "Device"
		}
		p = &peer{device: device{ID: req.DeviceID, Name: name}, conn: conn, queue: make(chan delivery, 64), done: make(chan struct{})}
		if !s.join(p) {
			reply.Reason = "server_full"
			p = nil
		} else {
			reply.Accepted = true
		}
	}
	err = jsonFrame(handshake, reply).write(conn)
	if p == nil {
		if reply.Reason != "server_full" {
			s.failed(ip)
		}
		conn.Close()
		return nil
	}
	if err != nil {
		p.stop()
		s.leave(p)
		return nil
	}
	conn.SetDeadline(time.Time{})
	return p
}

func (s *server) serve(listener net.Listener) error {
	for {
		raw, err := listener.Accept()
		if err != nil {
			return err
		}
		ip, _, _ := net.SplitHostPort(raw.RemoteAddr().String())
		if s.blocked(ip) {
			raw.Close()
			continue
		}
		select {
		case s.pending <- struct{}{}:
			go s.accept(raw, ip)
		default:
			raw.Close()
		}
	}
}

func run() error {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if mode != "serve" && mode != "healthcheck" && mode != "fingerprint" {
		return errors.New("usage: relay [serve|healthcheck|fingerprint]")
	}
	key, err := loginKey()
	if err != nil {
		return err
	}
	cert, pin, err := identity(identityFile, mode == "serve")
	if err != nil {
		return err
	}
	switch mode {
	case "fingerprint":
		fmt.Println(pin)
		return nil
	case "healthcheck":
		roots := x509.NewCertPool()
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return err
		}
		roots.AddCert(leaf)
		dialer := &net.Dialer{Timeout: 3 * time.Second}
		c, err := tls.DialWithDialer(dialer, "tcp", "127.0.0.1"+listenAddress, &tls.Config{
			MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "localhost",
		})
		if err != nil {
			return err
		}
		return c.Close()
	}
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return err
	}
	defer listener.Close()
	s := &server{
		hub:     hub{peers: make(map[string]*peer)},
		limiter: limiter{records: make(map[string]failure)},
		key:     key, pin: pin, pending: make(chan struct{}, 8),
		tls: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
	}
	log.Printf("CrossSync Relay listening on %s (TLS). Certificate SHA-256: %s", listenAddress, pin)
	return s.serve(listener)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
