package monitor

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/kochj23/GPUTop/internal/collect"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func feed(a *Average, u float64, d time.Duration) {
	for range int(d / time.Second) {
		a.Update(u, time.Second)
	}
}

func TestAverageConvergesToInput(t *testing.T) {
	a := NewAverage()
	feed(a, 0.7, 2*time.Hour)
	l := a.Load()
	for name, v := range map[string]float64{"load1": l.Load1, "load5": l.Load5, "load15": l.Load15} {
		if !near(v, 0.7, 1e-3) {
			t.Errorf("%s = %v, want 0.7", name, v)
		}
	}
}

func TestAveragePeggedGPUIsOne(t *testing.T) {
	a := NewAverage()
	feed(a, 1, time.Hour)
	if l := a.Load(); !near(l.Load1, 1, 1e-6) {
		t.Errorf("load1 = %v, want 1.00 for a pegged GPU", l.Load1)
	}
}

// After a long busy period, idle time decays each average by exp(-t/period),
// exactly as the kernel's load average does.
func TestAverageDecaysLikeTheKernel(t *testing.T) {
	a := NewAverage()
	feed(a, 1, 3*time.Hour)
	feed(a, 0, time.Minute)
	l := a.Load()
	if want := math.Exp(-1); !near(l.Load1, want, 1e-3) {
		t.Errorf("load1 after 1 idle minute = %v, want %v", l.Load1, want)
	}
	if want := math.Exp(-1.0 / 5); !near(l.Load5, want, 1e-3) {
		t.Errorf("load5 after 1 idle minute = %v, want %v", l.Load5, want)
	}
	if want := math.Exp(-1.0 / 15); !near(l.Load15, want, 1e-3) {
		t.Errorf("load15 after 1 idle minute = %v, want %v", l.Load15, want)
	}
	if !(l.Load1 < l.Load5 && l.Load5 < l.Load15) {
		t.Errorf("shorter periods must decay faster: %+v", l)
	}
}

// One update is the documented recurrence load = load*e + u*(1-e).
func TestAverageRecurrence(t *testing.T) {
	a := NewAverage()
	feed(a, 1, 3*time.Hour) // weight ~ 1, load ~ 1
	a.Update(0.25, 2*time.Second)
	e := math.Exp(-2.0 / 60)
	if want := 1*e + 0.25*(1-e); !near(a.Load().Load1, want, 1e-9) {
		t.Errorf("load1 = %v, want %v", a.Load().Load1, want)
	}
}

// A short window reports the average over that window, not a figure still
// climbing from zero: three seconds of a pegged GPU is a load of 1.00.
func TestAverageShortWindowIsNotBiasedTowardZero(t *testing.T) {
	a := NewAverage()
	feed(a, 1, 3*time.Second)
	l := a.Load()
	if !near(l.Load1, 1, 1e-9) || !near(l.Load15, 1, 1e-9) {
		t.Errorf("load after 3 s pegged = %+v, want 1.00", l)
	}
}

func TestAverageEmptyAndBadInterval(t *testing.T) {
	a := NewAverage()
	a.Update(1, 0)
	a.Update(1, -time.Second)
	if l := a.Load(); l != (Load{}) {
		t.Errorf("no valid samples: %+v, want zeros", l)
	}
}

func fakeCollector(utils ...float64) func() collect.Reading {
	return func() collect.Reading {
		var r collect.Reading
		for i, u := range utils {
			r.GPUs = append(r.GPUs, collect.GPU{Index: i, Name: "Fake", Vendor: "Test", UtilizationPercent: u})
		}
		r.Processes = []collect.Process{{PID: 1, Name: "p"}}
		r.Partial = true
		r.Notes = []string{"a note"}
		return r
	}
}

