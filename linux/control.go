package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The long-lived client owns the only connection for this device. CLI and
// desktop actions use a local socket inside the user's mode-0700 directory.
type request struct {
	Command string
	ID      string
	Path    string
}
type response struct {
	Status status
	Error  string
}

func controlSocket(dir string) (net.Listener, error) {
	path := filepath.Join(dir, "control.sock")
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("control.sock already exists and is not a socket")
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	}
	return net.Listen("unix", path)
}

func (c *client) process(req request) response {
	c.mu.Lock()
	current, state := c.current, c.status
	c.mu.Unlock()
	if req.Command == "status" {
		return response{Status: state}
	}
	if req.Command != "send" || !filepath.IsAbs(req.Path) {
		return response{Error: "invalid command or path"}
	}
	if current == nil {
		return response{Error: "not connected to the relay"}
	}
	for _, d := range state.Devices {
		if d.ID == req.ID {
			if err := current.sendPath(req.Path, req.ID); err != nil {
				return response{Error: err.Error()}
			}
			return response{}
		}
	}
	return response{Error: "recipient is offline; use devices to list online IDs"}
}

func (c *client) control(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var cmd request
			if json.NewDecoder(io.LimitReader(conn, 16384)).Decode(&cmd) != nil {
				return
			}
			reply := c.process(cmd)
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = json.NewEncoder(conn).Encode(reply)
		}()
	}
}

func call(dir string, cmd request) (status, error) {
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "control.sock"), 2*time.Second)
	if err != nil {
		return status{}, errors.New("no local sync process; start bettercrosssync run first")
	}
	defer conn.Close()
	if cmd.Command == "status" {
		conn.SetDeadline(time.Now().Add(3 * time.Second))
	}
	if err = json.NewEncoder(conn).Encode(cmd); err != nil {
		return status{}, err
	}
	var r response
	if err = json.NewDecoder(io.LimitReader(conn, 65536)).Decode(&r); err != nil {
		return status{}, err
	}
	if r.Error != "" {
		return status{}, errors.New(r.Error)
	}
	return r.Status, nil
}
