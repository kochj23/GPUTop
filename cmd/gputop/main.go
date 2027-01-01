// Command gputop is top for GPUs, with Unix-style GPU load averages.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
	"github.com/kochj23/GPUTop/internal/server"
	"github.com/kochj23/GPUTop/internal/ui"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.2.0"

const (
	defaultAddr     = "127.0.0.1:9400"
	defaultInterval = time.Second
	minInterval     = 100 * time.Millisecond
	// How long `gputop load` samples when no daemon answers.
	loadSamples       = 3
	daemonTimeout     = time.Second
	shutdownTimeout   = 5 * time.Second
	maxLoadReplyBytes = 1 << 20
)

const usage = `gputop - top for GPUs, with GPU load averages

Usage:
  gputop [--interval 1s]          live display (plain snapshot if not a terminal)
  gputop --once                   one plain-text snapshot, then exit
  gputop --json                   one JSON snapshot, then exit
  gputop load [--addr host:port]  print the 1/5/15 minute GPU load average
  gputop serve [--addr host:port] [--interval 1s]
                                  sample continuously and serve the HTTP API
  gputop version

  --sudo   re-run through sudo for complete data: every user's processes on
           Linux, GPU power on macOS. Works with any command above; 'serve'
           accepts it only on a loopback address. gputop never sees the
           password: sudo asks for it.

Keys in the live display (h or F1 shows them all):
  arrows PgUp PgDn Home End  move      P M N  sort by GPU %, memory, PID
  < > F6  sort column   I  invert      / F3  search    \ F4  filter
  u  user   t F5  idle clients   Space  pause   q F10  quit
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gputop:", err)
		os.Exit(1)
	}
}

// invocation is the full argument list, kept for re-running under sudo.
var invocation []string

func run(args []string) error {
	invocation = args
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version", "-version":
			fmt.Println("gputop", version)
			return nil
		case "help", "--help", "-h", "-help":
			fmt.Print(usage)
			return nil
		case "load":
			return cmdLoad(args[1:])
		case "serve":
			return cmdServe(args[1:])
		case "debug":
			return cmdDebug(args[1:])
		}
	}
	return cmdTop(args)
}

func newFlags(name string) (fs *flag.FlagSet, sudo *bool) {
	fs = flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usage) }
	return fs, fs.Bool("sudo", false, "re-run through sudo for complete data")
}

// maybeElevate re-runs gputop under sudo when --sudo was given and the
// process is not privileged yet. On success it does not return.
func maybeElevate(sudo bool) error {
	if !sudo || collect.Privileged() {
		return nil
	}
	return elevate(stripSudo(invocation))
}

func newMonitor(interval time.Duration) (*monitor.Monitor, error) {
	if interval < minInterval {
		return nil, fmt.Errorf("--interval must be at least %s", minInterval)
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	m := monitor.New(collect.New().Collect, interval, host, version)
	m.Privileged = collect.Privileged()
	return m, nil
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// sampleOnce takes two readings one interval apart so rates exist.
func sampleOnce(m *monitor.Monitor) monitor.Snapshot {
	m.Prime(time.Now())
	time.Sleep(m.Interval())
	return m.Step(time.Now())
}

func cmdTop(args []string) error {
	fs, sudo := newFlags("gputop")
	interval := fs.Duration("interval", defaultInterval, "sampling interval")
	once := fs.Bool("once", false, "print one plain-text snapshot and exit")
	asJSON := fs.Bool("json", false, "print one JSON snapshot and exit")
	// Testing aids, deliberately absent from the usage text.
	frames := fs.Int("frames", 0, "live display: exit after drawing this many frames")
	keys := fs.String("keys", "", "live display: comma-separated key script, one step per frame")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown command %q (try 'gputop help')", fs.Arg(0))
	}
	if err := maybeElevate(*sudo); err != nil {
		return err
	}
	m, err := newMonitor(*interval)
	if err != nil {
		return err
	}

	switch {
	case *asJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(sampleOnce(m))
	case *once || !term.IsTerminal(int(os.Stdout.Fd())):
		for _, line := range ui.Render(sampleOnce(m), ui.Options{}) {
			fmt.Println(line)
		}
		return nil
	}
	ctx, stop := signalContext()
	defer stop()
	return ui.Run(ctx, m, os.Stdin, os.Stdout, ui.RunOptions{Frames: *frames, Keys: *keys})
}

func cmdLoad(args []string) error {
	fs, sudo := newFlags("gputop load")
	addr := fs.String("addr", defaultAddr, "address of a running 'gputop serve'")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if err := maybeElevate(*sudo); err != nil {
		return err
	}

	if reply, err := askDaemon(*addr); err == nil {
		fmt.Println("gpu load average:", ui.FormatLoad(reply.Load))
		fmt.Fprintf(os.Stderr, "(from gputop serve at %s, sampling for %s)\n", *addr, ui.FormatDuration(reply.WindowSeconds))
		return nil
	}

	m, err := newMonitor(defaultInterval)
	if err != nil {
		return err
	}
	m.Prime(time.Now())
	var snap monitor.Snapshot
	for range loadSamples {
		time.Sleep(m.Interval())
		snap = m.Step(time.Now())
	}
	fmt.Println("gpu load average:", ui.FormatLoad(snap.Load))
	fmt.Fprintf(os.Stderr, "(no gputop serve at %s: sampled locally for only %s, so all three figures cover that short window)\n",
		*addr, ui.FormatDuration(snap.WindowSeconds))
	return nil
}

// cmdDebug prints the raw per-process data behind the numbers (Linux DRM
// fdinfo), for bug reports. Undocumented in the usage text on purpose.
func cmdDebug(args []string) error {
	fs, sudo := newFlags("gputop debug")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := maybeElevate(*sudo); err != nil {
		return err
	}
	collect.New().Debug(os.Stdout)
	return nil
}

func askDaemon(addr string) (server.LoadReply, error) {
	var reply server.LoadReply
	client := http.Client{Timeout: daemonTimeout}
	resp, err := client.Get("http://" + addr + "/api/v1/load")
	if err != nil {
		return reply, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return reply, fmt.Errorf("daemon answered %s", resp.Status)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxLoadReplyBytes)).Decode(&reply)
	return reply, err
}

func cmdServe(args []string) error {
	fs, sudo := newFlags("gputop serve")
	addr := fs.String("addr", defaultAddr, "listen address")
	interval := fs.Duration("interval", defaultInterval, "sampling interval")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if err := checkServeSudo(*sudo, *addr); err != nil {
		return err
	}
	if err := maybeElevate(*sudo); err != nil {
		return err
	}
	m, err := newMonitor(*interval)
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()

	srv := server.New(*addr, m.Snapshot)
	if !server.IsLoopback(*addr) {
		fmt.Fprintf(os.Stderr, "gputop: warning: %s is not a loopback address; the API has no authentication and lists process names\n", *addr)
	}

	// Sample until the context ends; the first snapshot exists before the
	// listener accepts anything.
	m.Prime(time.Now())
	time.Sleep(m.Interval())
	m.Step(time.Now())
	go func() {
		ticker := time.NewTicker(m.Interval())
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m.Step(now)
			}
		}
	}()

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	fmt.Fprintf(os.Stderr, "gputop: serving on http://%s (sampling every %s)\n", *addr, *interval)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	fmt.Fprintln(os.Stderr, "gputop: shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	return nil
}
