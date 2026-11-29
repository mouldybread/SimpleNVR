package main

import (
 "bytes"
 "context"
 "errors"
 "log"
 "math"
 "net/http"
 "os"
 "path/filepath"
 "strings"
 "sync/atomic"
 "testing"
 "time"
)

func TestFilesystemUsedPercent(t *testing.T) {
 cases := []struct {
  name string
  blocks, free, avail uint64
  want float64
  fail bool
 }{
  {"half used", 100, 50, 50, 50, false},
  {"reserved blocks count as used", 100, 20, 10, 8000.0 / 90.0, false},
  {"empty", 100, 100, 100, 0, false},
  {"full", 100, 0, 0, 100, false},
  {"huge counts do not overflow", math.MaxUint64, math.MaxUint64 / 2, math.MaxUint64 / 2, 50, false},
  {"zero blocks", 0, 0, 0, 0, true},
  {"free above total", 10, 11, 5, 0, true},
  {"available above free", 100, 10, 20, 0, true},
  {"nothing used and nothing available", 100, 100, 0, 0, true},
 }
 for _, item := range cases {
  got, err := filesystemUsedPercent(item.blocks, item.free, item.avail)
  if item.fail {
   if !errors.Is(err, errFilesystemUsage) || got != 0 {
    t.Fatalf("%s: expected failure, got %v %v", item.name, got, err)
   }
   continue
  }
  if err != nil || math.Abs(got-item.want) > 1e-9 {
   t.Fatalf("%s: got %v %v, want %v", item.name, got, err, item.want)
  }
 }
}

func TestReadFilesystemUsageRefusesUnsafeDirectories(t *testing.T) {
 dir := t.TempDir()
 link := filepath.Join(dir, "link")
 if err := os.Symlink(dir, link); err != nil {
  t.Fatal(err)
 }
 file := filepath.Join(dir, "file")
 if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
  t.Fatal(err)
 }
 for _, path := range []string{filepath.Join(dir, "missing"), link, file} {
  if _, err := readFilesystemUsage(path); !errors.Is(err, errFilesystemUsage) {
   t.Fatalf("%s: expected measurement failure, got %v", filepath.Base(path), err)
  }
 }
}

func TestReadFilesystemUsageRealDirectory(t *testing.T) {
 usage, err := readFilesystemUsage(t.TempDir())
 if err != nil {
  t.Skipf("test filesystem does not report usable block counts: %v", err)
 }
 if usage.UsedPercent < 0 || usage.UsedPercent > 100 || usage.ObservedAt.IsZero() {
  t.Fatalf("implausible observation: %+v", usage)
 }
}

func newTestUsageMonitor(read func(string) (filesystemUsage, error)) *filesystemUsageMonitor {
 return newFilesystemUsageMonitor("/unused", read)
}

func TestFilesystemUsageMonitorUsesFiveMinutesAndNoImmediateRead(t *testing.T) {
 if filesystemUsageInterval != 5*time.Minute {
  t.Fatalf("interval changed: %v", filesystemUsageInterval)
 }
 var reads atomic.Int32
 m := newTestUsageMonitor(func(string) (filesystemUsage, error) {
  reads.Add(1)
  return filesystemUsage{UsedPercent: 10}, nil
 })
 if m.interval != filesystemUsageInterval || m.dir != "/unused" {
  t.Fatalf("unexpected monitor configuration: %v %q", m.interval, m.dir)
 }
 if _, ok := m.Latest(); ok || reads.Load() != 0 {
  t.Fatal("usage must be unknown and unread before the first tick")
 }
 if recordingFilesystemUsage.dir != recordingsRoot || recordingsRoot != "/recordings" {
  t.Fatal("production monitor must measure /recordings")
 }
}

func TestFilesystemUsageMonitorSamplesPerTickAndLogsFailure(t *testing.T) {
 var logs bytes.Buffer
 old := log.Writer()
 log.SetOutput(&logs)
 t.Cleanup(func() { log.SetOutput(old) })
 var fail atomic.Bool
 var reads atomic.Int32
 m := newTestUsageMonitor(func(string) (filesystemUsage, error) {
  reads.Add(1)
  if fail.Load() {
   return filesystemUsage{}, errFilesystemUsage
  }
  return filesystemUsage{UsedPercent: 42, AvailableBytes: 7}, nil
 })
 runTicks := func(n int) {
  ticks := make(chan time.Time, n)
  for i := 0; i < n; i++ {
   ticks <- time.Now()
  }
  close(ticks)
  done := make(chan struct{})
  go func() {
   defer close(done)
   m.run(context.Background(), ticks)
  }()
  select {
  case <-done:
  case <-time.After(5 * time.Second):
   t.Fatal("monitor did not stop")
  }
 }
 runTicks(2)
 if reads.Load() != 2 {
  t.Fatalf("expected one read per tick, got %d", reads.Load())
 }
 if usage, ok := m.Latest(); !ok || usage.UsedPercent != 42 || usage.AvailableBytes != 7 {
  t.Fatalf("unexpected observation: %+v %v", usage, ok)
 }
 fail.Store(true)
 runTicks(1)
 if _, ok := m.Latest(); ok {
  t.Fatal("failed measurement must make usage unknown")
 }
 if !strings.Contains(logs.String(), "Recording filesystem usage unavailable") || strings.Contains(logs.String(), "/recordings") {
  t.Fatalf("failure was not logged safely: %q", logs.String())
 }
 fail.Store(false)
 runTicks(1)
 if _, ok := m.Latest(); !ok {
  t.Fatal("usage did not recover after a successful measurement")
 }
}

func TestCanceledFilesystemUsageTickDoesNotRead(t *testing.T) {
 var reads atomic.Int32
 m := newTestUsageMonitor(func(string) (filesystemUsage, error) {
  reads.Add(1)
  return filesystemUsage{}, nil
 })
 ctx, cancel := context.WithCancel(context.Background())
 cancel()
 ticks := make(chan time.Time, 1)
 ticks <- time.Now()
 done := make(chan struct{})
 go func() {
  defer close(done)
  m.run(ctx, ticks)
 }()
 awaitShutdownStep(t, done, "canceled monitor did not exit")
 if reads.Load() != 0 {
  t.Fatal("canceled monitor still read the filesystem")
 }
}

func TestFilesystemUsageMonitorIsCanceledAndJoinedOnShutdown(t *testing.T) {
 n := &NVR{cameras: map[string]*Camera{}}
 gate := newShutdownGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
 m := newTestUsageMonitor(func(string) (filesystemUsage, error) {
  t.Error("monitor read before its first interval")
  return filesystemUsage{}, nil
 })
 started, exited := make(chan struct{}), make(chan struct{})
 if !gate.startBackgroundJob(func(ctx context.Context) {
  close(started)
  m.Run(ctx)
  close(exited)
 }) {
  t.Fatal("monitor job rejected before shutdown")
 }
 awaitShutdownStep(t, started, "monitor job not started")
 ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
 defer cancel()
 if err := shutdownApplication(ctx, n, gate, nil, func() error { return nil }); err != nil {
  t.Fatal(err)
 }
 awaitShutdownStep(t, exited, "shutdown did not cancel and join the monitor")
 gate.mu.Lock()
 remaining := len(gate.jobs)
 gate.mu.Unlock()
 if remaining != 0 {
  t.Fatalf("background job registration leaked: %d", remaining)
 }
}
