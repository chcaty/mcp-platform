package process

import (
	"testing"
)

// TestLineBufferAndWriter pins the bounded, non-blocking output capture.
func TestLineBufferAndWriter(t *testing.T) {
	buffer := newLineBuffer(3)
	writer := newLineWriter(buffer)
	if _, err := writer.Write([]byte("hello\nwor")); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	if _, err := writer.Write([]byte("ld\n\nthird\nfourth\n")); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	// Four lines were produced ("hello", "world", "third", "fourth") and a blank
	// one was dropped; a capacity of 3 retains only the newest three.
	if got := buffer.tail(10); !equalStrings(got, []string{"world", "third", "fourth"}) {
		t.Fatalf("tail() = %#v, want the three newest lines", got)
	}
	if got := buffer.tail(2); !equalStrings(got, []string{"third", "fourth"}) {
		t.Fatalf("tail(2) = %#v", got)
	}
	if got := buffer.tail(0); len(got) != 3 {
		t.Fatalf("tail(0) = %#v, want every retained line", got)
	}
}
