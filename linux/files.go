package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	fileMetaFrame   = 0x04
	fileChunkFrame  = 0x05
	fileCancelFrame = 0x0a
	fileRouteFrame  = 0x0f
	fileChunkBytes  = 64 << 10
	fileMetaFixed   = 4 + 8 + 64
)

// The v2 relay serializes incoming files per connection. Only the connection's
// read loop owns this state, including cleanup on disconnection.
type fileReceiver struct {
	directory string
	root      *os.Root
	file      *os.File
	temp      string
	name      string
	remaining int64
	digest    string
	hash      hash.Hash
	discard   bool
}

func newFileReceiver(directory string) *fileReceiver {
	return &fileReceiver{directory: directory}
}

func (r *fileReceiver) close() {
	if r.file != nil {
		r.file.Close()
	}
	if r.root != nil {
		if r.temp != "" {
			r.root.Remove(r.temp)
		}
		r.root.Close()
	}
	*r = fileReceiver{directory: r.directory}
}

func receivedFileName(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", errors.New("invalid file name encoding")
	}
	// Accept only the final component, including for Windows-style input.
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := strings.TrimSpace(raw[strings.LastIndexByte(raw, '/')+1:])
	name = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return '_'
		}
		return c
	}, name)
	if name == "" || name == "." || name == ".." || !filepath.IsLocal(name) || len(name) > 255 {
		return "", errors.New("invalid incoming file name")
	}
	if name[0] == '.' || name[0] == '-' {
		name = "_" + name[1:]
	}
	return name, nil
}

// Walk one component at a time, so a symlinked parent cannot silently redirect
// downloads. Keep the resulting directory descriptor for the whole transfer.
func fileDirectory(path string, create bool) (*os.Root, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	prefix := filepath.VolumeName(abs) + string(filepath.Separator)
	root, err := os.OpenRoot(prefix)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(abs, prefix), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		before, err := root.Lstat(part)
		if create && errors.Is(err, os.ErrNotExist) {
			if err = root.Mkdir(part, 0700); err == nil || errors.Is(err, os.ErrExist) {
				before, err = root.Lstat(part)
			}
		}
		if err != nil || !before.IsDir() {
			root.Close()
			if err != nil {
				return nil, err
			}
			return nil, errors.New("file path contains a symlink or non-directory")
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, err
		}
		if after, err := next.Stat("."); err != nil || !os.SameFile(before, after) {
			next.Close()
			return nil, errors.New("file directory changed")
		}
		root = next
	}
	return root, nil
}

func (r *fileReceiver) start(data []byte) error {
	if r.file != nil || len(data) <= fileMetaFixed || len(data) > fileChunkBytes ||
		int(binary.BigEndian.Uint32(data)) != len(data)-fileMetaFixed {
		return errors.New("invalid or overlapping file metadata")
	}
	sizePos := len(data) - 72
	name, err := receivedFileName(string(data[4:sizePos]))
	if err != nil {
		return err
	}
	r.remaining = int64(binary.BigEndian.Uint64(data[sizePos:]))
	r.digest = string(data[len(data)-64:])
	if _, err := hex.DecodeString(r.digest); err != nil || r.remaining < 0 {
		return errors.New("invalid file size or checksum")
	}
	r.discard = r.directory == ""
	if r.discard {
		return nil
	}
	r.root, err = fileDirectory(r.directory, true)
	if err != nil {
		return err
	}
	temp := ".crosssync-" + rand.Text() + ".part"
	r.file, err = r.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	r.temp, r.name, r.hash = temp, name, sha256.New()
	return nil
}

// Link publishes a verified file atomically. Unlike Rename, it cannot replace
// a pre-existing file, directory or symlink, even if another writer races us.
func (r *fileReceiver) finish() (string, error) {
	if !strings.EqualFold(hex.EncodeToString(r.hash.Sum(nil)), r.digest) {
		return "", errors.New("incoming file failed SHA-256 verification")
	}
	if err := r.file.Close(); err != nil {
		return "", err
	}
	r.file = nil
	ext := filepath.Ext(r.name)
	base := strings.TrimSuffix(r.name, ext)
	for i := 0; i < 10000; i++ {
		name := r.name
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		err := r.root.Link(r.temp, name)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return filepath.Join(r.directory, name), nil
	}
	return "", errors.New("too many files with the same name")
}

