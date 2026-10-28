package logreader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func writeLog(t testing.TB, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.log")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func appendLog(t testing.TB, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
}
func TestCursorAppendRotationTruncate(t *testing.T) {
	ctx := context.Background()
	r := &Reader{}
	path := writeLog(t, "one\r\n\ntwo\n")
	first, err := r.ReadCursor(ctx, path, 1, Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Lines, []string{"one"}) || !first.HasMore || first.Cursor.LineOffset != 1 {
		t.Fatalf("first = %+v", first)
	}
	second, err := r.ReadCursor(ctx, path, 10, first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second.Lines, []string{"two"}) || second.HasMore || second.Reset {
		t.Fatalf("second = %+v", second)
	}
	appendLog(t, path, "three")
	third, err := r.ReadCursor(ctx, path, 10, second.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(third.Lines, []string{"three"}) || !third.Partial || third.Reset {
		t.Fatalf("third = %+v", third)
	}
	appendLog(t, path, " more\n")
	fourth, err := r.ReadCursor(ctx, path, 10, third.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !fourth.Continued || fourth.Partial || fourth.Cursor.LineOffset != 3 {
		t.Fatalf("fourth = %+v", fourth)
	}
	if err := os.WriteFile(path, []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reset, err := r.ReadCursor(ctx, path, 10, fourth.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !reset.Reset || !reflect.DeepEqual(reset.Lines, []string{"new"}) {
		t.Fatalf("truncated = %+v", reset)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("rotated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rotated, err := r.ReadCursor(ctx, path, 10, reset.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !rotated.Reset || rotated.Cursor.Generation == reset.Cursor.Generation {
		t.Fatalf("rotated = %+v", rotated)
	}
}
func TestCursorLongUTF8LineIsBoundedAndLossless(t *testing.T) {
	ctx := context.Background()
	r := &Reader{}
	input := strings.Repeat("界", MaxPageBytes) + "\r\nend\n"
	path := writeLog(t, input)
	cursor := Cursor{}
	var lines []string
	pages := 0
	for {
		page, err := r.ReadCursor(ctx, path, 1000, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if page.Cursor.ByteOffset-cursor.ByteOffset > MaxPageBytes+1 {
			t.Fatalf("unbounded page: %+v", page.Cursor)
		}
		for _, line := range page.Lines {
			if !utf8.ValidString(line) {
				t.Fatal("split UTF-8 rune")
			}
		}
		if page.Continued && len(lines) > 0 && len(page.Lines) > 0 {
			lines[len(lines)-1] += page.Lines[0]
			page.Lines = page.Lines[1:]
		}
		lines = append(lines, page.Lines...)
		cursor = page.Cursor
		pages++
		if !page.HasMore {
			break
		}
		if pages > 10 {
			t.Fatal("no progress")
		}
	}
	if !reflect.DeepEqual(lines, []string{strings.Repeat("界", MaxPageBytes), "end"}) {
		t.Fatalf("long line corrupted (pages=%d lengths=%v)", pages, len(lines))
	}
	if cursor.LineOffset != 2 {
		t.Fatalf("lineOffset=%d", cursor.LineOffset)
	}
}
func TestCursorCRLFAtBoundary(t *testing.T) {
	r := &Reader{}
	path := writeLog(t, strings.Repeat("a", MaxPageBytes-1)+"\r\nnext\n")
	page, err := r.ReadCursor(context.Background(), path, 10, Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Partial || len(page.Lines) != 1 || strings.HasSuffix(page.Lines[0], "\r") {
		t.Fatalf("CRLF split: %+v", page.Cursor)
	}
}
func TestMissingErrorsCancellationAndReset(t *testing.T) {
	r := &Reader{}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "missing")
	page, err := r.ReadCursor(ctx, path, 10, Cursor{Generation: "gone", ByteOffset: 99})
	if err != nil || !page.Reset || len(page.Lines) != 0 {
		t.Fatalf("missing: %+v %v", page, err)
	}
	if _, err := r.ReadCursor(ctx, filepath.Dir(path), 10, Cursor{}); err == nil {
		t.Fatal("directory read error was swallowed")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.ReadCursor(canceled, path, 1, Cursor{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
	path = writeLog(t, "test\n")
	page, err = r.ReadCursor(ctx, path, 10, Cursor{ByteOffset: 3})
	if err != nil || !page.Reset || !reflect.DeepEqual(page.Lines, []string{"test"}) {
		t.Fatalf("unversioned seek=%+v %v", page, err)
	}
}
func TestLegacyIndexAppendPartialAndTail(t *testing.T) {
	r := &Reader{}
	ctx := context.Background()
	path := writeLog(t, "\nfirst\r\n\r\nsecond\npar")
	first, err := r.ReadSlice(ctx, path, 1, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 3 || !reflect.DeepEqual(first.Lines, []string{"second"}) {
		t.Fatalf("first=%+v", first)
	}
	appendLog(t, path, "tial\n\nlast\n")
	page, err := r.ReadSlice(ctx, path, 2, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 4 || !reflect.DeepEqual(page.Lines, []string{"partial", "last"}) {
		t.Fatalf("tail=%+v", page)
	}
	if err := os.WriteFile(path, []byte("replacement\n"), 0600); err != nil {
		t.Fatal(err)
	}
	page, err = r.ReadSlice(ctx, path, 10, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || !reflect.DeepEqual(page.Lines, []string{"replacement"}) {
		t.Fatalf("truncated=%+v", page)
	}
}
func TestLegacySparseIndexMatchesAllOffsets(t *testing.T) {
	var text strings.Builder
	expected := make([]string, 1200)
	for i := range expected {
		expected[i] = fmt.Sprintf("line %d", i)
		fmt.Fprintf(&text, "\n%s\r\n", expected[i])
	}
	r := &Reader{}
	ctx := context.Background()
	path := writeLog(t, text.String())
	for _, offset := range []int{0, 255, 256, 257, 700, 1199, 1200, 5000} {
		page, err := r.ReadSlice(ctx, path, 31, false, offset)
		if err != nil {
			t.Fatal(err)
		}
		start := min(offset, len(expected))
		end := min(start+31, len(expected))
		if page.Total != len(expected) || !reflect.DeepEqual(page.Lines, expected[start:end]) {
			t.Fatalf("offset %d: %+v", offset, page)
		}
	}
}
func TestLegacyLongLineErrorsAndCacheIsBounded(t *testing.T) {
	r := &Reader{}
	path := writeLog(t, strings.Repeat("x", MaxPageBytes+1))
	if _, err := r.ReadSlice(context.Background(), path, 1, false, 0); !errors.Is(err, ErrPageTooLarge) {
		t.Fatalf("long line=%v", err)
	}
	for i := 0; i < maxCachedFiles+10; i++ {
		r.cached(fmt.Sprint(i))
	}
	if len(r.entries) != maxCachedFiles {
		t.Fatalf("cache=%d", len(r.entries))
	}
}

func BenchmarkLogPages(b *testing.B) {
	for _, mb := range []int{10, 100} {
		b.Run(fmt.Sprintf("%dMiB", mb), func(b *testing.B) {
			line := strings.Repeat("x", 99) + "\n"
			content := strings.Repeat(line, mb*1024*1024/len(line))
			path := writeLog(b, content)
			b.Run("baseline_full_read", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					data, err := os.ReadFile(path)
					if err != nil {
						b.Fatal(err)
					}
					lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
					filtered := make([]string, 0, len(lines))
					for _, line := range lines {
						if line != "" {
							filtered = append(filtered, line)
						}
					}
					if len(filtered) < 300 {
						b.Fatal("short log")
					}
				}
			})
			b.Run("cursor_page", func(b *testing.B) {
				r := &Reader{}
				b.ReportAllocs()
				for b.Loop() {
					page, err := r.ReadCursor(context.Background(), path, 300, Cursor{})
					if err != nil || len(page.Lines) != 300 {
						b.Fatalf("page: %v", err)
					}
				}
			})
			b.Run("indexed_legacy_page", func(b *testing.B) {
				r := &Reader{}
				if _, err := r.ReadSlice(context.Background(), path, 300, false, 10000); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				for b.Loop() {
					if _, err := r.ReadSlice(context.Background(), path, 300, false, 10000); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

func TestConcurrentCursorAndLegacyReaders(t *testing.T) {
	r := &Reader{}
	path := writeLog(t, strings.Repeat("line\n", 4000))
	ctx := context.Background()
	var group sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			cursor := Cursor{}
			for i := 0; i < 20; i++ {
				page, err := r.ReadCursor(ctx, path, 100, cursor)
				if err != nil {
					t.Error(err)
					return
				}
				cursor = page.Cursor
				if _, err := r.ReadSlice(ctx, path, 100, false, i*100); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	group.Wait()
}

func TestCursorDetectsTruncateAndRegrowBeyondOldSize(t *testing.T) {
	r := &Reader{}
	path := writeLog(t, "old contents\n")
	ctx := context.Background()
	first, err := r.ReadCursor(ctx, path, 10, Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	// Same inode and a larger size cannot alone establish that this was append.
	if err := os.WriteFile(path, []byte("replacement contents longer than the original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := r.ReadCursor(ctx, path, 10, first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !next.Reset || next.Cursor.Generation == first.Cursor.Generation || !reflect.DeepEqual(next.Lines, []string{"replacement contents longer than the original"}) {
		t.Fatalf("rewrite not reset: %+v", next)
	}
}

func TestCursorCRLFCompletedByLaterAppend(t *testing.T) {
	for _, test := range []struct {
		name, append, want string
		trim               bool
	}{
		{"one CR completed", "\nbar\n", "foo", true},
		{"second CR before LF", "\r\nbar\n", "foo\r", false},
		{"CR inside line", "bar\n", "foo\rbar", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := &Reader{}
			path := writeLog(t, "foo\r")
			ctx := context.Background()
			first, err := r.ReadCursor(ctx, path, 10, Cursor{})
			if err != nil {
				t.Fatal(err)
			}
			if !first.Partial || len(first.Lines) != 1 || first.Lines[0] != "foo\r" {
				t.Fatalf("first=%+v", first)
			}
			appendLog(t, path, test.append)
			next, err := r.ReadCursor(ctx, path, 10, first.Cursor)
			if err != nil {
				t.Fatal(err)
			}
			if !next.Continued || next.TrimPreviousCR != test.trim {
				t.Fatalf("continuation metadata=%+v", next)
			}
			prior := first.Lines[0]
			if next.TrimPreviousCR {
				prior = strings.TrimSuffix(prior, "\r")
			}
			if got := prior + next.Lines[0]; got != test.want {
				t.Fatalf("joined=%q want=%q", got, test.want)
			}
		})
	}
}

// waitForBlockedLogReader is a test-only scheduling barrier. Seeing the worker
// blocked in this method establishes that it reached the per-entry lock, rather
// than relying on sleeps to guess whether it captured an older file stat.
func waitForBlockedLogReader(t *testing.T, method string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	buffer := make([]byte, 256*1024)
	for time.Now().Before(deadline) {
		size := runtime.Stack(buffer, true)
		for _, stack := range strings.Split(string(buffer[:size]), "\n\n") {
			if strings.Contains(stack, "(*Reader)."+method+"(") && strings.Contains(stack, "[sync.Mutex.Lock]") {
				return
			}
		}
		runtime.Gosched()
	}
	t.Fatalf("reader %s did not reach its entry mutex", method)
}

func TestQueuedReadersCannotApplyOlderMetadata(t *testing.T) {
	for _, method := range []string{"ReadCursor", "ReadSlice"} {
		t.Run(method, func(t *testing.T) {
			r := &Reader{}
			ctx := context.Background()
			path := writeLog(t, "first\n")
			first, err := r.ReadCursor(ctx, path, 10, Cursor{})
			if err != nil {
				t.Fatal(err)
			}
			e := r.cached(path)
			e.mu.Lock()
			locked := true
			defer func() {
				if locked {
					e.mu.Unlock()
				}
			}()
			type result struct {
				page  Page
				slice Slice
				err   error
			}
			done := make(chan result, 1)
			go func() {
				if method == "ReadCursor" {
					page, err := r.ReadCursor(ctx, path, 10, first.Cursor)
					done <- result{page: page, err: err}
				} else {
					slice, err := r.ReadSlice(ctx, path, 10, false, 0)
					done <- result{slice: slice, err: err}
				}
			}()
			waitForBlockedLogReader(t, method)
			appendLog(t, path, "second\n")
			// Install metadata from the newer observation while the earlier request is
			// queued. Before the fix, that request had already statted the smaller file.
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := file.Stat()
			if err != nil {
				file.Close()
				t.Fatal(err)
			}
			err = e.refresh(file, info)
			if err == nil {
				err = e.index(ctx, file, info.Size())
			}
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
			if e.complete != 2 || e.indexed != info.Size() {
				t.Fatalf("newer index not installed: complete=%d indexed=%d", e.complete, e.indexed)
			}
			if e.generation != first.Cursor.Generation {
				t.Fatal("append changed the generation")
			}
			e.mu.Unlock()
			locked = false
			var observed result
			select {
			case observed = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("queued reader did not finish")
			}
			if observed.err != nil {
				t.Fatal(observed.err)
			}
			e.mu.Lock()
			generation, complete, indexed := e.generation, e.complete, e.indexed
			e.mu.Unlock()
			if complete != 2 || indexed != info.Size() {
				t.Fatalf("queued %s rolled back the index: complete=%d indexed=%d", method, complete, indexed)
			}
			if generation != first.Cursor.Generation {
				t.Fatalf("queued %s spuriously reset generation", method)
			}
			if method == "ReadCursor" {
				if observed.page.Reset || !reflect.DeepEqual(observed.page.Lines, []string{"second"}) {
					t.Fatalf("queued cursor=%+v", observed.page)
				}
			} else if observed.slice.Total != 2 {
				t.Fatalf("queued legacy page=%+v", observed.slice)
			}
		})
	}
}
