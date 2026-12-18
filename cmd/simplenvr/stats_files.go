package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Statistics files (docs/specs/instrumentation.md, ST3a): the raw sample rows, their retention, and the state
// file. Nothing here starts a goroutine or is called by the application yet.
//
// Layout under the stats folder (default /recordings/.stats):
//
//	raw/YYYYMMDD.csv   one row per sample, UTC day of the sample's time
//	state.json         last written day, app start, last sample
//
// A statistics failure must never touch recording, so every function returns its error to the caller instead of
// logging or retrying, and none of them spins.

// resStatColumns are the value columns of a raw row, in file order. A row is the time, then these, then the
// per-camera restart text. Counters are per-interval changes; gauges are the value at the sample.
var resStatColumns = []string{
	"interval_s",
	"io_wchar", "io_rchar", "io_syscw", "io_syscr", "io_write_bytes", "io_read_bytes", "io_cancelled_write_bytes",
	"cg_io_rbytes", "cg_io_wbytes",
	"psi_io_some_avg10", "psi_io_some_avg60", "psi_io_some_avg300", "psi_io_full_avg60", "psi_mem_some_avg60", "psi_cpu_some_avg60",
	"cg_mem_file_dirty", "cg_mem_file_writeback",
	"pub_count", "pub_bytes", "pub_failed", "pub_ms_p50", "pub_ms_p95", "pub_ms_max", "pub_queue_refused", "pub_queue_max",
	"cg_cpu_usec", "cg_cpu_throttled_usec", "cg_cpu_nr_throttled",
	"cg_mem_current", "cg_mem_anon", "cg_mem_peak", "cg_oom_kill",
	"go_heap_inuse", "go_heap_objects", "go_goroutines", "go_gc_cycles", "go_gc_pause_ns",
	"fds_open", "fds_limit",
	"net_rx_bytes", "net_tx_bytes",
	"fs_free_bytes", "fs_used_pct", "fs_inodes_free",
	"pruned_files", "pruned_bytes", "recorder_restarts", "watchdog_stalls",
	"http_timeline_ms_p95", "http_export_ms_p95",
}

const (
	resStatTimeColumn    = "time"
	resStatCamerasColumn = "restarts_by_camera"
)

var resStatKnownColumn = func() map[string]bool {
	known := make(map[string]bool, len(resStatColumns))
	for _, name := range resStatColumns {
		known[name] = true
	}
	return known
}()

// resStatSample is one row. A value that could not be read is absent from Values, which is written as an empty
// field, so a missing source is never confused with a measured 0. Cameras names the cameras that restarted in
// the interval, for example "cam1:2;cam7:1", and is empty when none did.
type resStatSample struct {
	Time    time.Time
	Values  map[string]float64
	Cameras string
}

// set stores a value for a known column. A name that is not in resStatColumns is ignored, because it could never
// be written back.
func (s *resStatSample) set(name string, value float64) {
	if !resStatKnownColumn[name] {
		return
	}
	if s.Values == nil {
		s.Values = make(map[string]float64)
	}
	s.Values[name] = value
}

func resStatHeader() []string {
	header := make([]string, 0, len(resStatColumns)+2)
	header = append(header, resStatTimeColumn)
	header = append(header, resStatColumns...)
	return append(header, resStatCamerasColumn)
}

// resStatRecord renders a sample. Numbers are plain decimal text without an exponent, so a byte count prints
// as digits. NaN and infinity are treated as absent.
func resStatRecord(s resStatSample) []string {
	record := make([]string, 0, len(resStatColumns)+2)
	record = append(record, s.Time.UTC().Format(time.RFC3339))
	for _, name := range resStatColumns {
		if value, ok := s.Values[name]; ok && !math.IsNaN(value) && !math.IsInf(value, 0) {
			record = append(record, strconv.FormatFloat(value, 'f', -1, 64))
		} else {
			record = append(record, "")
		}
	}
	return append(record, s.Cameras)
}

// resStatParseRecord reads one row using the file's own header, so a file written by an older or newer version
// still reads: unknown columns are ignored and missing columns are absent. A row whose field count differs from
// the header (a line cut short by a power loss) or that has a bad time or number is refused.
func resStatParseRecord(header, record []string) (resStatSample, bool) {
	if len(record) == 0 || len(record) != len(header) {
		return resStatSample{}, false
	}
	at, err := time.Parse(time.RFC3339, record[0])
	if err != nil {
		return resStatSample{}, false
	}
	sample := resStatSample{Time: at.UTC()}
	for i := 1; i < len(header); i++ {
		name := header[i]
		if name == resStatCamerasColumn {
			sample.Cameras = record[i]
			continue
		}
		if !resStatKnownColumn[name] || record[i] == "" {
			continue
		}
		value, err := strconv.ParseFloat(record[i], 64)
		if err != nil {
			return resStatSample{}, false
		}
		sample.set(name, value)
	}
	return sample, true
}

