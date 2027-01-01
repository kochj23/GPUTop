package monitor

import (
	"runtime"
	"sync"
	"time"

	"github.com/kochj23/GPUTop/internal/collect"
)

// historyLen is how many utilisation samples are kept per GPU for sparklines.
const historyLen = 120

// GPU is a collector GPU plus its load average.
type GPU struct {
	collect.GPU
	Load Load `json:"load"`
}

// Snapshot is the complete state at one sample. Its JSON form is the
// documented, stable API.
type Snapshot struct {
	Host            string            `json:"host"`
	Platform        string            `json:"platform"`
	Version         string            `json:"version"`
	Timestamp       time.Time         `json:"timestamp"`
	IntervalSeconds float64           `json:"interval_seconds"`
	WindowSeconds   float64           `json:"window_seconds"`
	Load            Load              `json:"load"`
	GPUs            []GPU             `json:"gpus"`
	Processes       []collect.Process `json:"processes"`
	Partial         bool              `json:"partial"`
	Privileged      bool              `json:"privileged"`
	Notes           []string          `json:"notes"`

	// History is recent utilisation (percent) per GPU, oldest first. It
	// feeds the TUI sparkline and is not part of the API.
	History [][]float64 `json:"-"`
}

// Monitor owns the load averages. Call Prime once, then Step once per
// interval; Snapshot may be called from any goroutine.
type Monitor struct {
	collect func() collect.Reading
	// Privileged records whether the collector runs as root/elevated; set
	// it before the first Step.
	Privileged bool
	host       string
	version    string
	interval   time.Duration

	mu      sync.RWMutex
	last    time.Time
	window  time.Duration
	avgs    []*Average
	history [][]float64
	snap    Snapshot
}

// New builds a monitor around a collector function.
func New(collectFn func() collect.Reading, interval time.Duration, host, version string) *Monitor {
	m := &Monitor{collect: collectFn, host: host, version: version, interval: interval}
	m.snap = m.build(collect.Reading{}, time.Time{})
	return m
}

// Interval is the configured sampling interval.
func (m *Monitor) Interval() time.Duration { return m.interval }

// Prime takes a first reading so that rates (which are differences between
// two readings) exist from the first Step. It contributes nothing to the
// averages.
func (m *Monitor) Prime(now time.Time) {
	m.collect()
	m.mu.Lock()
	m.last = now
	m.mu.Unlock()
}

// Step takes one reading at time now, folds it into the load averages and
// returns the new snapshot.
func (m *Monitor) Step(now time.Time) Snapshot {
	r := m.collect()

	m.mu.Lock()
	defer m.mu.Unlock()
	dt := m.interval
	if !m.last.IsZero() {
		dt = now.Sub(m.last)
	}
	m.last = now
	m.window += dt

	for len(m.avgs) < len(r.GPUs) {
		m.avgs = append(m.avgs, NewAverage())
		m.history = append(m.history, nil)
	}
	for i, g := range r.GPUs {
		m.avgs[i].Update(g.UtilizationPercent/100, dt)
		h := append(m.history[i], g.UtilizationPercent)
		if len(h) > historyLen {
			h = h[len(h)-historyLen:]
		}
		m.history[i] = h
	}
	m.snap = m.build(r, now)
	return m.snap
}

// build assembles a snapshot; the caller holds the lock (or is New).
func (m *Monitor) build(r collect.Reading, now time.Time) Snapshot {
	s := Snapshot{
		Host:            m.host,
		Platform:        runtime.GOOS + "/" + runtime.GOARCH,
		Version:         m.version,
		Timestamp:       now.UTC(),
		IntervalSeconds: m.interval.Seconds(),
		WindowSeconds:   m.window.Seconds(),
		Partial:         r.Partial,
		Privileged:      m.Privileged,
		// Non-nil slices so JSON has [] rather than null.
		GPUs:      make([]GPU, 0, len(r.GPUs)),
		Processes: make([]collect.Process, 0, len(r.Processes)),
		Notes:     append([]string{}, r.Notes...),
	}
	for _, p := range r.Processes {
		if p.GPUPercent != nil {
			pct := roundTo(*p.GPUPercent, percentDecimals)
			p.GPUPercent = &pct
		}
		if p.GPUTimeSeconds != nil {
			t := roundTo(*p.GPUTimeSeconds, percentDecimals)
			p.GPUTimeSeconds = &t
		}
		s.Processes = append(s.Processes, p)
	}
	for i, g := range r.GPUs {
		g.UtilizationPercent = roundTo(g.UtilizationPercent, percentDecimals)
		load := m.avgs[i].Load().rounded()
		s.GPUs = append(s.GPUs, GPU{GPU: g, Load: load})
		s.Load = s.Load.add(load)
		s.History = append(s.History, append([]float64(nil), m.history[i]...))
	}
	return s
}

// Snapshot returns the most recent snapshot.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snap
}