func TestMonitorWindowSeconds(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New(fakeCollector(50), time.Second, "example-host", "test")
	if s := m.Snapshot(); s.WindowSeconds != 0 || s.GPUs == nil || s.Processes == nil || s.Notes == nil {
		t.Errorf("snapshot before sampling: %+v", s)
	}
	m.Prime(start)
	if m.Snapshot().WindowSeconds != 0 {
		t.Error("priming must not count towards the window")
	}
	var s Snapshot
	for i := 1; i <= 20; i++ {
		s = m.Step(start.Add(time.Duration(i) * time.Second))
	}
	if s.WindowSeconds != 20 || s.IntervalSeconds != 1 {
		t.Errorf("window = %v interval = %v, want 20 and 1", s.WindowSeconds, s.IntervalSeconds)
	}
	if !s.Timestamp.Equal(start.Add(20 * time.Second)) {
		t.Errorf("timestamp = %v", s.Timestamp)
	}
}

func TestMonitorHostLoadIsSumOverGPUs(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New(fakeCollector(100, 50), time.Second, "example-host", "test")
	m.Prime(start)
	s := m.Step(start.Add(time.Second))
	if !near(s.GPUs[0].Load.Load1, 1, 1e-9) || !near(s.GPUs[1].Load.Load1, 0.5, 1e-9) {
		t.Errorf("per-GPU load = %+v %+v", s.GPUs[0].Load, s.GPUs[1].Load)
	}
	if !near(s.Load.Load1, 1.5, 1e-9) || !near(s.Load.Load15, 1.5, 1e-9) {
		t.Errorf("host load = %+v, want 1.5", s.Load)
	}
	if !s.Partial || len(s.Notes) != 1 || len(s.Processes) != 1 {
		t.Errorf("reading not carried into snapshot: %+v", s)
	}
}

func TestMonitorHistoryIsBounded(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New(fakeCollector(10), time.Second, "h", "v")
	m.Prime(start)
	var s Snapshot
	for i := 1; i <= historyLen+30; i++ {
		s = m.Step(start.Add(time.Duration(i) * time.Second))
	}
	if len(s.History) != 1 || len(s.History[0]) != historyLen {
		t.Errorf("history length = %d, want %d", len(s.History[0]), historyLen)
	}
}

func TestSnapshotJSONFieldNames(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New(fakeCollector(25), time.Second, "example-host", "test")
	m.Prime(start)
	b, err := json.Marshal(m.Step(start.Add(time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"host", "platform", "version", "timestamp", "interval_seconds", "window_seconds", "load", "gpus", "processes", "partial", "privileged", "notes"} {
		if _, ok := top[key]; !ok {
			t.Errorf("snapshot JSON lacks %q", key)
		}
	}
	if _, ok := top["History"]; ok || len(top) != 12 {
		t.Errorf("unexpected top-level keys: %s", b)
	}
	var gpus []map[string]json.RawMessage
	if err := json.Unmarshal(top["gpus"], &gpus); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"index", "name", "vendor", "utilization_percent", "utilization_source", "memory_used_bytes", "memory_total_bytes", "shared_memory_used_bytes", "shared_memory_total_bytes", "temperature_celsius", "power_watts", "load"} {
		if _, ok := gpus[0][key]; !ok {
			t.Errorf("gpu JSON lacks %q", key)
		}
	}
	// Unknown values are present as null, not omitted.
	if string(gpus[0]["temperature_celsius"]) != "null" {
		t.Errorf("temperature_celsius = %s, want null", gpus[0]["temperature_celsius"])
	}
}

// scripted is a one-GPU collector whose reading the test changes as it goes.
type scripted struct {
	util   float64
	source string
	absent bool
}

func (c *scripted) read() collect.Reading {
	if c.absent {
		return collect.Reading{}
	}
	return collect.Reading{GPUs: []collect.GPU{{Name: "Fake", UtilizationPercent: c.util, UtilizationSource: c.source}}}
}

// busyFor runs a monitor at one sample a second for the given time.
func busyFor(c *scripted, d time.Duration) (*Monitor, time.Time, Snapshot) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New(c.read, time.Second, "h", "v")
	m.Prime(now)
	var s Snapshot
	for range int(d / time.Second) {
		now = now.Add(time.Second)
		s = m.Step(now)
	}
	return m, now, s
}