// resStatRawPath is the raw file for the UTC day of t.
func resStatRawPath(dir string, t time.Time) string {
	return filepath.Join(dir, "raw", t.UTC().Format("20060102")+".csv")
}

// appendResStatSample appends one row to the raw file for the sample's UTC day, creating the folder and the file,
// and the header when the file is new. The file is opened and closed on every call, so no descriptor is held
// across a remount, and nothing is synced: a power loss can cost the last few rows. If the file does not end with
// a newline (a row was cut short), a newline is written first so the new row does not join the damaged one.
func appendResStatSample(dir string, s resStatSample) error {
	if s.Time.IsZero() {
		return errors.New("statistics sample has no time")
	}
	if err := os.MkdirAll(filepath.Join(dir, "raw"), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(resStatRawPath(dir, s.Time), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	var buf bytes.Buffer
	if info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err != nil {
			f.Close()
			return err
		}
		if last[0] != '\n' {
			buf.WriteByte('\n')
		}
	}
	writer := csv.NewWriter(&buf)
	if info.Size() == 0 {
		if err := writer.Write(resStatHeader()); err != nil {
			f.Close()
			return err
		}
	}
	if err := writer.Write(resStatRecord(s)); err != nil {
		f.Close()
		return err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readResStatRaw reads a raw file and returns its samples in file order and the number of rows that were skipped
// as unusable. An empty file gives no samples and no error. A file without a time column is an error.
func readResStatRaw(path string) ([]resStatSample, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("raw file header: %w", err)
	}
	if len(header) == 0 || header[0] != resStatTimeColumn {
		return nil, 0, errors.New("raw file has no time column")
	}
	var samples []resStatSample
	skipped := 0
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return samples, skipped, nil
		}
		var parseErr *csv.ParseError
		if errors.As(err, &parseErr) {
			skipped++
			continue
		}
		if err != nil {
			return samples, skipped, err
		}
		sample, ok := resStatParseRecord(header, record)
		if !ok {
			skipped++
			continue
		}
		samples = append(samples, sample)
	}
}

// pruneResStatRaw deletes raw files older than keepDays UTC days, counting today as the first day, and returns
// how many it removed. Only regular files named YYYYMMDD.csv with a real date are considered; anything else in
// the folder is left alone. A failed delete does not stop the others; the first error is returned.
func pruneResStatRaw(dir string, keepDays int, now time.Time) (int, error) {
	if keepDays < 1 {
		return 0, errors.New("raw retention must be at least 1 day")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "raw"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := now.UTC().Truncate(24 * time.Hour).AddDate(0, 0, -(keepDays - 1))
	removed := 0
	var firstErr error
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || len(name) != len("20060102.csv") || !strings.HasSuffix(name, ".csv") {
			continue
		}
		day, err := time.Parse("20060102", name[:8])
		if err != nil || !day.Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, "raw", name)); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// resStatState is what the sampler remembers across restarts, so a gap in the data can be told from a quiet
// system.
type resStatState struct {
	LastDay    string    `json:"last_day"`
	AppStart   time.Time `json:"app_start"`
	LastSample time.Time `json:"last_sample"`
}

// readResStatState reads state.json. A missing file is not an error and gives the zero state. A file that cannot
// be parsed gives the zero state and an error, so the caller can log it once and carry on.
func readResStatState(dir string) (resStatState, error) {
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return resStatState{}, nil
		}
		return resStatState{}, err
	}
	var state resStatState
	if err := json.Unmarshal(data, &state); err != nil {
		return resStatState{}, fmt.Errorf("state file: %w", err)
	}
	return state, nil
}

func writeResStatState(dir string, state resStatState) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeResStatFileAtomic(filepath.Join(dir, "state.json"), append(data, '\n'))
}

// writeResStatFileAtomic writes to a temporary file in the same folder and renames it over the target, so a reader
// never sees half a file. The temporary file is removed if anything fails.
func writeResStatFileAtomic(path string, data []byte) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return err
	}
	return nil
}
