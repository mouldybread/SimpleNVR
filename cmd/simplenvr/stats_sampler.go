package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// The statistics sampler (docs/specs/instrumentation.md, ST3c). Once a minute it reads the ST1 collectors and the
// ST2 counters, appends one raw row, and at the UTC day boundary turns the finished day into a summary, a history
// row and the trims, then deletes that day's raw file. Raw samples are kept no longer than needed: only today's
// file stays, plus any earlier day whose summary has not been written yet, and a safety cap removes raw files
// older than resStatRawKeepDays so a day that cannot be summarised cannot fill the disk.
//
// main.go starts it only when SIMPLENVR_STATS=1. A statistics failure must never reach recording: every error is
// logged once and swallowed, and a panic inside a tick is recovered.

const (
	resStatEnvEnable   = "SIMPLENVR_STATS"
	resStatEnvDir      = "SIMPLENVR_STATS_DIR"
	resStatDefaultDir  = "/recordings/.stats"
	resStatInterval    = 60 * time.Second
	resStatRawKeepDays = 3
)

// resStatEnabled is true only when SIMPLENVR_STATS is exactly 1.
func resStatEnabled() bool { return os.Getenv(resStatEnvEnable) == "1" }

func resStatDirFromEnv() string {
	if dir := os.Getenv(resStatEnvDir); dir != "" {
		return dir
	}
	return resStatDefaultDir
}

// resStatSamplerThresholds are the default thresholds with one change. The filesystem pruner starts removing days
// 2 points below the ceiling and then holds usage near that line, so the default 2-point margin would warn on
// every healthy full disk. With a margin of 0 the rule warns when usage has been at or above the ceiling itself
// for 3 days running, which means pruning is not holding it.
func resStatSamplerThresholds() resStatThresholds {
	th := resStatDefaultThresholds
	th.CeilingMarginPoints = 0
	return th
}

// resStatFS is the recording filesystem as the sampler sees it. UsedPct is used over used plus available, as df
// reports it, so blocks reserved for root do not count as free. The sampler replaces it with the figure the
// filesystem pruner uses when that can be read, so the two always agree.
type resStatFS struct {
	FreeBytes  uint64
	UsedPct    float64
	InodesFree uint64
}

func collectResStatFS(path string) (resStatFS, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return resStatFS{}, err
	}
	blockSize := uint64(st.Bsize)
	total, free, avail := uint64(st.Blocks), uint64(st.Bfree), uint64(st.Bavail)
	out := resStatFS{FreeBytes: avail * blockSize, InodesFree: uint64(st.Ffree)}
	if total >= free {
		if used := total - free; used+avail > 0 {
			out.UsedPct = float64(used) / float64(used+avail) * 100
		}
	}
	return out, nil
}

// resStatReadings is everything read at one instant. The Has fields say which sources answered.
type resStatReadings struct {
	At         time.Time
	IO         resStatIOSample
	HasIO      bool
	Cgroup     resStatCgroup
	Pressure   resStatPressureSet
	Net        resStatNet
	HasNet     bool
	Runtime    resStatRuntime
	FDs        int
	HasFDs     bool
	FDLimit    uint64
	HasFDLimit bool
	FS         resStatFS
	HasFS      bool
}

func resStatMs(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// resStatCameraText renders restarts per camera as "id:n;id:n" in id order.
func resStatCameraText(restarts map[string]uint64) string {
	ids := make([]string, 0, len(restarts))
	for id := range restarts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf("%s:%d", id, restarts[id]))
	}
	return strings.Join(parts, ";")
}

