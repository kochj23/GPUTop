//go:build !darwin && !linux && !windows

package collect

import "runtime"

// Collector is a stub on platforms without a GPU data source.
type Collector struct{}

// New returns the collector for this platform.
func New() *Collector { return &Collector{} }

// Collect reports that nothing is available here.
func (c *Collector) Collect() Reading {
	return Reading{Notes: []string{"GPU statistics are not implemented on " + runtime.GOOS}}
}
