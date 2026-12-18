package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// parseResStatFlatKeyed reads a cgroup file of lines made of a key and one number (cpu.stat, memory.stat,
// memory.events). Blank lines are ignored. Any other shape is an error.
func parseResStatFlatKeyed(data string) (map[string]uint64, error) {
	out := map[string]uint64{}
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("line %q: want a key and one value", line)
		}
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", fields[0], err)
		}
		out[fields[0]] = n
	}
	return out, nil
}

// readResStatCgroupUint reads a file that holds one number (memory.current, memory.peak). A missing file, or a
// value such as "max", gives false.
func readResStatCgroupUint(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return n, err == nil
}

// resStatPressureLine is one line of a pressure stall file: the share of time (in percent) that work was stalled,
// averaged over 10, 60 and 300 seconds, and the total stall time in microseconds.
type resStatPressureLine struct {
	Avg10   float64
	Avg60   float64
	Avg300  float64
	Total   uint64
	Present bool
}

type resStatPressure struct {
	Some resStatPressureLine
	Full resStatPressureLine
}

// parseResStatPressure reads io.pressure, memory.pressure or cpu.pressure. Older kernels give CPU pressure with
// a "some" line only. A file with neither line is an error.
func parseResStatPressure(data string) (resStatPressure, error) {
	var out resStatPressure
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		var target *resStatPressureLine
		switch fields[0] {
		case "some":
			target = &out.Some
		case "full":
			target = &out.Full
		default:
			return resStatPressure{}, fmt.Errorf("unknown pressure line %q", fields[0])
		}
		parsed := resStatPressureLine{Present: true}
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				return resStatPressure{}, fmt.Errorf("pressure field %q: want key=value", field)
			}
			var err error
			switch key {
			case "avg10":
				parsed.Avg10, err = strconv.ParseFloat(value, 64)
			case "avg60":
				parsed.Avg60, err = strconv.ParseFloat(value, 64)
			case "avg300":
				parsed.Avg300, err = strconv.ParseFloat(value, 64)
			case "total":
				parsed.Total, err = strconv.ParseUint(value, 10, 64)
			}
			if err != nil {
				return resStatPressure{}, fmt.Errorf("pressure field %q: %w", key, err)
			}
		}
		*target = parsed
	}
	if !out.Some.Present && !out.Full.Present {
		return resStatPressure{}, errors.New("no pressure lines in file")
	}
	return out, nil
}

// resStatPressureSet is the I/O, memory and CPU pressure. Each is read from the container's cgroup when it has
// the file, else from the host-wide /proc/pressure file, and FromHost is set if any used the host file.
type resStatPressureSet struct {
	IO       resStatPressure
	Mem      resStatPressure
	CPU      resStatPressure
	HasIO    bool
	HasMem   bool
	HasCPU   bool
	FromHost bool
}

func collectResStatPressure(cgroupRoot, procRoot string) resStatPressureSet {
	var out resStatPressureSet
	read := func(name string) (resStatPressure, bool) {
		paths := []string{
			filepath.Join(cgroupRoot, name+".pressure"),
			filepath.Join(procRoot, "pressure", name),
		}
		for i, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			parsed, err := parseResStatPressure(string(data))
			if err != nil {
				continue
			}
			if i == 1 {
				out.FromHost = true
			}
			return parsed, true
		}
		return resStatPressure{}, false
	}
	out.IO, out.HasIO = read("io")
	out.Mem, out.HasMem = read("memory")
	out.CPU, out.HasCPU = read("cpu")
	return out
}

// resStatCgroupIO is io.stat summed over all devices. Devices is the number of device lines; 0 means the
// controller reported nothing, which can happen on ZFS.
type resStatCgroupIO struct {
	RBytes  uint64
	WBytes  uint64
	RIOS    uint64
	WIOS    uint64
	Devices int
}

// parseResStatIOStat reads io.stat. Keys other than rbytes, wbytes, rios and wios (for example the cost keys,
// which can hold fractions) are ignored.
func parseResStatIOStat(data string) (resStatCgroupIO, error) {
	var out resStatCgroupIO
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if !strings.Contains(fields[0], ":") {
			return resStatCgroupIO{}, fmt.Errorf("line %q: want a device number first", line)
		}
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			var target *uint64
			switch key {
			case "rbytes":
				target = &out.RBytes
			case "wbytes":
				target = &out.WBytes
			case "rios":
				target = &out.RIOS
			case "wios":
				target = &out.WIOS
			default:
				continue
			}
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return resStatCgroupIO{}, fmt.Errorf("io.stat key %q: %w", key, err)
			}
			*target += n
		}
		out.Devices++
	}
	return out, nil
}

// resStatCgroup is what the container's cgroup (version 2) reports. A Has field is false when the file is absent
// or unusable, so a missing source is never confused with a value of 0. Problems lists files that exist but could
// not be read or parsed.
type resStatCgroup struct {
	V2 bool

	HasCPU           bool
	CPUUsageUsec     uint64
	CPUThrottledUsec uint64
	CPUNrThrottled   uint64

	HasMemCurrent bool
	MemCurrent    uint64
	HasMemPeak    bool
	MemPeak       uint64

	HasMemStat       bool
	MemAnon          uint64
	MemFile          uint64
	MemFileDirty     uint64
	MemFileWriteback uint64

	HasMemEvents bool
	OOMKill      uint64

	HasIO bool
	IO    resStatCgroupIO

	Problems []string
}

// collectResStatCgroup reads the cgroup version 2 files under root. If root has no cgroup.controllers file it is
// not a version 2 cgroup, and the result has V2 false and nothing else set.
func collectResStatCgroup(root string) resStatCgroup {
	var out resStatCgroup
	if _, err := os.Stat(filepath.Join(root, "cgroup.controllers")); err != nil {
		return out
	}
	out.V2 = true

	flat := func(name string) (map[string]uint64, bool) {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			if !os.IsNotExist(err) {
				out.Problems = append(out.Problems, name+": "+err.Error())
			}
			return nil, false
		}
		values, err := parseResStatFlatKeyed(string(data))
		if err != nil {
			out.Problems = append(out.Problems, name+": "+err.Error())
			return nil, false
		}
		return values, true
	}

	if values, ok := flat("cpu.stat"); ok {
		out.HasCPU = true
		out.CPUUsageUsec = values["usage_usec"]
		out.CPUThrottledUsec = values["throttled_usec"]
		out.CPUNrThrottled = values["nr_throttled"]
	}
	out.MemCurrent, out.HasMemCurrent = readResStatCgroupUint(filepath.Join(root, "memory.current"))
	out.MemPeak, out.HasMemPeak = readResStatCgroupUint(filepath.Join(root, "memory.peak"))
	if values, ok := flat("memory.stat"); ok {
		out.HasMemStat = true
		out.MemAnon = values["anon"]
		out.MemFile = values["file"]
		out.MemFileDirty = values["file_dirty"]
		out.MemFileWriteback = values["file_writeback"]
	}
	if values, ok := flat("memory.events"); ok {
		out.HasMemEvents = true
		out.OOMKill = values["oom_kill"]
	}

	data, err := os.ReadFile(filepath.Join(root, "io.stat"))
	switch {
	case err != nil:
		if !os.IsNotExist(err) {
			out.Problems = append(out.Problems, "io.stat: "+err.Error())
		}
	default:
		stat, perr := parseResStatIOStat(string(data))
		if perr != nil {
			out.Problems = append(out.Problems, "io.stat: "+perr.Error())
		} else if stat.Devices > 0 {
			out.IO = stat
			out.HasIO = true
		}
	}
	return out
}
