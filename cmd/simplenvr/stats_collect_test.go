package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func resStatTestWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func resStatIOText(rchar, wchar int) string {
	return fmt.Sprintf("rchar: %d\nwchar: %d\nsyscr: 1\nsyscw: 2\nread_bytes: 3\nwrite_bytes: 4\ncancelled_write_bytes: 5\n", rchar, wchar)
}

const resStatManIO = "rchar: 323934931\nwchar: 323929600\nsyscr: 632687\nsyscw: 632675\nread_bytes: 0\nwrite_bytes: 323932160\ncancelled_write_bytes: 0\n"

func TestResStatParseProcIO(t *testing.T) {
	got, err := parseResStatProcIO(resStatManIO)
	if err != nil {
		t.Fatal(err)
	}
	want := resStatProcIO{Rchar: 323934931, Wchar: 323929600, Syscr: 632687, Syscw: 632675, ReadBytes: 0, WriteBytes: 323932160}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// A filesystem that is not block-backed (ZFS) can report no storage-layer bytes while the logical counters move.
	zfs, err := parseResStatProcIO("rchar: 100\nwchar: 5000000\nsyscr: 1\nsyscw: 9\nread_bytes: 0\nwrite_bytes: 0\ncancelled_write_bytes: 0\n")
	if err != nil {
		t.Fatal(err)
	}
	if zfs.Wchar != 5000000 || zfs.WriteBytes != 0 || zfs.Syscw != 9 {
		t.Fatalf("zfs-like counters changed: %+v", zfs)
	}

	big, err := parseResStatProcIO("rchar: 18446744073709551615\nwchar: 1\n")
	if err != nil {
		t.Fatal(err)
	}
	if big.Rchar != math.MaxUint64 {
		t.Fatalf("largest counter lost: %d", big.Rchar)
	}

	for _, bad := range []string{"rchar: 18446744073709551616\nwchar: 1\n", "rchar: abc\nwchar: 1\n", "rchar: -1\nwchar: 1\n"} {
		if _, err := parseResStatProcIO(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
	for _, empty := range []string{"", "wchar: 5\n", "rchar: 5\n", "something: else\n"} {
		if _, err := parseResStatProcIO(empty); !errors.Is(err, errResStatNoIOCounters) {
			t.Errorf("input %q: want errResStatNoIOCounters, got %v", empty, err)
		}
	}
}

func resStatProcFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	resStatTestWrite(t, root, "1/io", resStatIOText(10, 20))
	resStatTestWrite(t, root, "42/io", resStatIOText(1000, 2000))
	resStatTestWrite(t, root, "43/io", resStatIOText(300, 400))
	resStatTestWrite(t, root, "44/stat", "x")
	resStatTestWrite(t, root, "net/dev", "x")
	resStatTestWrite(t, root, "7", "x")
	return root
}

func TestResStatListPIDs(t *testing.T) {
	pids, err := listResStatPIDs(resStatProcFixture(t), 42)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{1, 43, 44}; !reflect.DeepEqual(pids, want) {
		t.Fatalf("got %v, want %v (the app, non-numeric names and plain files are left out)", pids, want)
	}
	if _, err := listResStatPIDs(filepath.Join(t.TempDir(), "missing"), 42); err == nil {
		t.Fatal("expected an error for a missing proc folder")
	}
}

func TestResStatIOSample(t *testing.T) {
	sample, err := readResStatIOSample(resStatProcFixture(t), 42)
	if err != nil {
		t.Fatal(err)
	}
	if sample.Self.Rchar != 1000 || sample.Self.Wchar != 2000 {
		t.Fatalf("own counters wrong: %+v", sample.Self)
	}
	// Process 44 has no io file (it exited between the listing and the read), so it is skipped, not an error.
	if sample.OtherProcs != 2 || sample.Skipped != 1 {
		t.Fatalf("other processes %d, skipped %d, want 2 and 1", sample.OtherProcs, sample.Skipped)
	}
	if sample.Others.Rchar != 310 || sample.Others.Wchar != 420 || sample.Others.Syscr != 2 {
		t.Fatalf("other counters wrong: %+v", sample.Others)
	}
	total := sample.Total()
	if total.Rchar != 1310 || total.Wchar != 2420 || total.WriteBytes != 12 {
		t.Fatalf("total wrong: %+v", total)
	}
}

func TestResStatIOSampleNeedsOwnCounters(t *testing.T) {
	root := t.TempDir()
	resStatTestWrite(t, root, "43/io", resStatIOText(1, 1))
	if _, err := readResStatIOSample(root, 42); err == nil {
		t.Fatal("expected an error when the app's own counters cannot be read")
	}
}

func TestResStatDelta(t *testing.T) {
	for _, tc := range []struct{ previous, current, want uint64 }{
		{10, 15, 5},
		{15, 15, 0},
		{0, 0, 0},
		{15, 10, 10},
		{math.MaxUint64 - 1, math.MaxUint64, 1},
	} {
		if got := resStatDelta(tc.previous, tc.current); got != tc.want {
			t.Errorf("delta(%d, %d) = %d, want %d", tc.previous, tc.current, got, tc.want)
		}
	}
}

func TestResStatMaxOpenFiles(t *testing.T) {
	const head = "Limit                     Soft Limit           Hard Limit           Units     \nMax cpu time              unlimited            unlimited            seconds   \n"
	got, err := parseResStatMaxOpenFiles(head + "Max open files            1024                 1048576              files     \n")
	if err != nil || got != 1024 {
		t.Fatalf("got %d, %v", got, err)
	}
	got, err = parseResStatMaxOpenFiles(head + "Max open files            unlimited            unlimited            files     \n")
	if err != nil || got != math.MaxUint64 {
		t.Fatalf("unlimited: got %d, %v", got, err)
	}
	if _, err := parseResStatMaxOpenFiles(head); err == nil {
		t.Fatal("expected an error when the line is missing")
	}
	if _, err := parseResStatMaxOpenFiles(head + "Max open files\n"); err == nil {
		t.Fatal("expected an error when the line has no value")
	}

	root := t.TempDir()
	resStatTestWrite(t, root, "42/limits", head+"Max open files            4096                 4096                 files     \n")
	if got, err := readResStatMaxOpenFiles(root, 42); err != nil || got != 4096 {
		t.Fatalf("read: got %d, %v", got, err)
	}
	if _, err := readResStatMaxOpenFiles(root, 99); err == nil {
		t.Fatal("expected an error for a missing process")
	}
}

func TestResStatCountFDs(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"0", "1", "2"} {
		resStatTestWrite(t, root, "42/fd/"+name, "")
	}
	if n, err := countResStatFDs(root, 42); err != nil || n != 3 {
		t.Fatalf("got %d, %v", n, err)
	}
	if _, err := countResStatFDs(root, 99); err == nil {
		t.Fatal("expected an error for a missing process")
	}
}

