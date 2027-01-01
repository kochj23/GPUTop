// Package server exposes monitor snapshots over a read-only HTTP API.
package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

// Server timeouts: responses are small and computed from memory, so anything
// slow is a stuck or hostile client.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 16 << 10
)

// LoadReply is the body of /api/v1/load.
type LoadReply struct {
	Timestamp       time.Time     `json:"timestamp"`
	IntervalSeconds float64       `json:"interval_seconds"`
	WindowSeconds   float64       `json:"window_seconds"`
	Load            monitor.Load  `json:"load"`
	GPUs            []GPULoadItem `json:"gpus"`
}

// GPULoadItem is one GPU's load in /api/v1/load.
type GPULoadItem struct {
	Index int          `json:"index"`
	Name  string       `json:"name"`
	Load  monitor.Load `json:"load"`
	// Coverage and UtilizationAgeSeconds: see monitor.GPU.
	Coverage              monitor.Load `json:"load_coverage"`
	UtilizationAgeSeconds *float64     `json:"utilization_age_seconds"`
}

type gpusReply struct {
	Timestamp time.Time     `json:"timestamp"`
	GPUs      []monitor.GPU `json:"gpus"`
}

type processesReply struct {
	Timestamp time.Time         `json:"timestamp"`
	Partial   bool              `json:"partial"`
	Processes []collect.Process `json:"processes"`
	Notes     []string          `json:"notes"`
}

// New returns an http.Server with conservative timeouts serving Handler.
func New(addr string, snapshot func() monitor.Snapshot) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           Handler(snapshot, IsLoopback(addr)),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
}

// IsLoopback reports whether a listen address is loopback-only.
func IsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Handler serves the API. With localOnly set (the default loopback bind) it
// also refuses requests whose Host header is not a loopback name, which stops
// a web page from reaching the API through DNS rebinding.
func Handler(snapshot func() monitor.Snapshot, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/api/v1/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, snapshot())
	})
	mux.HandleFunc("/api/v1/gpus", func(w http.ResponseWriter, _ *http.Request) {
		s := snapshot()
		writeJSON(w, gpusReply{Timestamp: s.Timestamp, GPUs: s.GPUs})
	})
	mux.HandleFunc("/api/v1/processes", func(w http.ResponseWriter, _ *http.Request) {
		s := snapshot()
		writeJSON(w, processesReply{Timestamp: s.Timestamp, Partial: s.Partial, Processes: s.Processes, Notes: s.Notes})
	})
	mux.HandleFunc("/api/v1/load", func(w http.ResponseWriter, _ *http.Request) {
		s := snapshot()
		reply := LoadReply{
			Timestamp: s.Timestamp, IntervalSeconds: s.IntervalSeconds,
			WindowSeconds: s.WindowSeconds, Load: s.Load, GPUs: []GPULoadItem{},
		}
		for _, g := range s.GPUs {
			reply.GPUs = append(reply.GPUs, GPULoadItem{
				Index: g.Index, Name: g.Name, Load: g.Load,
				Coverage: g.Coverage, UtilizationAgeSeconds: g.UtilizationAgeSeconds,
			})
		}
		writeJSON(w, reply)
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		fmt.Fprint(w, Metrics(snapshot()))
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "read-only API: GET only", http.StatusMethodNotAllowed)
			return
		}
		if localOnly && !localHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func localHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Printf("gputop: writing response: %v", err)
	}
}

