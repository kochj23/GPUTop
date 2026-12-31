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
var version = "0.1.0"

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

Keys in the live display: q quit, p sort by GPU %, m sort by memory.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gputop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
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
		}
	}
	return cmdTop(args)
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usage) }
	return fs
}

func newMonitor(interval time.Duration) (*monitor.Monitor, error) {
	if interval < minInterval {
		return nil, fmt.Errorf("--interval must be at least %s", minInterval)
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return monitor.New(collect.New().Collect, interval, host, version), nil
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
	fs := newFlags("gputop")
	interval := fs.Duration("interval", defaultInterval, "sampling interval")
	once := fs.Bool("once", false, "print one plain-text snapshot and exit")
	asJSON := fs.Bool("json", false, "print one JSON snapshot and exit")
	frames := fs.Int("frames", 0, "live display: exit after drawing this many frames (for testing)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown command %q (try 'gputop help')", fs.Arg(0))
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
	return ui.Run(ctx, m, os.Stdin, os.Stdout, *frames)
}

func cmdLoad(args []string) error {
	fs := newFlags("gputop load")
	addr := fs.String("addr", defaultAddr, "address of a running 'gputop serve'")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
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
	fs := newFlags("gputop serve")
	addr := fs.String("addr", defaultAddr, "listen address")
	interval := fs.Duration("interval", defaultInterval, "sampling interval")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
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
