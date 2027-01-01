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