func (r *fileReceiver) handle(kind, flags byte, data []byte, send func(byte, byte, []byte) error) (saved string, err error) {
	defer func() {
		if err != nil {
			if r.file != nil {
				_ = send(fileCancelFrame, 0, append([]byte{1}, r.digest...))
			}
			r.close()
		}
	}()
	switch kind {
	case fileMetaFrame:
		if flags != 0 {
			return "", errors.New("unexpected file metadata flags")
		}
		if err := r.start(data); err != nil {
			return "", err
		}
		if r.discard {
			return "", send(fileCancelFrame, 0, append([]byte{1}, r.digest...))
		}
	case fileCancelFrame:
		if flags != 0 || len(data) != 65 || data[0] != 0 {
			return "", errors.New("invalid sender cancellation")
		}
		if strings.EqualFold(string(data[1:]), r.digest) {
			r.close()
		}
	case fileChunkFrame:
		if r.discard {
			return "", nil // chunks queued before the relay received our cancellation
		}
		n := int64(len(data))
		if r.file == nil || flags > 1 || n > fileChunkBytes || n > r.remaining ||
			(n == 0 && r.remaining != 0) || (flags == 1) != (n == r.remaining) {
			return "", errors.New("invalid file chunk or length")
		}
		if _, err := r.file.Write(data); err != nil {
			return "", err
		}
		r.hash.Write(data)
		r.remaining -= n
		if flags == 1 {
			defer r.close()
			return r.finish()
		}
	default:
		return "", errors.New("unexpected file frame")
	}
	return "", nil
}

func sendFile(ctx context.Context, path string, targetID string, send func(byte, byte, []byte) error) (err error) {
	if !uuidPattern.MatchString(targetID) {
		return errors.New("select one online recipient by device ID")
	}
	name := filepath.Base(path)
	if !utf8.ValidString(name) || len(name) > 255 {
		return errors.New("invalid outgoing file name")
	}
	root, err := fileDirectory(filepath.Dir(path), false)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("only regular files can be sent")
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	if current, err := file.Stat(); err != nil || !os.SameFile(info, current) {
		return errors.New("source file changed while opening")
	}

	// Two bounded passes over one file descriptor. Recheck the digest before
	// sending LAST_CHUNK so a modified file cannot appear to succeed.
	buf := make([]byte, fileChunkBytes)
	h := sha256.New()
	for left := info.Size(); left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := buf[:min(left, fileChunkBytes)]
		if _, err := io.ReadFull(file, block); err != nil {
			return err
		}
		h.Write(block)
		left -= int64(len(block))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	digest := h.Sum(nil)
	route, _ := json.Marshal(map[string]any{"pc": false, "to": []string{targetID}})
	meta := binary.BigEndian.AppendUint32(nil, uint32(len(name)))
	meta = append(meta, name...)
	meta = binary.BigEndian.AppendUint64(meta, uint64(info.Size()))
	meta = hex.AppendEncode(meta, digest)
	if err := send(fileRouteFrame, 0, route); err != nil {
		return err
	}
	if err := send(fileMetaFrame, 0, meta); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = send(fileCancelFrame, 0, append([]byte{0}, meta[len(meta)-64:]...))
		}
	}()
	h.Reset()
	for offset := int64(0); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := buf[:min(info.Size()-offset, fileChunkBytes)]
		if _, err := file.ReadAt(block, offset); err != nil {
			return err
		}
		h.Write(block)
		offset += int64(len(block))
		if offset == info.Size() {
			current, err := file.Stat()
			if err != nil || current.Size() != info.Size() || !bytes.Equal(digest, h.Sum(nil)) {
				return errors.New("file changed during transfer")
			}
			return send(fileChunkFrame, 1, block)
		}
		if err := send(fileChunkFrame, 0, block); err != nil {
			return err
		}
	}
}
