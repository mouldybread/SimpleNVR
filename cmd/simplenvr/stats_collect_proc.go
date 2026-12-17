package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Resource statistics collectors (docs/specs/instrumentation.md, ST1).
//
// Every function takes the root of the file tree it reads (/proc or the cgroup mount), so tests use a fixture
// folder. Nothing in these files starts a goroutine, writes a file or is called by the application yet.
// Identifiers carry a resStat prefix so they cannot collide with other names in package main.

var errResStatNoIOCounters = errors.New("no io counters in file")

// resStatProcIO holds the counters of /proc/<pid>/io. The file includes the I/O of children that have exited
// and been waited for. Rchar and Wchar are bytes passed to read and write calls, so they count page cache
// traffic and work on every filesystem. ReadBytes and WriteBytes are bytes sent to the storage layer and are only
// accurate for block-backed filesystems, so they can read 0 on ZFS.
type resStatProcIO struct {
	Rchar               uint64
	Wchar               uint64
	Syscr               uint64
	Syscw               uint64
	ReadBytes           uint64
	WriteBytes          uint64
	CancelledWriteBytes uint64
}

func (a resStatProcIO) plus(b resStatProcIO) resStatProcIO {
	return resStatProcIO{
		Rchar:               a.Rchar + b.Rchar,
		Wchar:               a.Wchar + b.Wchar,
		Syscr:               a.Syscr + b.Syscr,
		Syscw:               a.Syscw + b.Syscw,
		ReadBytes:           a.ReadBytes + b.ReadBytes,
		WriteBytes:          a.WriteBytes + b.WriteBytes,
		CancelledWriteBytes: a.CancelledWriteBytes + b.CancelledWriteBytes,
	}
}

// parseResStatProcIO reads the text of /proc/<pid>/io. Unknown keys are ignored. The file must have rchar and
// wchar; any other missing key is left at 0.
func parseResStatProcIO(data string) (resStatProcIO, error) {
	var out resStatProcIO
	seenRchar, seenWchar := false, false
	for _, line := range strings.Split(data, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(key)
		var target *uint64
		switch name {
		case "rchar":
			target = &out.Rchar
			seenRchar = true
		case "wchar":
			target = &out.Wchar
			seenWchar = true
		case "syscr":
			target = &out.Syscr
		case "syscw":
			target = &out.Syscw
		case "read_bytes":
			target = &out.ReadBytes
		case "write_bytes":
			target = &out.WriteBytes
		case "cancelled_write_bytes":
			target = &out.CancelledWriteBytes
		default:
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return resStatProcIO{}, fmt.Errorf("io counter %q: %w", name, err)
		}
		*target = n
	}
	if !seenRchar || !seenWchar {
		return resStatProcIO{}, errResStatNoIOCounters
	}
	return out, nil
}

func readResStatProcIO(procRoot string, pid int) (resStatProcIO, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "io"))
	if err != nil {
		return resStatProcIO{}, err
	}
	return parseResStatProcIO(string(data))
}

// listResStatPIDs returns the numeric entries of the proc folder other than selfPID, in name order. Entries that
// are not folders are ignored.
func listResStatPIDs(procRoot string, selfPID int) ([]int, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || pid == selfPID {
			continue
		}
		pids = append(pids, pid)
	}
	return pids, nil
}

// resStatIOSample is the I/O of the application and of the other live processes in the container (FFmpeg and
// ffprobe children, and the init process). The application's own file already includes every child that has
// exited and been waited for, so adding the live processes does not count anything twice.
type resStatIOSample struct {
	Self       resStatProcIO
	Others     resStatProcIO
	OtherProcs int
	Skipped    int
}

func (s resStatIOSample) Total() resStatProcIO { return s.Self.plus(s.Others) }

// readResStatIOSample reads the application's own counters, which must be readable, then every other process it
// can. A process that exits between the listing and the read, or that cannot be read, is counted in Skipped.
func readResStatIOSample(procRoot string, selfPID int) (resStatIOSample, error) {
	self, err := readResStatProcIO(procRoot, selfPID)
	if err != nil {
		return resStatIOSample{}, fmt.Errorf("own io counters: %w", err)
	}
	sample := resStatIOSample{Self: self}
	pids, err := listResStatPIDs(procRoot, selfPID)
	if err != nil {
		return sample, fmt.Errorf("process list: %w", err)
	}
	for _, pid := range pids {
		counters, err := readResStatProcIO(procRoot, pid)
		if err != nil {
			sample.Skipped++
			continue
		}
		sample.Others = sample.Others.plus(counters)
		sample.OtherProcs++
	}
	return sample, nil
}

// resStatDelta is the change in a running counter between two samples. If the counter went down (a process was
// replaced and its counters restarted) the new value is the best estimate of the change.
func resStatDelta(previous, current uint64) uint64 {
	if current < previous {
		return current
	}
	return current - previous
}

// parseResStatMaxOpenFiles returns the soft limit on open files from the text of /proc/<pid>/limits. An unlimited
// soft limit is returned as the largest uint64.
func parseResStatMaxOpenFiles(data string) (uint64, error) {
	const label = "Max open files"
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, label) {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, label))
		if len(fields) == 0 {
			break
		}
		if fields[0] == "unlimited" {
			return math.MaxUint64, nil
		}
		return strconv.ParseUint(fields[0], 10, 64)
	}
	return 0, errors.New("no open files limit in file")
}

func readResStatMaxOpenFiles(procRoot string, pid int) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "limits"))
	if err != nil {
		return 0, err
	}
	return parseResStatMaxOpenFiles(string(data))
}

// countResStatFDs counts the open descriptors of a process. Listing the folder opens one descriptor, so the count
// is one higher than the true number for the calling process.
func countResStatFDs(procRoot string, pid int) (int, error) {
	entries, err := os.ReadDir(filepath.Join(procRoot, strconv.Itoa(pid), "fd"))
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}