// resStatBuildSample turns two readings and the counters drained between them into one raw row. It is a pure
// function. A change needs both readings to have the source; a source that is missing now or before leaves its
// columns out, so a missing source is never written as 0. Without a previous reading no change is written.
func resStatBuildSample(prev, cur resStatReadings, havePrev bool, snap resStatCounterSnapshot) resStatSample {
	s := resStatSample{Time: cur.At.UTC()}
	delta := func(p, c uint64) float64 { return float64(resStatDelta(p, c)) }

	if havePrev {
		s.set("interval_s", cur.At.Sub(prev.At).Seconds())
		if cur.HasIO && prev.HasIO {
			c, p := cur.IO.Total(), prev.IO.Total()
			s.set("io_wchar", delta(p.Wchar, c.Wchar))
			s.set("io_rchar", delta(p.Rchar, c.Rchar))
			s.set("io_syscw", delta(p.Syscw, c.Syscw))
			s.set("io_syscr", delta(p.Syscr, c.Syscr))
			s.set("io_write_bytes", delta(p.WriteBytes, c.WriteBytes))
			s.set("io_read_bytes", delta(p.ReadBytes, c.ReadBytes))
			s.set("io_cancelled_write_bytes", delta(p.CancelledWriteBytes, c.CancelledWriteBytes))
		}
		cg, pg := cur.Cgroup, prev.Cgroup
		if cg.HasIO && pg.HasIO {
			s.set("cg_io_rbytes", delta(pg.IO.RBytes, cg.IO.RBytes))
			s.set("cg_io_wbytes", delta(pg.IO.WBytes, cg.IO.WBytes))
		}
		if cg.HasCPU && pg.HasCPU {
			s.set("cg_cpu_usec", delta(pg.CPUUsageUsec, cg.CPUUsageUsec))
			s.set("cg_cpu_throttled_usec", delta(pg.CPUThrottledUsec, cg.CPUThrottledUsec))
			s.set("cg_cpu_nr_throttled", delta(pg.CPUNrThrottled, cg.CPUNrThrottled))
		}
		if cg.HasMemEvents && pg.HasMemEvents {
			s.set("cg_oom_kill", delta(pg.OOMKill, cg.OOMKill))
		}
		if cur.HasNet && prev.HasNet {
			s.set("net_rx_bytes", delta(prev.Net.RxBytes, cur.Net.RxBytes))
			s.set("net_tx_bytes", delta(prev.Net.TxBytes, cur.Net.TxBytes))
		}
		s.set("go_gc_cycles", delta(prev.Runtime.GCCycles, cur.Runtime.GCCycles))
		s.set("go_gc_pause_ns", delta(prev.Runtime.GCPauseNs, cur.Runtime.GCPauseNs))
	}

	if p := cur.Pressure; p.HasIO {
		if p.IO.Some.Present {
			s.set("psi_io_some_avg10", p.IO.Some.Avg10)
			s.set("psi_io_some_avg60", p.IO.Some.Avg60)
			s.set("psi_io_some_avg300", p.IO.Some.Avg300)
		}
		if p.IO.Full.Present {
			s.set("psi_io_full_avg60", p.IO.Full.Avg60)
		}
	}
	if p := cur.Pressure; p.HasMem && p.Mem.Some.Present {
		s.set("psi_mem_some_avg60", p.Mem.Some.Avg60)
	}
	if p := cur.Pressure; p.HasCPU && p.CPU.Some.Present {
		s.set("psi_cpu_some_avg60", p.CPU.Some.Avg60)
	}
	cg := cur.Cgroup
	if cg.HasMemStat {
		s.set("cg_mem_file_dirty", float64(cg.MemFileDirty))
		s.set("cg_mem_file_writeback", float64(cg.MemFileWriteback))
		s.set("cg_mem_anon", float64(cg.MemAnon))
	}
	if cg.HasMemCurrent {
		s.set("cg_mem_current", float64(cg.MemCurrent))
	}
	if cg.HasMemPeak {
		s.set("cg_mem_peak", float64(cg.MemPeak))
	}

	s.set("pub_count", float64(snap.PubCount))
	s.set("pub_bytes", float64(snap.PubBytes))
	s.set("pub_failed", float64(snap.PubFailed))
	if snap.PubTiming.Count > 0 {
		s.set("pub_ms_p50", resStatMs(snap.PubTiming.P50))
		s.set("pub_ms_p95", resStatMs(snap.PubTiming.P95))
		s.set("pub_ms_max", resStatMs(snap.PubTiming.Max))
	}
	s.set("pub_queue_refused", float64(snap.QueueRefused))
	s.set("pub_queue_max", float64(snap.QueueMax))
	s.set("pruned_files", float64(snap.PrunedFiles))
	s.set("pruned_bytes", float64(snap.PrunedBytes))
	s.set("recorder_restarts", float64(snap.RecorderRestarts))
	s.set("watchdog_stalls", float64(snap.WatchdogStalls))
	if snap.Timeline.Count > 0 {
		s.set("http_timeline_ms_p95", resStatMs(snap.Timeline.P95))
	}
	if snap.Export.Count > 0 {
		s.set("http_export_ms_p95", resStatMs(snap.Export.P95))
	}
	s.Cameras = resStatCameraText(snap.RestartsByCamera)

	s.set("go_heap_inuse", float64(cur.Runtime.HeapInuse))
	s.set("go_heap_objects", float64(cur.Runtime.HeapObjects))
	s.set("go_goroutines", float64(cur.Runtime.Goroutines))
	if cur.HasFDs {
		s.set("fds_open", float64(cur.FDs))
	}
	if cur.HasFDLimit {
		s.set("fds_limit", float64(cur.FDLimit))
	}
	if cur.HasFS {
		s.set("fs_free_bytes", float64(cur.FS.FreeBytes))
		s.set("fs_used_pct", cur.FS.UsedPct)
		s.set("fs_inodes_free", float64(cur.FS.InodesFree))
	}
	return s
}

