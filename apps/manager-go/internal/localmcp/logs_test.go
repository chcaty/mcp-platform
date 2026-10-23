package localmcp

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestLocalProcessLogRetentionAcrossMultipleWraps(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		capacity int
		count    int
		want     []string
	}{
		{name: "whole window", capacity: 3, count: 0, want: []string{"six", "seven", "eight"}},
		{name: "tail across wrap", capacity: 3, count: 2, want: []string{"seven", "eight"}},
		{name: "oversized read", capacity: 3, count: 10, want: []string{"six", "seven", "eight"}},
		{name: "negative read", capacity: 3, count: -1, want: []string{"six", "seven", "eight"}},
		{name: "single line", capacity: 1, count: 0, want: []string{"eight"}},
		{name: "invalid capacity", capacity: 0, count: 0, want: []string{"eight"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			buffer := newLineBuffer(tt.capacity)
			for _, line := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
				buffer.add(line)
			}
			if got := buffer.tail(tt.count); !slices.Equal(got, tt.want) {
				t.Fatalf("logs = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLocalProcessLogConcurrentSnapshots(t *testing.T) {
	t.Parallel()
	buffer := newLineBuffer(3)
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range 100 {
				buffer.add("process output")
				for _, line := range buffer.tail(0) {
					if line != "process output" {
						t.Errorf("snapshot included an invalid line: %q", line)
					}
				}
			}
		}()
	}
	workers.Wait()
	if got := buffer.tail(0); !slices.Equal(got, []string{"process output", "process output", "process output"}) {
		t.Errorf("final logs = %q", got)
	}
}

func TestLocalProcessLogsAcrossOutputChunks(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		chunks []string
	}{
		{name: "single write", chunks: []string{"first\r\n\nsecond\nthird\r\nfourth\npartial"}},
		{name: "split lines and CRLF", chunks: []string{"fi", "rst\r", "\n\nsec", "ond\nthird\r", "\nfourth\npar", "tial"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			buffer := newLineBuffer(3)
			writer := newLineWriter(buffer)
			for _, chunk := range tt.chunks {
				if n, err := writer.Write([]byte(chunk)); err != nil || n != len(chunk) {
					t.Fatalf("Write accepted %d/%d bytes: %v", n, len(chunk), err)
				}
			}
			want := []string{"second", "third", "fourth"}
			got := buffer.tail(0)
			if !slices.Equal(got, want) {
				t.Fatalf("retained logs = %q, want %q", got, want)
			}
			got[0] = "caller edit"
			if !slices.Equal(buffer.tail(0), want) {
				t.Fatal("editing a log response changed retained process output")
			}
			if got := buffer.tail(2); !slices.Equal(got, want[1:]) {
				t.Errorf("last two logs = %q, want %q", got, want[1:])
			}
		})
	}
}

func TestLocalProcessLogsResumeAfterUnterminatedOutput(t *testing.T) {
	t.Parallel()
	buffer := newLineBuffer(3)
	writer := newLineWriter(buffer)
	longLine := strings.Repeat("x", maxPendingLine+1)
	for _, chunk := range []string{longLine, "\nafter\r\n"} {
		if n, err := writer.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("Write accepted %d/%d bytes: %v", n, len(chunk), err)
		}
	}
	got := buffer.tail(0)
	if len(got) != 2 || got[0] != longLine || got[1] != "after" {
		t.Fatal("unterminated output or the following normal log line was lost")
	}
}
