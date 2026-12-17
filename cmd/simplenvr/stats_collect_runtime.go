package main

import "runtime"

// resStatRuntime is the application's own Go runtime figures. GCCycles and GCPauseNs are running totals since the
// process started; the sampler turns them into per-interval changes with resStatDelta.
type resStatRuntime struct {
	HeapInuse   uint64
	HeapObjects uint64
	Goroutines  uint64
	GCCycles    uint64
	GCPauseNs   uint64
}

// readResStatRuntime calls runtime.ReadMemStats, which stops the world for a very short time. It is meant to be
// called once per sampling interval, not in a loop.
func readResStatRuntime() resStatRuntime {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return resStatRuntime{
		HeapInuse:   m.HeapInuse,
		HeapObjects: m.HeapObjects,
		Goroutines:  uint64(runtime.NumGoroutine()),
		GCCycles:    uint64(m.NumGC),
		GCPauseNs:   m.PauseTotalNs,
	}
}
