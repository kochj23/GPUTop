//go:build !darwin && !linux && !windows

package collect

import (
	"fmt"
	"io"
	"runtime"
)

// Collector is a stub on platforms without a GPU data source.
type Collector struct{}

// New returns the collector for this platform.
func New() *Collector { return &Collector{} }

// Debug has no raw data to show on this platform.
func (c *Collector) Debug(w io.Writer) {
	fmt.Fprintln(w, "gputop debug dumps DRM fdinfo and is only meaningful on Linux")
}

// Collect reports that nothing is available here.
func (c *Collector) Collect() Reading {
	return Reading{Notes: []string{"GPU statistics are not implemented on " + runtime.GOOS}}
}