// resStatSampler holds the sampler's state. newResStatSampler sets every field the application needs; tests set
// them directly to use fixture folders and a fake clock.
type resStatSampler struct {
	dir         string
	procRoot    string
	cgroupRoot  string
	fsPath      string
	pid         int
	interval    time.Duration
	now         func() time.Time
	readRuntime func() resStatRuntime
	ceiling     func() int
	usedPct     func(path string) (float64, error)
	logf        func(format string, args ...any)
	counters    *resStatCounterSet

	prev     resStatReadings
	havePrev bool
	state    resStatState
	retry    bool
	warned   map[string]bool
}

func newResStatSampler() *resStatSampler {
	return &resStatSampler{
		dir:         resStatDirFromEnv(),
		procRoot:    "/proc",
		cgroupRoot:  "/sys/fs/cgroup",
		fsPath:      recordingsRoot,
		pid:         os.Getpid(),
		interval:    resStatInterval,
		now:         time.Now,
		readRuntime: readResStatRuntime,
		ceiling:     recordingFilesystemCeiling.get,
		usedPct: func(path string) (float64, error) {
			usage, err := readFilesystemUsage(path)
			return usage.UsedPercent, err
		},
		logf: log.Printf,
	}
}

// warnOnce logs the first failure for a key and stays quiet afterwards, so a broken source cannot flood the log.
func (s *resStatSampler) warnOnce(key string, err error) {
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	if s.warned[key] {
		return
	}
	s.warned[key] = true
	if s.logf != nil {
		s.logf("statistics: %s: %v", key, err)
	}
}

// read takes one set of readings. A source that fails is logged once and left out.
func (s *resStatSampler) read(now time.Time) resStatReadings {
	r := resStatReadings{At: now}
	if sample, err := readResStatIOSample(s.procRoot, s.pid); err != nil {
		s.warnOnce("io counters", err)
	} else {
		r.IO, r.HasIO = sample, true
	}
	r.Cgroup = collectResStatCgroup(s.cgroupRoot)
	for _, problem := range r.Cgroup.Problems {
		s.warnOnce("cgroup "+problem, errors.New(problem))
	}
	r.Pressure = collectResStatPressure(s.cgroupRoot, s.procRoot)
	if n, err := readResStatNet(s.procRoot); err != nil {
		s.warnOnce("network counters", err)
	} else {
		r.Net, r.HasNet = n, true
	}
	if s.readRuntime != nil {
		r.Runtime = s.readRuntime()
	}
	if n, err := countResStatFDs(s.procRoot, s.pid); err != nil {
		s.warnOnce("open files", err)
	} else {
		if s.pid == os.Getpid() && n > 0 {
			n-- // listing the folder opened one descriptor
		}
		r.FDs, r.HasFDs = n, true
	}
	if limit, err := readResStatMaxOpenFiles(s.procRoot, s.pid); err != nil {
		s.warnOnce("open files limit", err)
	} else {
		r.FDLimit, r.HasFDLimit = limit, true
	}
	if fs, err := collectResStatFS(s.fsPath); err != nil {
		s.warnOnce("filesystem", err)
	} else {
		if s.usedPct != nil {
			if pct, perr := s.usedPct(s.fsPath); perr == nil && !math.IsNaN(pct) && !math.IsInf(pct, 0) {
				fs.UsedPct = pct
			}
		}
		r.FS, r.HasFS = fs, true
	}
	return r
}

// resStatGaps counts the places where two neighbouring samples are further apart than limit. A restart or a stall
// shows up as a gap, which is the only evidence of one that the raw rows carry.
func resStatGaps(samples []resStatSample, limit time.Duration) int {
	sorted := append([]resStatSample(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time.Before(sorted[j].Time) })
	gaps := 0
	for i := 1; i < len(sorted); i++ {
		if sorted[i].Time.Sub(sorted[i-1].Time) > limit {
			gaps++
		}
	}
	return gaps
}

