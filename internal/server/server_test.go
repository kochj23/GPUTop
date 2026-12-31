package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

func u64(v uint64) *uint64   { return &v }
func f64(v float64) *float64 { return &v }
func testSnapshot() monitor.Snapshot {
	return monitor.Snapshot{
		Host: "example-host", Platform: "linux/amd64", Version: "test",
		Timestamp:       time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		IntervalSeconds: 1, WindowSeconds: 1200,
		Load: monitor.Load{Load1: 0.92, Load5: 0.31, Load15: 0.12},
		GPUs: []monitor.GPU{
			{GPU: collect.GPU{
				Index: 0, Name: `Radeon "Test" \ GPU`, Vendor: "AMD",
				UtilizationPercent: 42, UtilizationSource: collect.SourceBusyFile,
				MemoryUsedBytes: u64(1 << 30), MemoryTotalBytes: u64(8 << 30),
				TemperatureCelsius: f64(58), PowerWatts: f64(33.2),
			}, Load: monitor.Load{Load1: 0.42, Load5: 0.31, Load15: 0.12}},
			{GPU: collect.GPU{Index: 1, Name: "Arc", Vendor: "Intel", UtilizationPercent: 50, UtilizationSource: collect.SourceRC6},
				Load: monitor.Load{Load1: 0.5}},
		},
		Processes: []collect.Process{{PID: 2100, Name: "llama-server", GPUIndex: 0, GPUPercent: f64(40), MemoryBytes: u64(5 << 30)}},
		Partial:   true,
		Notes:     []string{"process list is partial"},
	}
}

func get(t *testing.T, h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if host == "" {
		host = "127.0.0.1:9400"
	}
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var v map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("not JSON: %v: %q", err, rec.Body.String())
	}
	return v
}

func handler() http.Handler { return Handler(testSnapshot, true) }

func TestSnapshotEndpoint(t *testing.T) {
	v := decode(t, get(t, handler(), http.MethodGet, "/api/v1/snapshot", "127.0.0.1:9400"))
	if v["host"] != "example-host" || v["window_seconds"] != 1200.0 || v["partial"] != true {
		t.Errorf("snapshot = %v", v)
	}
	if load := v["load"].(map[string]any); load["load1"] != 0.92 || load["load5"] != 0.31 || load["load15"] != 0.12 {
		t.Errorf("load = %v", load)
	}
	gpu := v["gpus"].([]any)[0].(map[string]any)
	if gpu["utilization_percent"] != 42.0 || gpu["memory_total_bytes"] != float64(8<<30) || gpu["utilization_source"] != "gpu_busy_percent" {
		t.Errorf("gpu = %v", gpu)
	}
	if second := v["gpus"].([]any)[1].(map[string]any); second["temperature_celsius"] != nil {
		t.Errorf("unknown temperature = %v, want null", second["temperature_celsius"])
	}
	proc := v["processes"].([]any)[0].(map[string]any)
	if proc["pid"] != 2100.0 || proc["gpu_percent"] != 40.0 || proc["name"] != "llama-server" {
		t.Errorf("process = %v", proc)
	}
}

func TestGPUsEndpoint(t *testing.T) {
	v := decode(t, get(t, handler(), http.MethodGet, "/api/v1/gpus", "localhost:9400"))
	if len(v["gpus"].([]any)) != 2 || v["timestamp"] != "2026-01-01T00:00:00Z" {
		t.Errorf("gpus = %v", v)
	}
	if _, has := v["processes"]; has {
		t.Error("/api/v1/gpus leaks the process list")
	}
}

func TestProcessesEndpoint(t *testing.T) {
	v := decode(t, get(t, handler(), http.MethodGet, "/api/v1/processes", ""))
	if len(v["processes"].([]any)) != 1 || v["partial"] != true || len(v["notes"].([]any)) != 1 {
		t.Errorf("processes = %v", v)
	}
}

func TestLoadEndpoint(t *testing.T) {
	rec := get(t, handler(), http.MethodGet, "/api/v1/load", "")
	v := decode(t, rec)
	if v["window_seconds"] != 1200.0 || v["interval_seconds"] != 1.0 {
		t.Errorf("load = %v", v)
	}
	gpus := v["gpus"].([]any)
	if len(gpus) != 2 || gpus[0].(map[string]any)["load"].(map[string]any)["load1"] != 0.42 {
		t.Errorf("per-GPU load = %v", gpus)
	}
	// The CLI decodes this endpoint into LoadReply.
	var reply LoadReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply.Load.Load1 != 0.92 || reply.WindowSeconds != 1200 {
		t.Errorf("LoadReply = %+v, err %v", reply, err)
	}
}

