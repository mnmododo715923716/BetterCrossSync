package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	handshake      byte = 0x01
	clipText       byte = 0x02
	clipImage      byte = 0x03
	fileMeta       byte = 0x04
	fileChunk      byte = 0x05
	cancelTransfer byte = 0x0a
	ping           byte = 0x0b
	pong           byte = 0x0c
	disconnect     byte = 0x0d
	deviceList     byte = 0x0e
	fileRoute      byte = 0x0f
	lastChunk           = 1
	maxControl          = 64 << 10
)

var (
	badFrame = errors.New("invalid CrossSync frame")
	deviceID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
)

type frame struct {
	kind, flags byte
	data        []byte
}

func jsonFrame(kind byte, v any) frame {
	payload, _ := json.Marshal(v) // callers supply wire structs with plain JSON fields
	return frame{kind: kind, data: payload}
}

func (f frame) write(w io.Writer) error {
	h := [17]byte{'C', 'R', 'S', 'Y', f.kind, f.flags}
	binary.BigEndian.PutUint64(h[6:14], uint64(len(f.data)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	if len(f.data) == 0 {
		return nil
	}
	_, err := w.Write(f.data)
	return err
}

func readFrame(r io.Reader, login bool) (frame, error) {
	var h [17]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return frame{}, err
	}
	f := frame{kind: h[4], flags: h[5]}
	if string(h[:4]) != "CRSY" || h[14]|h[15]|h[16] != 0 || (f.flags != 0 && (f.kind != fileChunk || f.flags != lastChunk)) {
		return frame{}, badFrame
	}
	// Check type, state and unsigned length before allocating any payload.
	if login != (f.kind == handshake) {
		return frame{}, badFrame
	}
	var max uint64
	switch f.kind {
	case handshake, fileRoute, fileMeta, fileChunk:
		max = maxControl
	case clipText:
		max = 16 << 20
	case clipImage:
		max = (20 << 20) + 256
	case cancelTransfer:
		max = 65
	case ping, pong, disconnect:
		max = 0
	default:
		return frame{}, badFrame
	}
	n := binary.BigEndian.Uint64(h[6:14])
	if n > max {
		return frame{}, badFrame
	}
	f.data = make([]byte, n)
	if _, err := io.ReadFull(r, f.data); err != nil {
		return frame{}, err
	}
	switch f.kind {
	case clipText:
		if !utf8.Valid(f.data) {
			return frame{}, badFrame
		}
	case clipImage:
		if n < 2 {
			return frame{}, badFrame
		}
		start := 1 + int(f.data[0])
		if start >= len(f.data) || len(f.data)-start > 20<<20 || !strings.HasPrefix(strings.ToLower(string(f.data[1:start])), "image/") {
			return frame{}, badFrame
		}
	case cancelTransfer:
		if n != 65 || f.data[0] > 1 {
			return frame{}, badFrame
		}
	}
	return f, nil
}

type route struct {
	PC bool
	To []string
}

func parseRoute(data []byte) (*route, error) {
	var r route
	if json.Unmarshal(data, &r) != nil || r.PC || len(r.To) == 0 || len(r.To) >= maxPeers {
		return nil, badFrame
	}
	for _, id := range r.To {
		if !deviceID.MatchString(id) {
			return nil, badFrame
		}
	}
	return &r, nil
}

type transfer struct {
	digest    string
	remaining uint64
	targets   map[*peer]bool
}

func parseMeta(data []byte) (*transfer, error) {
	const overhead = 4 + 8 + 64
	if len(data) <= overhead || uint64(binary.BigEndian.Uint32(data)) != uint64(len(data)-overhead) {
		return nil, badFrame
	}
	sizeOffset := len(data) - 72
	size := binary.BigEndian.Uint64(data[sizeOffset:])
	digest := string(data[len(data)-64:])
	if _, err := hex.DecodeString(digest); err != nil || size > 1<<63-1 || !utf8.Valid(data[4:sizeOffset]) {
		return nil, badFrame
	}
	return &transfer{digest: digest, remaining: size, targets: make(map[*peer]bool)}, nil
}

func (t *transfer) cancellation(kind byte) frame {
	return frame{kind: cancelTransfer, data: append([]byte{kind}, t.digest...)}
}