// finishDay summarises one finished UTC day and deletes its raw file, but only after the daily file and the
// history row have both been written. It returns false when the day must be tried again.
func (s *resStatSampler) finishDay(day string, now time.Time) bool {
	path := filepath.Join(s.dir, "raw", day+".csv")
	samples, skipped, err := readResStatRaw(path)
	if err != nil {
		s.warnOnce("read raw "+day, err)
		return false
	}
	if skipped > 0 {
		s.warnOnce("unusable rows "+day, fmt.Errorf("%d rows skipped", skipped))
	}
	dayTime, err := time.Parse("20060102", day)
	if err != nil {
		return false
	}
	ceiling := 0
	if s.ceiling != nil {
		ceiling = s.ceiling()
	}
	summary := buildResStatDaySummary(resStatSummaryInput{
		Day:               dayTime,
		Samples:           samples,
		AppStarts:         resStatGaps(samples, 3*s.interval),
		IntervalSeconds:   int(s.interval / time.Second),
		Prior:             readResStatPriorDailies(s.dir, dayTime, resStatPriorDays),
		FilesystemCeiling: ceiling,
		Thresholds:        resStatSamplerThresholds(),
	})
	if err := writeResStatDaily(s.dir, summary); err != nil {
		s.warnOnce("write daily "+day, err)
		return false
	}
	if err := upsertResStatHistory(s.dir, summary, resStatKeepDays); err != nil {
		s.warnOnce("write history "+day, err)
		return false
	}
	if _, err := pruneResStatDailies(s.dir, resStatKeepDays); err != nil {
		s.warnOnce("trim daily files", err)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		s.warnOnce("remove raw "+day, err)
		return false
	}
	return true
}

// finishDays summarises every raw file from a day before today, oldest first, then applies the safety cap. A day
// that fails is left for the next try, and s.retry makes the next tick try again.
func (s *resStatSampler) finishDays(now time.Time) {
	today := now.UTC().Format("20060102")
	entries, err := os.ReadDir(filepath.Join(s.dir, "raw"))
	if err != nil {
		if !os.IsNotExist(err) {
			s.warnOnce("list raw files", err)
		}
		s.retry = false
		return
	}
	var days []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || len(name) != len("20060102.csv") || !strings.HasSuffix(name, ".csv") {
			continue
		}
		day := name[:8]
		if _, err := time.Parse("20060102", day); err != nil || day >= today {
			continue
		}
		days = append(days, day)
	}
	sort.Strings(days)
	failed := false
	for _, day := range days {
		if !s.finishDay(day, now) {
			failed = true
		}
	}
	if _, err := pruneResStatRaw(s.dir, resStatRawKeepDays, now); err != nil {
		s.warnOnce("raw cap", err)
	}
	s.retry = failed
}

func (s *resStatSampler) saveState() {
	if err := writeResStatState(s.dir, s.state); err != nil {
		s.warnOnce("write state", err)
	}
}

// begin primes the previous reading, so the first row has changes to report, and summarises any day left over
// from before the start.
func (s *resStatSampler) begin(now time.Time) {
	if s.interval <= 0 {
		s.interval = resStatInterval
	}
	old, err := readResStatState(s.dir)
	if err != nil {
		s.warnOnce("read state", err)
	}
	s.state = resStatState{LastDay: old.LastDay, AppStart: now.UTC(), LastSample: old.LastSample}
	s.prev, s.havePrev = s.read(now), true
	s.finishDays(now)
	s.saveState()
}

// tick takes one sample. A panic anywhere in it is recovered, so statistics can never stop the application.
func (s *resStatSampler) tick(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			s.warnOnce("panic", fmt.Errorf("%v", r))
		}
	}()
	cur := s.read(now)
	var snap resStatCounterSnapshot
	if s.counters != nil {
		snap = s.counters.drain()
	}
	sample := resStatBuildSample(s.prev, cur, s.havePrev, snap)
	s.prev, s.havePrev = cur, true
	if err := appendResStatSample(s.dir, sample); err != nil {
		s.warnOnce("append sample", err)
	}
	day := now.UTC().Format("20060102")
	if day != s.state.LastDay || s.retry {
		s.finishDays(now)
	}
	s.state.LastDay = day
	s.state.LastSample = now.UTC()
	s.saveState()
}

// Run is the background job. It turns the ST2 counters on while it runs and off when it stops.
func (s *resStatSampler) Run(ctx context.Context) {
	if s.now == nil {
		s.now = time.Now
	}
	s.counters = resStatEnableCounters()
	defer resStatDisableCounters()
	func() {
		defer func() {
			if r := recover(); r != nil {
				s.warnOnce("panic", fmt.Errorf("%v", r))
			}
		}()
		s.begin(s.now())
	}()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(s.now())
		}
	}
}
