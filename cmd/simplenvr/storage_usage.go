package main

import (
 "context"
 "errors"
 "log"
 "sync"
 "time"

 "golang.org/x/sys/unix"
)

// recordingsRoot is the one filesystem whose usage is measured. Every camera
// directory is /recordings/<id> (see validateCameraPath).
const recordingsRoot = "/recordings"

// The first measurement is taken one interval after startup, not immediately.
const filesystemUsageInterval = 5 * time.Minute

var errFilesystemUsage = errors.New("unable to measure recording filesystem usage")

// filesystemUsage is a filesystem-wide observation. It includes data that does not
// belong to SimpleNVR and is not a count of camera media bytes.
type filesystemUsage struct {
 UsedPercent float64
 AvailableBytes uint64
 ObservedAt time.Time
}

// filesystemUsedPercent uses the df convention: used / (used + available), where
// used is total minus free blocks and available is the blocks a non-privileged
// process may use. Blocks reserved for privileged users therefore count as used.
// Block counts are converted to floating point so no integer arithmetic can
// overflow. Inconsistent counts are an error, never a guessed percentage.
func filesystemUsedPercent(blocks, free, available uint64) (float64, error) {
 if blocks == 0 || free > blocks || available > free {
  return 0, errFilesystemUsage
 }
 used := float64(blocks - free)
 total := used + float64(available)
 if total == 0 {
  return 0, errFilesystemUsage
 }
 return used * 100 / total, nil
}

// readFilesystemUsage opens the directory itself without following symlinks, so a
// replaced or missing directory is an error rather than a different filesystem.
func readFilesystemUsage(dir string) (filesystemUsage, error) {
 fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
 if err != nil {
  return filesystemUsage{}, errFilesystemUsage
 }
 defer unix.Close(fd)
 var stat unix.Statfs_t
 if err := unix.Fstatfs(fd, &stat); err != nil {
  return filesystemUsage{}, errFilesystemUsage
 }
 percent, err := filesystemUsedPercent(uint64(stat.Blocks), uint64(stat.Bfree), uint64(stat.Bavail))
 if err != nil {
  return filesystemUsage{}, err
 }
 available, err := availableStorageBytes(uint64(stat.Bavail), int64(stat.Bsize))
 if err != nil {
  return filesystemUsage{}, err
 }
 return filesystemUsage{UsedPercent: percent, AvailableBytes: available, ObservedAt: time.Now().UTC()}, nil
}

// filesystemUsageMonitor keeps the latest observation. A failed measurement makes
// usage unknown (it never keeps an old value) and is logged. It deletes nothing.
type filesystemUsageMonitor struct {
 dir string
 interval time.Duration
 read func(string) (filesystemUsage, error)

 mu sync.RWMutex
 latest filesystemUsage
 known bool
}

func newFilesystemUsageMonitor(dir string, read func(string) (filesystemUsage, error)) *filesystemUsageMonitor {
 return &filesystemUsageMonitor{dir: dir, interval: filesystemUsageInterval, read: read}
}

var recordingFilesystemUsage = newFilesystemUsageMonitor(recordingsRoot, readFilesystemUsage)

// Latest returns the last successful observation, or false while usage is unknown.
func (m *filesystemUsageMonitor) Latest() (filesystemUsage, bool) {
 m.mu.RLock()
 defer m.mu.RUnlock()
 return m.latest, m.known
}

func (m *filesystemUsageMonitor) sample() {
 usage, err := m.read(m.dir)
 m.mu.Lock()
 defer m.mu.Unlock()
 if err != nil {
  m.latest, m.known = filesystemUsage{}, false
  log.Printf("Recording filesystem usage unavailable: %v", err)
  return
 }
 m.latest, m.known = usage, true
}

func (m *filesystemUsageMonitor) run(ctx context.Context, ticks <-chan time.Time) {
 for {
  select {
  case <-ctx.Done():
   return
  case _, ok := <-ticks:
   if !ok || ctx.Err() != nil {
    return
   }
   m.sample()
  }
 }
}

// Run blocks until ctx is canceled. Start it with shutdownGate.startBackgroundJob so
// shutdown cancels and joins it before final persistence.
func (m *filesystemUsageMonitor) Run(ctx context.Context) {
 ticker := time.NewTicker(m.interval)
 defer ticker.Stop()
 log.Println("Filesystem usage monitor started")
 m.run(ctx, ticker.C)
}
