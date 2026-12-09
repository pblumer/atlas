package query

import (
	"math"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
)

var catalogue = graphmodel.EdgeKinds() // in the order of the index's masks

// estimate is the statistics' estimate of the visits the remaining steps make from
// a visible frontier of the given size (ADR-0589 §3). It reads per-kind statistics
// only, never one node's degree, so it cannot disclose a hidden one (ADR-0587 T3).
// Each level multiplies the frontier by the sum of the mean degrees of the step's
// edge kinds in its direction, which over-estimates rather than under-estimates;
// a level never reaches more than the estate holds.
func estimate(s index.Stats, frontier int, steps []step) int {
	n := float64(s.Nodes)
	f := float64(frontier)
	total := 0.0
	for _, st := range steps {
		avg := 0.0
		for i, ek := range catalogue {
			if st.mask&(1<<i) == 0 {
				continue
			}
			if st.dir != graphmodel.In {
				avg += s.Out[ek.Name].Mean
			}
			if st.dir != graphmodel.Out {
				avg += s.In[ek.Name].Mean
			}
		}
		level, reach := f, 0.0
		for range st.depth {
			level = math.Min(level*avg, n)
			reach += level
		}
		total += reach
		f = math.Min(f+reach, n)
	}
	return int(math.Ceil(total))
}