// Metrics renders a snapshot in the Prometheus text exposition format.
func Metrics(s monitor.Snapshot) string {
	var b strings.Builder
	family := func(name, help string, value func(g monitor.GPU) (float64, bool)) {
		header := false
		for _, g := range s.GPUs {
			v, ok := value(g)
			if !ok {
				continue
			}
			if !header {
				fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
				header = true
			}
			fmt.Fprintf(&b, "%s{gpu=\"%d\",name=\"%s\",vendor=\"%s\"} %s\n",
				name, g.Index, escapeLabel(g.Name), escapeLabel(g.Vendor), formatFloat(v))
		}
	}
	always := func(f func(g monitor.GPU) float64) func(monitor.GPU) (float64, bool) {
		return func(g monitor.GPU) (float64, bool) { return f(g), true }
	}
	bytesOf := func(f func(g monitor.GPU) *uint64) func(monitor.GPU) (float64, bool) {
		return func(g monitor.GPU) (float64, bool) {
			if p := f(g); p != nil {
				return float64(*p), true
			}
			return 0, false
		}
	}
	floatOf := func(f func(g monitor.GPU) *float64) func(monitor.GPU) (float64, bool) {
		return func(g monitor.GPU) (float64, bool) {
			if p := f(g); p != nil {
				return *p, true
			}
			return 0, false
		}
	}

	family("gputop_gpu_utilization_ratio", "GPU utilisation, 0..1.",
		always(func(g monitor.GPU) float64 { return g.UtilizationPercent / 100 }))
	family("gputop_gpu_memory_used_bytes", "GPU memory in use.",
		bytesOf(func(g monitor.GPU) *uint64 { return g.MemoryUsedBytes }))
	family("gputop_gpu_memory_total_bytes", "GPU memory size.",
		bytesOf(func(g monitor.GPU) *uint64 { return g.MemoryTotalBytes }))
	family("gputop_gpu_shared_memory_used_bytes", "Shared (system) memory in use by the GPU.",
		bytesOf(func(g monitor.GPU) *uint64 { return g.SharedMemoryUsedBytes }))
	family("gputop_gpu_shared_memory_total_bytes", "Shared (system) memory available to the GPU.",
		bytesOf(func(g monitor.GPU) *uint64 { return g.SharedMemoryTotalBytes }))
	family("gputop_gpu_temperature_celsius", "GPU temperature.",
		floatOf(func(g monitor.GPU) *float64 { return g.TemperatureCelsius }))
	family("gputop_gpu_power_watts", "GPU power draw.",
		floatOf(func(g monitor.GPU) *float64 { return g.PowerWatts }))
	family("gputop_gpu_load1", "GPU load average over 1 minute: smoothed utilisation, 1.0 = one GPU fully busy. Not a queue length.",
		always(func(g monitor.GPU) float64 { return g.Load.Load1 }))
	family("gputop_gpu_load5", "GPU load average over 5 minutes.",
		always(func(g monitor.GPU) float64 { return g.Load.Load5 }))
	family("gputop_gpu_load15", "GPU load average over 15 minutes.",
		always(func(g monitor.GPU) float64 { return g.Load.Load15 }))
	family("gputop_gpu_load1_coverage", "Fraction of the 1 minute window backed by samples, 0..1.",
		always(func(g monitor.GPU) float64 { return g.Coverage.Load1 }))
	family("gputop_gpu_load5_coverage", "Fraction of the 5 minute window backed by samples, 0..1.",
		always(func(g monitor.GPU) float64 { return g.Coverage.Load5 }))
	family("gputop_gpu_load15_coverage", "Fraction of the 15 minute window backed by samples, 0..1.",
		always(func(g monitor.GPU) float64 { return g.Coverage.Load15 }))
	family("gputop_gpu_utilization_age_seconds", "Seconds since this GPU last gave a utilisation reading.",
		floatOf(func(g monitor.GPU) *float64 { return g.UtilizationAgeSeconds }))

	single := func(name, help string, v float64) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n", name, help, name, name, formatFloat(v))
	}
	single("gputop_load1", "Host GPU load average over 1 minute (sum over GPUs).", s.Load.Load1)
	single("gputop_load5", "Host GPU load average over 5 minutes (sum over GPUs).", s.Load.Load5)
	single("gputop_load15", "Host GPU load average over 15 minutes (sum over GPUs).", s.Load.Load15)
	single("gputop_window_seconds", "How long gputop has been sampling; averages cover at most this long.", s.WindowSeconds)
	return b.String()
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