func TestHealthz(t *testing.T) {
	if v := decode(t, get(t, handler(), http.MethodGet, "/healthz", "")); v["status"] != "ok" {
		t.Errorf("healthz = %v", v)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	rec := get(t, handler(), http.MethodGet, "/metrics", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("status %d, Content-Type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	labels := `{gpu="0",name="Radeon \"Test\" \\ GPU",vendor="AMD"}`
	for _, want := range []string{
		"# TYPE gputop_gpu_utilization_ratio gauge\n",
		"gputop_gpu_utilization_ratio" + labels + " 0.42\n",
		"gputop_gpu_memory_used_bytes" + labels + " 1.073741824e+09\n",
		"gputop_gpu_memory_total_bytes" + labels + " 8.589934592e+09\n",
		"gputop_gpu_temperature_celsius" + labels + " 58\n",
		"gputop_gpu_power_watts" + labels + " 33.2\n",
		"gputop_gpu_load1" + labels + " 0.42\n",
		"gputop_gpu_load5" + labels + " 0.31\n",
		"gputop_gpu_load15" + labels + " 0.12\n",
		`gputop_gpu_utilization_ratio{gpu="1",name="Arc",vendor="Intel"} 0.5` + "\n",
		"gputop_load1 0.92\n",
		"gputop_window_seconds 1200\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	// GPU 1 has no temperature, power or memory: no sample, rather than 0.
	for _, absent := range []string{`gputop_gpu_temperature_celsius{gpu="1"`, `gputop_gpu_power_watts{gpu="1"`, `gputop_gpu_memory_used_bytes{gpu="1"`} {
		if strings.Contains(body, absent) {
			t.Errorf("metrics contain %q for a GPU without that value", absent)
		}
	}
	// Every non-comment line is "name[{labels}] value".
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if !strings.HasPrefix(line, "#") && len(strings.Fields(line[strings.LastIndex(line, "}")+1:])) != 1 && !strings.HasPrefix(line, "gputop_load") && !strings.HasPrefix(line, "gputop_window") {
			t.Errorf("malformed metric line %q", line)
		}
	}
}

func TestMetricsWithNoGPUs(t *testing.T) {
	body := Metrics(monitor.Snapshot{})
	if strings.Contains(body, "gputop_gpu_") || !strings.Contains(body, "gputop_load1 0\n") {
		t.Errorf("metrics for an empty snapshot:\n%s", body)
	}
}

func TestNonGETRejected(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodHead, http.MethodOptions} {
		for _, path := range []string{"/api/v1/snapshot", "/metrics", "/healthz"} {
			rec := get(t, handler(), method, path, "")
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
				t.Errorf("%s %s = %d (Allow %q), want 405 with Allow: GET", method, path, rec.Code, rec.Header().Get("Allow"))
			}
		}
	}
}

func TestUnknownPath(t *testing.T) {
	if rec := get(t, handler(), http.MethodGet, "/api/v1/nope", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := get(t, handler(), http.MethodGet, "/api/v1/load", "")
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", rec.Header())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("API must not enable cross-origin reads")
	}
}

// A loopback-bound daemon refuses foreign Host headers (DNS rebinding); a
// daemon the operator bound elsewhere accepts them.
func TestHostCheck(t *testing.T) {
	for host, want := range map[string]int{
		"127.0.0.1:9400": http.StatusOK, "localhost:9400": http.StatusOK, "[::1]:9400": http.StatusOK,
		"localhost": http.StatusOK, "rebind.example.com:9400": http.StatusForbidden, "": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		handler().ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q = %d, want %d", host, rec.Code, want)
		}
	}
	if rec := get(t, Handler(testSnapshot, false), http.MethodGet, "/healthz", "gpu-box.example.com:9400"); rec.Code != http.StatusOK {
		t.Errorf("non-loopback daemon rejected its own host: %d", rec.Code)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:9400": true, "localhost:9400": true, "[::1]:9400": true,
		":9400": false, "0.0.0.0:9400": false, "gpu-box.example.com:9400": false, "nonsense": false,
	} {
		if got := IsLoopback(addr); got != want {
			t.Errorf("IsLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestServerTimeoutsSet(t *testing.T) {
	srv := New("127.0.0.1:0", testSnapshot)
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 || srv.IdleTimeout == 0 {
		t.Errorf("a timeout is unset: %+v", srv)
	}
}
