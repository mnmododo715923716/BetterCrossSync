package main

import (
	"crypto/tls"
	"strings"
	"sync"
	"time"
)

const maxPeers = 12

type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type delivery struct {
	frame
	written chan struct{}
}

// A single writer owns each TLS stream. Producers wait outside the hub lock
// for their current frame, keeping a large file from building up in RAM.
type peer struct {
	device
	conn  *tls.Conn
	queue chan delivery
	done  chan struct{}
	once  sync.Once
	// Guarded by hub.mu. V2 has no transfer ID on chunks: at most one
	// incoming and one outgoing file can be active per connection.
	next          *route
	sending       *transfer
	receivingFrom *peer
}

func (p *peer) stop() {
	p.once.Do(func() {
		close(p.done)
		p.conn.NetConn().Close()
	})
}

func (p *peer) writeLoop() {
	defer p.stop()
	ticks := time.NewTicker(20 * time.Second)
	defer ticks.Stop()
	for {
		var d delivery
		select {
		case <-p.done:
			return
		case <-ticks.C:
			d.frame = frame{kind: ping}
		case d = <-p.queue:
		}
		p.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if d.frame.write(p.conn) != nil {
			return
		}
		if d.written != nil {
			close(d.written)
		}
	}
}

type receipt struct{ written, stopped <-chan struct{} }

func (p *peer) enqueue(f frame, wait bool) receipt {
	d := delivery{frame: f}
	if wait {
		d.written = make(chan struct{})
	}
	select {
	case p.queue <- d:
	default:
		p.stop() // unresponsive peer, never block other senders under the lock
	}
	return receipt{d.written, p.done}
}

type hub struct {
	mu    sync.Mutex
	peers map[string]*peer
}

func (h *hub) join(p *peer) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if prev := h.peers[p.ID]; prev != nil {
		h.detach(prev)
		prev.stop()
	} else if len(h.peers) >= maxPeers {
		return false
	}
	h.peers[p.ID] = p
	h.publishDevices()
	return true
}

func (h *hub) leave(p *peer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.peers[p.ID] == p {
		h.detach(p)
		delete(h.peers, p.ID)
		h.publishDevices()
	}
}

func (h *hub) publishDevices() {
	for _, p := range h.peers {
		others := make([]device, 0, len(h.peers)-1)
		for _, other := range h.peers {
			if p != other {
				others = append(others, other.device)
			}
		}
		p.enqueue(jsonFrame(deviceList, others), false)
	}
}

func (h *hub) detach(p *peer) {
	p.endFile(true)
	p.dropReceiver()
}

func (p *peer) endFile(cancel bool) {
	if t := p.sending; t != nil {
		for dest := range t.targets {
			if cancel {
				dest.enqueue(t.cancellation(0), false)
			}
			dest.receivingFrom = nil
		}
		p.sending = nil
	}
}

func (p *peer) dropReceiver() {
	if src := p.receivingFrom; src != nil {
		p.receivingFrom = nil
		t := src.sending
		delete(t.targets, p)
		if len(t.targets) == 0 {
			src.enqueue(t.cancellation(1), false)
		}
		// Keep draining chunks already in flight until LAST_CHUNK or sender cancel.
	}
}

func (h *hub) startFile(p *peer, t *transfer) {
	route := p.next
	p.next = nil
	p.sending = t
	// Reserve all selected receivers before forwarding even the file name.
	// A stale or busy target must never cause broadcast or silent partial delivery.
	for _, id := range route.To {
		dest := h.peers[id]
		if dest == nil || dest == p || dest.receivingFrom != nil {
			clear(t.targets)
			p.enqueue(t.cancellation(1), false)
			return
		}
		t.targets[dest] = true
	}
	for dest := range t.targets {
		dest.receivingFrom = p
	}
}

func (h *hub) relay(p *peer, f frame) error {
	h.mu.Lock()
	waiting, err := h.dispatch(p, f)
	h.mu.Unlock()
	for _, r := range waiting {
		select {
		case <-r.written:
		case <-r.stopped:
		case <-p.done:
			return badFrame
		}
	}
	return err
}

func (h *hub) dispatch(p *peer, f frame) ([]receipt, error) {
	if h.peers[p.ID] != p {
		return nil, badFrame
	}
	var waiting []receipt
	deliver := func(dest *peer) { waiting = append(waiting, dest.enqueue(f, true)) }
	switch f.kind {
	case ping:
		p.enqueue(frame{kind: pong}, false)
	case pong:
	case clipText, clipImage:
		for _, dest := range h.peers {
			if dest != p {
				deliver(dest)
			}
		}
	case fileRoute:
		if p.next != nil || p.sending != nil {
			return nil, badFrame
		}
		r, err := parseRoute(f.data)
		if err != nil {
			return nil, err
		}
		p.next = r
	case fileMeta:
		if p.sending != nil || p.next == nil {
			return nil, badFrame
		}
		t, err := parseMeta(f.data)
		if err != nil {
			return nil, err
		}
		h.startFile(p, t)
		for dest := range t.targets {
			deliver(dest)
		}
	case fileChunk:
		t := p.sending
		n := uint64(len(f.data))
		if t == nil || n > t.remaining || (n == 0 && t.remaining != 0) || (f.flags == lastChunk) != (n == t.remaining) {
			return nil, badFrame
		}
		t.remaining -= n
		for dest := range t.targets {
			deliver(dest)
		}
		if f.flags == lastChunk {
			p.endFile(false)
		}
	case cancelTransfer:
		digest := string(f.data[1:])
		if f.data[0] == 0 {
			if p.sending != nil && strings.EqualFold(p.sending.digest, digest) {
				p.endFile(true)
			}
		} else if src := p.receivingFrom; src != nil && strings.EqualFold(src.sending.digest, digest) {
			p.dropReceiver()
		}
	default:
		return nil, badFrame
	}
	return waiting, nil
}