const resStatNetHead = "Inter-|   Receive                                                |  Transmit\n" +
	" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"

func TestResStatNetDev(t *testing.T) {
	sample := resStatNetHead +
		"    lo: 5000 10 0 0 0 0 0 0 5000 10 0 0 0 0 0 0\n" +
		"  eth0: 123456 100 0 0 0 0 0 0 7890 50 0 0 0 0 0 0\n" +
		"  eth1: 1000 5 0 0 0 0 0 0 2000 6 0 0 0 0 0 0\n"
	got, err := parseResStatNetDev(sample)
	if err != nil {
		t.Fatal(err)
	}
	if got.RxBytes != 124456 || got.TxBytes != 9890 || got.Interfaces != 2 {
		t.Fatalf("got %+v, want rx 124456, tx 9890, 2 interfaces (the loopback is left out)", got)
	}

	onlyLoopback, err := parseResStatNetDev(resStatNetHead + "    lo: 5000 10 0 0 0 0 0 0 5000 10 0 0 0 0 0 0\n")
	if err != nil || onlyLoopback.Interfaces != 0 {
		t.Fatalf("loopback only: got %+v, %v", onlyLoopback, err)
	}
	for _, bad := range []string{
		resStatNetHead + "  eth2: 1 2 3\n",
		resStatNetHead + "  eth3: x 0 0 0 0 0 0 0 1 0 0 0 0 0 0 0\n",
		resStatNetHead + "  eth4: 1 0 0 0 0 0 0 0 y 0 0 0 0 0 0 0\n",
	} {
		if _, err := parseResStatNetDev(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}

	root := t.TempDir()
	resStatTestWrite(t, root, "net/dev", sample)
	if read, err := readResStatNet(root); err != nil || read != got {
		t.Fatalf("read: got %+v, %v", read, err)
	}
	if _, err := readResStatNet(t.TempDir()); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

func TestResStatFlatKeyed(t *testing.T) {
	got, err := parseResStatFlatKeyed("usage_usec 1000000\nuser_usec 800000\n\nnr_throttled 0\n")
	if err != nil {
		t.Fatal(err)
	}
	if got["usage_usec"] != 1000000 || got["user_usec"] != 800000 || got["nr_throttled"] != 0 || len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	for _, bad := range []string{"usage_usec\n", "usage_usec abc\n", "usage_usec 1 2\n", "usage_usec -1\n"} {
		if _, err := parseResStatFlatKeyed(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestResStatPressure(t *testing.T) {
	got, err := parseResStatPressure("some avg10=0.00 avg60=1.50 avg300=0.25 total=299044042\nfull avg10=0.00 avg60=0.50 avg300=0.10 total=1234\n")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Some.Present || !got.Full.Present || got.Some.Avg60 != 1.5 || got.Some.Avg300 != 0.25 || got.Some.Total != 299044042 || got.Full.Avg60 != 0.5 || got.Full.Total != 1234 {
		t.Fatalf("got %+v", got)
	}

	someOnly, err := parseResStatPressure("some avg10=0.00 avg60=0.00 avg300=0.00 total=0\n")
	if err != nil {
		t.Fatal(err)
	}
	if !someOnly.Some.Present || someOnly.Full.Present {
		t.Fatalf("some-only file: got %+v", someOnly)
	}

	for _, bad := range []string{"", "\n", "bogus 1\n", "some avg10=x total=1\n", "some avg10\n", "some total=-1\n"} {
		if _, err := parseResStatPressure(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestResStatIOStat(t *testing.T) {
	got, err := parseResStatIOStat("8:0 rbytes=100 wbytes=200 rios=1 wios=2 dbytes=0 dios=0\n259:1 rbytes=50 wbytes=60 rios=3 wios=4 dbytes=0 dios=0\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.RBytes != 150 || got.WBytes != 260 || got.RIOS != 4 || got.WIOS != 6 || got.Devices != 2 {
		t.Fatalf("got %+v", got)
	}

	cost, err := parseResStatIOStat("8:0 rbytes=1 wbytes=2 rios=3 wios=4 dbytes=0 dios=0 cost.vrate=100.00 cost.usage=0\n")
	if err != nil || cost.WBytes != 2 || cost.Devices != 1 {
		t.Fatalf("cost keys: got %+v, %v", cost, err)
	}

	empty, err := parseResStatIOStat("")
	if err != nil || empty.Devices != 0 {
		t.Fatalf("empty file: got %+v, %v", empty, err)
	}
	for _, bad := range []string{"rbytes=1\n", "8:0 rbytes=abc\n"} {
		if _, err := parseResStatIOStat(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestResStatCgroupFull(t *testing.T) {
	root := t.TempDir()
	resStatTestWrite(t, root, "cgroup.controllers", "cpu memory io pids\n")
	resStatTestWrite(t, root, "cpu.stat", "usage_usec 5000000\nuser_usec 4000000\nsystem_usec 1000000\nnr_periods 10\nnr_throttled 2\nthrottled_usec 300\n")
	resStatTestWrite(t, root, "memory.current", "123456789\n")
	resStatTestWrite(t, root, "memory.peak", "223456789\n")
	resStatTestWrite(t, root, "memory.stat", "anon 1000\nfile 5000\nfile_dirty 40\nfile_writeback 3\nslab 7\n")
	resStatTestWrite(t, root, "memory.events", "low 0\nhigh 0\nmax 0\noom 0\noom_kill 1\n")
	resStatTestWrite(t, root, "io.stat", "8:0 rbytes=100 wbytes=200 rios=1 wios=2 dbytes=0 dios=0\n")
	got := collectResStatCgroup(root)
	if !got.V2 || !got.HasCPU || got.CPUUsageUsec != 5000000 || got.CPUNrThrottled != 2 || got.CPUThrottledUsec != 300 {
		t.Fatalf("cpu: %+v", got)
	}
	if !got.HasMemCurrent || got.MemCurrent != 123456789 || !got.HasMemPeak || got.MemPeak != 223456789 {
		t.Fatalf("memory totals: %+v", got)
	}
	if !got.HasMemStat || got.MemAnon != 1000 || got.MemFile != 5000 || got.MemFileDirty != 40 || got.MemFileWriteback != 3 {
		t.Fatalf("memory.stat: %+v", got)
	}
	if !got.HasMemEvents || got.OOMKill != 1 {
		t.Fatalf("memory.events: %+v", got)
	}
	if !got.HasIO || got.IO.WBytes != 200 || got.IO.Devices != 1 {
		t.Fatalf("io.stat: %+v", got)
	}
	if len(got.Problems) != 0 {
		t.Fatalf("unexpected problems: %v", got.Problems)
	}
}

func TestResStatCgroupMissingOrPartial(t *testing.T) {
	// No cgroup version 2 tree (or version 1): everything is empty, not zero.
	missing := collectResStatCgroup(t.TempDir())
	if missing.V2 || missing.HasCPU || missing.HasMemCurrent || missing.HasMemStat || missing.HasIO || len(missing.Problems) != 0 {
		t.Fatalf("missing tree: %+v", missing)
	}

	// A kernel without memory.peak and a filesystem with no io.stat.
	root := t.TempDir()
	resStatTestWrite(t, root, "cgroup.controllers", "memory\n")
	resStatTestWrite(t, root, "memory.current", "42\n")
	partial := collectResStatCgroup(root)
	if !partial.V2 || !partial.HasMemCurrent || partial.MemCurrent != 42 || partial.HasMemPeak || partial.HasCPU || partial.HasIO || len(partial.Problems) != 0 {
		t.Fatalf("partial tree: %+v", partial)
	}

	// io.stat present but with no device lines (can happen on ZFS): not a source.
	resStatTestWrite(t, root, "io.stat", "")
	if empty := collectResStatCgroup(root); empty.HasIO || len(empty.Problems) != 0 {
		t.Fatalf("empty io.stat: %+v", empty)
	}

	// memory.peak that holds a word is not a number.
	resStatTestWrite(t, root, "memory.peak", "max\n")
	if word := collectResStatCgroup(root); word.HasMemPeak {
		t.Fatalf("memory.peak max: %+v", word)
	}
}

func TestResStatCgroupMalformedFile(t *testing.T) {
	root := t.TempDir()
	resStatTestWrite(t, root, "cgroup.controllers", "memory\n")
	resStatTestWrite(t, root, "memory.stat", "anon notanumber\n")
	resStatTestWrite(t, root, "memory.events", "oom_kill 0\n")
	got := collectResStatCgroup(root)
	if got.HasMemStat || len(got.Problems) != 1 {
		t.Fatalf("malformed memory.stat: %+v", got)
	}
	if !got.HasMemEvents {
		t.Fatalf("one bad file must not hide the others: %+v", got)
	}
}

func TestResStatPressureSet(t *testing.T) {
	cgroup := t.TempDir()
	host := t.TempDir()
	resStatTestWrite(t, cgroup, "io.pressure", "some avg10=1.00 avg60=2.00 avg300=3.00 total=10\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n")

	got := collectResStatPressure(cgroup, host)
	if !got.HasIO || got.IO.Some.Avg60 != 2 || got.FromHost || got.HasMem || got.HasCPU {
		t.Fatalf("cgroup only: %+v", got)
	}

	// No memory.pressure in the cgroup, but the host file exists: use it and say so.
	resStatTestWrite(t, host, "pressure/memory", "some avg10=0.00 avg60=4.00 avg300=0.00 total=1\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n")
	withHost := collectResStatPressure(cgroup, host)
	if !withHost.HasMem || withHost.Mem.Some.Avg60 != 4 || !withHost.FromHost || withHost.HasCPU {
		t.Fatalf("host fallback: %+v", withHost)
	}

	// An unreadable cgroup file falls back to the host file too.
	resStatTestWrite(t, cgroup, "cpu.pressure", "garbage\n")
	resStatTestWrite(t, host, "pressure/cpu", "some avg10=0.00 avg60=7.00 avg300=0.00 total=1\n")
	if cpu := collectResStatPressure(cgroup, host); !cpu.HasCPU || cpu.CPU.Some.Avg60 != 7 {
		t.Fatalf("cpu fallback: %+v", cpu)
	}

	none := collectResStatPressure(t.TempDir(), t.TempDir())
	if none.HasIO || none.HasMem || none.HasCPU || none.FromHost {
		t.Fatalf("nothing present: %+v", none)
	}
}

func TestResStatRuntime(t *testing.T) {
	got := readResStatRuntime()
	if got.Goroutines < 1 || got.HeapInuse == 0 || got.HeapObjects == 0 {
		t.Fatalf("runtime figures look empty: %+v", got)
	}
}
