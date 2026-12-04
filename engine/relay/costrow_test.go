package relay

import (
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"testing"
	"time"
)

// A cost row times a check on a large input and on one costFactor times
// smaller, and times a reference workload, near linear by construction
// (costReference), on inputs of the same two sizes. It holds the check's
// ratio, the large input's time over the small one's, against the
// reference's ratio. A check linear in its input grows as the reference
// does, so their quotient sits near 1; a check quadratic in it grows
// costFactor times faster, a quotient near costFactor. The bound sits at
// their geometric middle, √costFactor, a factor of 16 from each.
//
// The quotient, not the check's ratio alone, is what is bound, because a
// shared runner's speed is not the check's: a slower or contended processor,
// and caches and memory a busy machine shares, slow the large input's steps
// more than the small one's, which fits in the caches. They slow the
// reference's in step, since it touches memory as the rows' checks do (fresh
// structs, distinct strings, a map, a sort), so the quotient keeps what the
// check's own growth is. In a 2-processor linux/arm64 container whose
// processors a memory-bandwidth load shared, under -race, the linear checks
// measured quotients of 0.5 to 1.5 and a quadratic one 144.
//
// The price of the margin: a check partly linear and partly quadratic fails
// a row only once its quadratic part is some 16 times its linear part on the
// large input. So each row's large input is as large as the gateway's body
// limits (splice.DefaultLimits) comfortably admit, which leaves a quadratic
// part the most room to show.
//
// The times hold on a shared runner, with every package of the module tested
// at once, under -race and -cover:
//   - they are the process's processor time (cpuTime), not the wall clock, so
//     the time the process waits for a processor is not counted, and garbage
//     collection is off while they are taken;
//   - a timed run calls a workload back to back, k times, k set from the
//     faster of two first calls so that the run lasts about costRun, so the
//     clock's resolution is a small part of it;
//   - the check's and the reference's runs at both sizes alternate, so a
//     slow spell reaches all four, and each one's time is the best of
//     costTries runs, each after a collection.
const (
	costFactor = 256
	costRun    = 25 * time.Millisecond
	costTries  = 7
)

// costBound is √costFactor.
var costBound = math.Sqrt(costFactor)

// costReference is the reference workload on an input of n: n fresh
// structs, each naming one of n distinct strings, the strings kept once in a
// map, and the kept units' positions sorted (kept in reverse order, which the
// sort undoes in one pass). Its time is linear in n, and it reaches memory as
// a cost row's check does.
func costReference(n int) func() {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = "reference/" + strconv.Itoa(i*7919%n)
	}
	type unit struct {
		at   int
		name string
	}
	return func() {
		units := make([]unit, n)
		seen := map[string]bool{}
		kept := make([]int, 0, n)
		for i, k := range keys {
			units[i] = unit{at: n - i, name: k}
			if !seen[k] {
				seen[k] = true
				kept = append(kept, units[i].at)
			}
		}
		slices.Sort(kept)
	}
}

// timedCall is a check's call on one input, k times back to back in each
// timed run.
type timedCall struct {
	call func()
	k    int
}

// newTimedCall sets k from the faster of two calls, so that a run of k calls
// lasts about costRun (the first calls, with collection on, may be slower).
func newTimedCall(call func()) timedCall {
	once := time.Duration(math.MaxInt64)
	for range 2 {
		start := cpuTime()
		call()
		once = min(once, cpuTime()-start)
	}
	return timedCall{call: call, k: int(costRun/max(once, time.Microsecond)) + 1}
}

// run is one call's time in a timed run of k calls, after a collection.
func (c timedCall) run() time.Duration {
	runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	start := cpuTime()
	for range c.k {
		c.call()
	}
	return (cpuTime() - start) / time.Duration(c.k)
}

// linearCost is how a check grows from an input of large/costFactor to one
// of large against how the reference does: the check's ratio over the
// reference's, and the four times it read. input(n) builds an input of n,
// checks the call's result on it once, and returns the call; a check that
// keeps what it decides builds its state in the call.
func linearCost(large int, input func(n int) func()) (float64, string) {
	calls := [4]timedCall{
		newTimedCall(input(large / costFactor)), newTimedCall(input(large)),
		newTimedCall(costReference(large / costFactor)), newTimedCall(costReference(large)),
	}
	best := [4]time.Duration{math.MaxInt64, math.MaxInt64, math.MaxInt64, math.MaxInt64}
	for range costTries {
		for i, c := range calls {
			best[i] = min(best[i], c.run())
		}
	}
	check, ref := float64(best[1])/float64(best[0]), float64(best[3])/float64(best[2])
	return check / ref, fmt.Sprintf("%s, then %s at %d times the input (%d and %d calls a run), %.0f times the time, against the reference's %s, then %s, %.0f times",
		best[0], best[1], costFactor, calls[0].k, calls[1].k, check, best[2], best[3], ref)
}

// wantLinearCost fails t when a check, from an input of large/costFactor to
// one of large, grows more than costBound times as fast as the reference
// (linearCost).
func wantLinearCost(t *testing.T, what string, large int, input func(n int) func()) {
	t.Helper()
	q, times := linearCost(large, input)
	t.Logf("%s: %s: %.1f times the reference's growth (bound %.0f)", what, times, q, costBound)
	if q > costBound {
		t.Errorf("%s: %s: %.1f times the reference's growth, past %.0f", what, times, q, costBound)
	}
}

// A check quadratic in its input fails a cost row by a wide margin, past twice
// the bound. It builds the reference's units from the same strings, at the
// same sizes, and keeps each name once by reading the units it has kept, a
// step per unit kept for each name, in place of the map and the sort.
func TestCostRowCatchesAQuadraticCheck(t *testing.T) {
	q, times := linearCost(16384, func(n int) func() {
		keys := make([]string, n)
		for i := range keys {
			keys[i] = "reference/" + strconv.Itoa(i*7919%n)
		}
		type unit struct {
			at   int
			name string
		}
		return func() {
			units := make([]unit, n)
			kept := make([]unit, 0, n)
			for i, k := range keys {
				units[i] = unit{at: n - i, name: k}
				if !slices.ContainsFunc(kept, func(u unit) bool { return u.name == k }) {
					kept = append(kept, units[i])
				}
			}
		}
	})
	t.Logf("quadratic: %s: %.1f times the reference's growth (bound %.0f)", times, q, costBound)
	if q <= 2*costBound {
		t.Errorf("a quadratic check grew %.1f times as fast as the reference (%s), within twice the bound %.0f", q, times, costBound)
	}
}

// eachAt is, for each element of the array at path, the node rest names
// from it. A cost row builds its edits from it: at resolves a whole path for
// each edit, and reads an array's elements and an object's members in turn,
// so a row that called it once per edit would spend time quadratic in its
// input building it.
func eachAt(t *testing.T, d *Document, path []string, rest ...string) []NodeID {
	t.Helper()
	els := d.Elems(at(t, d, path...))
	for i, el := range els {
		els[i] = atFrom(t, d, el, rest...)
	}
	return els
}
