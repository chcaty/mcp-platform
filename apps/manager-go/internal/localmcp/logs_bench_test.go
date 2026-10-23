package localmcp

import (
	"fmt"
	"testing"
)

func BenchmarkLocalProcessLogRetention(b *testing.B) {
	for _, capacity := range []int{32, localLogCapacity} {
		b.Run(fmt.Sprintf("capacity_%d", capacity), func(b *testing.B) {
			buffer := newLineBuffer(capacity)
			for range capacity {
				buffer.add("process output line")
			}
			b.ReportAllocs()
			for b.Loop() {
				buffer.add("process output line")
			}
		})
	}
}
