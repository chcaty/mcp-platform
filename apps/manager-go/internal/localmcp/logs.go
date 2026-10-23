package localmcp

import (
	"strings"
	"sync"
)

// --- output capture ---

// lineBuffer is a bounded, concurrency-safe ring of captured output lines.
type lineBuffer struct {
	mu       sync.Mutex
	capacity int
	lines    []string
	oldest   int
}

func newLineBuffer(capacity int) *lineBuffer {
	if capacity < 1 {
		capacity = 1
	}
	return &lineBuffer{capacity: capacity}
}

func (b *lineBuffer) add(line string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lines) < b.capacity {
		b.lines = append(b.lines, line)
		return
	}
	// Overwrite the oldest slot instead of copying the whole retention window.
	// At the default capacity the old path allocated 32 KiB per appended line;
	// the full ring writes in constant time without allocating.
	b.lines[b.oldest] = line
	b.oldest++
	if b.oldest == b.capacity {
		b.oldest = 0
	}
}

// tail returns the last count lines.
func (b *lineBuffer) tail(count int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if count < 1 || count > len(b.lines) {
		count = len(b.lines)
	}
	if count == 0 {
		return nil
	}
	// Return an independent, chronological snapshot even when the ring wraps.
	start := (b.oldest + len(b.lines) - count) % len(b.lines)
	lines := make([]string, count)
	copied := copy(lines, b.lines[start:])
	copy(lines[copied:], b.lines[:start])
	return lines
}

// lineWriter splits a byte stream into lines without ever blocking the writer,
// so a chatty child cannot fill a pipe buffer and deadlock.
type lineWriter struct {
	mu      sync.Mutex
	buffer  *lineBuffer
	pending []byte
}

// maxPendingLine bounds the memory a single unterminated line can consume.
const maxPendingLine = 64 << 10

func newLineWriter(buffer *lineBuffer) *lineWriter {
	return &lineWriter{buffer: buffer}
}

func (w *lineWriter) Write(chunk []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, chunk...)
	for {
		index := indexByte(w.pending, '\n')
		if index < 0 {
			break
		}
		w.emit(w.pending[:index])
		w.pending = append(w.pending[:0], w.pending[index+1:]...)
	}
	if len(w.pending) > maxPendingLine {
		w.emit(w.pending)
		w.pending = w.pending[:0]
	}
	return len(chunk), nil
}

// emit records one line, dropping the trailing carriage return and empty lines.
func (w *lineWriter) emit(line []byte) {
	text := strings.TrimRight(string(line), "\r")
	if text == "" {
		return
	}
	w.buffer.add(text)
}

func indexByte(data []byte, value byte) int {
	for index, current := range data {
		if current == value {
			return index
		}
	}
	return -1
}
