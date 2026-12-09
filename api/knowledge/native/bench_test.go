package native

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

// BenchmarkGroupCommit is AKE10 §6's group commit throughput: 1, 8 and 64
// concurrent writers on a real Pebble store with Sync, each write its own
// statement. The writes per second are recorded in ADR-0588's As built section;
// the slice has no gate.
func BenchmarkGroupCommit(b *testing.B) {
	for _, writers := range []int{1, 8, 64} {
		b.Run(fmt.Sprintf("writers=%d", writers), func(b *testing.B) {
			s, err := Open(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			var next atomic.Int64
			var wg sync.WaitGroup
			b.ResetTimer()
			for range writers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := next.Add(1); i <= int64(b.N); i = next.Add(1) {
						a := testAssertion(fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", i), "governs", fmt.Sprintf("capability:c%d", i))
						if _, err := s.Write(context.Background(), a); err != nil {
							b.Error(err)
							return
						}
					}
				}()
			}
			wg.Wait()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "writes/s")
		})
	}
}
