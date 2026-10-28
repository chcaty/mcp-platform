// Package logreader provides bounded cursor reads and a cached sparse index for
// the legacy line-offset API. Log files are expected to be append-only between
// truncations or rotations. The cache is bounded and eviction invalidates cursors.
package logreader

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
	"unicode/utf8"
)

const MaxPageBytes = 64 * 1024
const MaxPageLines = 1000
const maxCachedFiles = 64

// Cursor identifies a file generation and the next byte to read. LineOffset
// counts completed nonempty lines; it is informational, not used for seeking.
type Cursor struct {
	Generation string `json:"generation"`
	ByteOffset int64  `json:"byteOffset"`
	LineOffset int    `json:"lineOffset"`
}

type Page struct {
	Lines   []string `json:"lines"`
	Cursor  Cursor   `json:"cursor"`
	HasMore bool     `json:"hasMore"`
	Reset   bool     `json:"reset,omitempty"`
	// Continued joins the first fragment to the preceding page's final line.
	Continued bool `json:"continued,omitempty"`
	Partial   bool `json:"partial,omitempty"`
	// TrimPreviousCR removes one already-emitted CR when a later append completes CRLF.
	TrimPreviousCR bool `json:"trimPreviousCR,omitempty"`
}

type Slice struct {
	Lines []string `json:"lines"`
	Total int      `json:"total"`
}

type checkpoint struct {
	line   int
	offset int64
}
type entry struct {
	mu         sync.Mutex
	info       os.FileInfo
	generation string
	anchor     []byte
	lastUsed   uint64
	// The legacy index records only completed lines. A final unterminated line
	// is counted on output, and scanning resumes at the last indexed byte.
	indexed      int64
	complete     int
	pendingBytes int64
	previous     byte
	checkpoints  []checkpoint
	stride       int
}

type Reader struct {
	mu      sync.Mutex
	entries map[string]*entry
	clock   uint64
}

var Default = &Reader{}

func (r *Reader) cached(path string) *entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[string]*entry)
	}
	r.clock++
	if e := r.entries[path]; e != nil {
		e.lastUsed = r.clock
		return e
	}
	if len(r.entries) >= maxCachedFiles {
		var oldest string
		age := ^uint64(0)
		for key, e := range r.entries {
			if e.lastUsed < age {
				oldest, age = key, e.lastUsed
			}
		}
		delete(r.entries, oldest)
	}
	e := &entry{lastUsed: r.clock}
	r.entries[path] = e
	return e
}

func newGeneration() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err == nil {
		return hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func readAnchor(file *os.File, size int64) ([]byte, error) {
	n := min(size, int64(128))
	b := make([]byte, n)
	if n == 0 {
		return b, nil
	}
	_, err := file.ReadAt(b, size-n)
	return b, err
}

// refresh detects replacement, shrink, and truncate/rewrite that grew past the
// old size by comparing the previous EOF anchor. Arbitrary in-place edits are
// outside the append-only log contract.
func (e *entry) refresh(file *os.File, info os.FileInfo) error {
	changed := e.info == nil || !os.SameFile(e.info, info) || info.Size() < e.info.Size()
	if !changed && (!info.ModTime().Equal(e.info.ModTime()) || info.Size() != e.info.Size()) {
		oldAnchor, err := readAnchor(file, e.info.Size())
		if err != nil {
			return err
		}
		changed = !bytes.Equal(oldAnchor, e.anchor)
	}
	if changed {
		e.generation = newGeneration()
		e.indexed, e.complete, e.pendingBytes, e.previous = 0, 0, 0, 0
		e.checkpoints = []checkpoint{{}}
		e.stride = 256
	}
	anchor, err := readAnchor(file, info.Size())
	if err != nil {
		return err
	}
	e.info, e.anchor = info, anchor
	return nil
}

// ReadCursor reads at most MaxPageBytes (+ one CRLF boundary byte), irrespective
// of history length. Long lines are returned in fragments without dropping text.
// Only a missing file is an empty result; all other errors remain visible.
func (r *Reader) ReadCursor(ctx context.Context, path string, count int, cursor Cursor) (Page, error) {
	result := Page{Lines: []string{}, Cursor: cursor}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Open and stat only after serializing this file's metadata observation.
	// Otherwise a queued reader can apply stale size/inode data after a newer one
	// and spuriously invalidate every observer's cursor.
	e := r.cached(path)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		result.Reset = cursor.Generation != ""
		result.Cursor = Cursor{}
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	err = e.refresh(file, info)
	generation := e.generation
	if err != nil {
		return result, err
	}
	if cursor.ByteOffset < 0 || cursor.ByteOffset > info.Size() || cursor.LineOffset < 0 ||
		(cursor.Generation != "" && cursor.Generation != generation) || (cursor.Generation == "" && cursor.ByteOffset != 0) {
		result.Reset = true
		cursor = Cursor{}
	}
	cursor.Generation = generation
	result.Cursor = cursor
	count = max(1, min(count, MaxPageLines))
	size := min(int64(MaxPageBytes), info.Size()-cursor.ByteOffset)
	data := make([]byte, size+1)
	if size > 0 {
		n, readErr := file.ReadAt(data[:size], cursor.ByteOffset)
		if readErr != nil && readErr != io.EOF {
			return result, readErr
		}
		size = int64(n)
	}
	data = data[:size]
	// Leave a split UTF-8 rune for the next page rather than corrupting it in JSON.
	if cursor.ByteOffset+size < info.Size() {
		start := len(data) - 1
		for start > 0 && len(data)-start < utf8.UTFMax && !utf8.RuneStart(data[start]) {
			start--
		}
		if start >= 0 && !utf8.FullRune(data[start:]) {
			data = data[:start]
			size = int64(start)
		}
	}
	// Never split CRLF across pages.
	if len(data) > 0 && data[len(data)-1] == '\r' && cursor.ByteOffset+size < info.Size() {
		extra := []byte{0}
		n, readErr := file.ReadAt(extra, cursor.ByteOffset+size)
		if readErr != nil && readErr != io.EOF {
			return result, readErr
		}
		if n == 1 && extra[0] == '\n' {
			data = append(data, '\n')
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	continued := false
	if cursor.ByteOffset > 0 && len(data) > 0 {
		previous := []byte{0}
		if _, err := file.ReadAt(previous, cursor.ByteOffset-1); err != nil {
			return result, err
		}
		continued = previous[0] != '\n'
		result.TrimPreviousCR = previous[0] == '\r' && data[0] == '\n'
	}
	result.Continued = continued
	consumed := 0
	for consumed < len(data) && len(result.Lines) < count {
		chunk := data[consumed:]
		end := bytes.IndexByte(chunk, '\n')
		if end < 0 {
			result.Lines = append(result.Lines, string(chunk))
			consumed = len(data)
			result.Partial = true
			break
		}
		line := bytes.TrimSuffix(chunk[:end], []byte{'\r'})
		if len(line) > 0 || (consumed == 0 && continued) {
			result.Lines = append(result.Lines, string(line))
			result.Cursor.LineOffset++
		}
		consumed += end + 1
	}
	result.Cursor.ByteOffset += int64(consumed)
	result.HasMore = result.Cursor.ByteOffset < info.Size()
	return result, nil
}
