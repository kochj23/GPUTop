// Package monitor turns a stream of collector readings into snapshots with
// Unix-style GPU load averages.
package monitor

import (
	"math"
	"time"
)

// Averaging periods, as in uptime(1).
const (
	period1  = 1 * time.Minute
	period5  = 5 * time.Minute
	period15 = 15 * time.Minute
)

// Load is the 1, 5 and 15 minute load average. A GPU pegged at 100 % has a
// load of 1.00; the host total is the sum over GPUs.
type Load struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

func (l Load) add(o Load) Load {
	return Load{l.Load1 + o.Load1, l.Load5 + o.Load5, l.Load15 + o.Load15}
}

// ewma is one exponentially damped average, updated the way the kernel
// updates its load average:
//
//	load = load*e + u*(1-e),  e = exp(-dt/period)
//
// The kernel starts from zero at boot, which is harmless for a machine that
// has been up for days. gputop may have been sampling for three seconds, and
// a pegged GPU would then read 0.05. So the same recurrence is also run on a
// constant 1 (weight), and the reported value is load/weight: the damped
// average over the time actually observed. Once the window exceeds a few
// periods weight is 1 and this is exactly the kernel formula.
type ewma struct {
	period time.Duration
	load   float64
	weight float64
}

func (a *ewma) update(u float64, dt time.Duration) {
	e := math.Exp(-dt.Seconds() / a.period.Seconds())
	a.load = a.load*e + u*(1-e)
	a.weight = a.weight*e + (1 - e)
}

// skip ages the average over a stretch in which nothing was observed. Both
// terms decay, so the value holds while the weight drops: the gap is never
// counted as idle time, and the samples that follow it count for more.
func (a *ewma) skip(dt time.Duration) {
	e := math.Exp(-dt.Seconds() / a.period.Seconds())
	a.load *= e
	a.weight *= e
}

func (a *ewma) value() float64 {
	if a.weight == 0 {
		return 0
	}
	return a.load / a.weight
}

// Average tracks the three load averages of one GPU.
type Average struct {
	avgs [3]ewma
}

// NewAverage returns an empty average.
func NewAverage() *Average {
	return &Average{avgs: [3]ewma{{period: period1}, {period: period5}, {period: period15}}}
}

// Update feeds one utilisation sample (a fraction, 0..1) covering dt.
func (a *Average) Update(utilization float64, dt time.Duration) {
	if dt <= 0 {
		return
	}
	for i := range a.avgs {
		a.avgs[i].update(utilization, dt)
	}
}

// Skip records dt of time with no utilisation reading.
func (a *Average) Skip(dt time.Duration) {
	if dt <= 0 {
		return
	}
	for i := range a.avgs {
		a.avgs[i].skip(dt)
	}
}

// Coverage is the fraction (0..1) of each averaging window that is backed by
// real samples: low just after start, after a gap, or after a restart.
func (a *Average) Coverage() Load {
	return Load{a.avgs[0].weight, a.avgs[1].weight, a.avgs[2].weight}
}

// Load returns the current averages.
func (a *Average) Load() Load {
	return Load{a.avgs[0].value(), a.avgs[1].value(), a.avgs[2].value()}
}

// Precision kept in snapshots: enough for any display, without sixteen
// digits of float noise in the JSON.
const (
	loadDecimals    = 1e4
	percentDecimals = 1e2
)

func roundTo(v, scale float64) float64 { return math.Round(v*scale) / scale }

func (l Load) rounded() Load {
	return Load{roundTo(l.Load1, loadDecimals), roundTo(l.Load5, loadDecimals), roundTo(l.Load15, loadDecimals)}
}