func TestCoverageGrowsWithSampling(t *testing.T) {
	c := &scripted{util: 100, source: collect.SourceBusyFile}
	_, _, s := busyFor(c, 20*time.Minute)
	g := s.GPUs[0]
	if !near(g.Coverage.Load1, 1, 1e-3) || g.Coverage.Load15 > 0.75 || g.Coverage.Load15 < 0.7 {
		t.Errorf("coverage after 20 min = %+v, want ~1 and ~0.74", g.Coverage)
	}
	if g.UtilizationAgeSeconds == nil || *g.UtilizationAgeSeconds != 0 {
		t.Errorf("age of a fresh reading = %v, want 0", g.UtilizationAgeSeconds)
	}
	if len(s.Notes) != 0 {
		t.Errorf("fully observed GPU got notes: %v", s.Notes)
	}
}

func TestMissingReadingIsNotIdle(t *testing.T) {
	for name, lose := range map[string]func(*scripted){
		"no source":  func(c *scripted) { c.util, c.source = 0, collect.SourceNone },
		"gpu absent": func(c *scripted) { c.absent = true },
	} {
		c := &scripted{util: 100, source: collect.SourceBusyFile}
		m, now, _ := busyFor(c, 10*time.Minute)
		lose(c)
		var s Snapshot
		for range 120 {
			now = now.Add(time.Second)
			s = m.Step(now)
		}
		if c.absent {
			// The GPU is gone from the snapshot; bring it back to look at it.
			c.absent = false
			c.source = collect.SourceNone
			now = now.Add(time.Second)
			s = m.Step(now)
		}
		g := s.GPUs[0]
		if !near(g.Load.Load1, 1, 1e-3) {
			t.Errorf("%s: load1 = %v after two unobserved minutes; a gap must not read as idle", name, g.Load.Load1)
		}
		if g.Coverage.Load1 > 0.15 {
			t.Errorf("%s: coverage1 = %v, want it to have dropped", name, g.Coverage.Load1)
		}
		if g.UtilizationAgeSeconds == nil || *g.UtilizationAgeSeconds < 120 {
			t.Errorf("%s: age = %v, want >= 120", name, g.UtilizationAgeSeconds)
		}
		if len(s.Notes) != 1 {
			t.Errorf("%s: want one coverage note, got %v", name, s.Notes)
		}
	}
}

func TestLongGapIsNotFilledWithTheNextSample(t *testing.T) {
	c := &scripted{util: 100, source: collect.SourceBusyFile}
	m, now, _ := busyFor(c, 15*time.Minute)
	c.util = 0
	s := m.Step(now.Add(10 * time.Minute)) // e.g. the machine slept
	g := s.GPUs[0]
	// The idle sample vouches for three intervals, not ten minutes: the
	// 15 minute figure still reflects the busy quarter hour before the gap.
	if g.Load.Load15 < 0.95 {
		t.Errorf("load15 = %v; one idle sample after a gap rewrote ten unobserved minutes", g.Load.Load15)
	}
	if g.Coverage.Load1 > 0.1 {
		t.Errorf("coverage1 = %v, want close to 0 after a ten minute gap", g.Coverage.Load1)
	}
}

func TestSourceChangeRestartsTheAverage(t *testing.T) {
	c := &scripted{util: 90, source: collect.SourceRC6}
	m, now, _ := busyFor(c, 10*time.Minute)
	c.util, c.source = 10, collect.SourceFdinfo
	g := m.Step(now.Add(time.Second)).GPUs[0]
	if !near(g.Load.Load1, 0.1, 1e-9) || !near(g.Load.Load15, 0.1, 1e-9) {
		t.Errorf("load after source change = %+v, want 0.10 throughout (no mixing of sources)", g.Load)
	}
	if g.Coverage.Load1 > 0.05 {
		t.Errorf("coverage1 = %v, want near 0 right after a restart", g.Coverage.Load1)
	}
}
