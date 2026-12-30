package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type status struct {
	Connected   bool     `json:"connected"`
	Devices     []device `json:"devices"`
	DownloadDir string   `json:"downloadDir"`
	Message     string   `json:"message"`
}
type client struct {
	mu      sync.Mutex
	current *session
	status  status
}

type session struct {
	*wire
	ctx        context.Context
	sending    sync.Mutex
	fileMu     sync.Mutex
	digest     string
	cancelFile context.CancelFunc
	pong       chan struct{}
}

func (c *client) update(s *session, devices []device, message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if devices == nil {
		devices = []device{}
	}
	c.status.Connected = s != nil
	c.status.Devices = devices
	c.status.Message = message
	c.current = s
}

// A PING after FILE_META gives the relay time to reject a busy or offline
// target before even a small file leaves. PONG is not a delivery receipt.
func (s *session) sendPath(path, id string) error {
	if !s.sending.TryLock() {
		return errors.New("another file is already being sent")
	}
	defer s.sending.Unlock()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	defer func() { s.fileMu.Lock(); s.cancelFile = nil; s.digest = ""; s.fileMu.Unlock() }()
	err := sendFile(ctx, path, id, func(kind, flags byte, data []byte) error {
		if kind != 4 {
			return s.send(kind, flags, data)
		}
		s.fileMu.Lock()
		s.digest = string(data[len(data)-64:])
		s.cancelFile = cancel
		s.fileMu.Unlock()
		if err := s.send(kind, flags, data); err != nil {
			return err
		}
		if err := s.send(11, 0, nil); err != nil {
			return err
		}
		select {
		case <-s.pong:
			return nil
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(30 * time.Second):
			s.Close()
			return errors.New("relay timed out while reserving the receiver")
		}
	})
	if errors.Is(err, context.Canceled) {
		return errors.New("transfer cancelled, peer unavailable or disconnected")
	}
	return err
}

func (c *client) readLoop(s *session, clip *clipboard) error {
	receiver := newFileReceiver(c.status.DownloadDir)
	defer receiver.close()
	for {
		s.SetReadDeadline(time.Now().Add(70 * time.Second))
		f, err := readPacket(s.Conn, false)
		if err != nil {
			return err
		}
		switch f.kind {
		case 0x0b:
			if err = s.send(12, 0, nil); err != nil {
				return err
			}
		case 0x0c:
			select {
			case s.pong <- struct{}{}:
			default:
			}
		case 0x0d:
			return errors.New("relay closed the session")
		case 0x0e:
			var list []device
			if json.Unmarshal(f.data, &list) != nil || len(list) > 12 {
				return errProtocol
			}
			for _, dev := range list {
				if !uuidPattern.MatchString(dev.ID) || !validName(dev.Name) {
					return errProtocol
				}
			}
			c.update(s, list, "Connected")
			log.Printf("Connected. %d other device(s) online.", len(list))
		case 2, 3:
			if clip != nil {
				if err = clip.receive(s.ctx, f.kind, f.data); err != nil && s.ctx.Err() == nil {
					log.Printf("Could not update the desktop clipboard: %v", err)
				}
			}
		case 4, 5, 10:
			if f.kind == 10 && f.data[0] == 1 {
				s.fileMu.Lock()
				if s.cancelFile != nil && strings.EqualFold(s.digest, string(f.data[1:])) {
					s.cancelFile()
				}
				s.fileMu.Unlock()
				continue
			}
			saved, err := receiver.handle(f.kind, f.flags, f.data, s.send)
			if err != nil {
				return err
			}
			if saved != "" {
				log.Printf("Received and verified %q", saved)
			}
		}
	}
}

func (c *client) live(ctx context.Context, w *wire, clip *clipboard) error {
	active, cancel := context.WithCancel(ctx)
	s := &session{wire: w, ctx: active, pong: make(chan struct{}, 1)}
	stop := context.AfterFunc(active, func() { w.Close() })
	defer stop()
	defer w.Close()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	var clipErr = make(chan error, 1)
	if clip != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := clip.run(active, func(k byte, data []byte) error { return w.send(k, 0, data) })
			if err != nil && active.Err() == nil {
				clipErr <- err
				w.Close()
			}
		}()
	}
	err := c.readLoop(s, clip)
	c.update(nil, nil, "Disconnected")
	select {
	case e := <-clipErr:
		return fmt.Errorf("clipboard sync: %w", e)
	default:
		return err
	}
}

func (c *client) run(ctx context.Context, cred credentials, backend string) error {
	delay := time.Second
	for ctx.Err() == nil {
		c.update(nil, nil, "Connecting")
		var clip *clipboard
		var err error
		if backend != "off" {
			if clip, err = newClipboard(backend); err != nil {
				return fmt.Errorf("%w (use --clipboard off for files only)", err)
			}
		}
		w, err := connect(ctx, cred)
		if err == nil {
			started := time.Now()
			err = c.live(ctx, w, clip)
			if time.Since(started) > 30*time.Second {
				delay = time.Second
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errPin) || errors.Is(err, errExpired) || errors.Is(err, errLogin) || errors.Is(err, errProtocol) {
			return err
		}
		log.Printf("Disconnected (%v). Retrying in %s.", err, delay)
		c.update(nil, nil, "Reconnecting")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
	}
	return nil
}
