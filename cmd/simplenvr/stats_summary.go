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
	"sort"
	"strconv"
	"strings"
	"time"
)

// Daily statistics (docs/specs/instrumentation.md, ST3b): turns one UTC day of raw samples into a summary, marks
// the day ok or warn against the thresholds, and keeps the daily JSON files and history.csv. Everything here is a
// plain function of its inputs; nothing starts a goroutine, and nothing is called by the application yet.
//
// Layout under the stats folder:
//
//	daily/YYYYMMDD.json   one summary per UTC day, newest 120 kept
//	history.csv           one row per UTC day, newest 120 kept

const (
	resStatKeepDays   = 120
	resStatPriorDays  = 7
	resStatStatusOK   = "ok"
	resStatStatusWarn = "warn"
)

// resStatThresholds marks a day warn. A warning is a note in the summary and a count in history.csv; nothing is
// sent anywhere. Every figure is a starting point to be tuned against real data.
type resStatThresholds struct {
	NetRxDeviation      float64 // fraction away from the 7-day median of bytes received
	NetRxMinPriorDays   int     // days of history needed before that comparison is made
	WriteAmplification  float64 // bytes the process wrote over bytes received
	IngestRatioMin      float64 // bytes published over bytes received
	PubP95Ms            float64 // day 95th percentile of the per-interval publish p95, in ms
	PSIIOSome5MinPeak   float64 // mean of the 5-minute peaks of io some avg60, in percent
	PSIIOFullMean       float64 // day mean of io full avg60, in percent
	HeapGrowth          float64 // end of day heap over start of day heap
	HeapGrowthDays      int     // days running that growth must hold
	GoroutineGrowth     float64 // day mean over the 7-day median of day means
	CoresGrowth         float64 // average cores over the 7-day median
	RestartsPerCamera   int     // recorder restarts for one camera in a day
	FDsUsedPct          float64 // open descriptors over the limit, in percent
	CeilingMarginPoints float64 // how close to the prune ceiling counts as pressure
	CeilingDays         int     // days running that closeness must hold
	DirtyMinGrowthBytes float64 // smallest rise in dirty bytes that counts as growth
}

var resStatDefaultThresholds = resStatThresholds{
	NetRxDeviation:      0.25,
	NetRxMinPriorDays:   3,
	WriteAmplification:  2.5,
	IngestRatioMin:      0.9,
	PubP95Ms:            1000,
	PSIIOSome5MinPeak:   20,
	PSIIOFullMean:       2,
	HeapGrowth:          1.5,
	HeapGrowthDays:      3,
	GoroutineGrowth:     1.5,
	CoresGrowth:         2,
	RestartsPerCamera:   10,
	FDsUsedPct:          70,
	CeilingMarginPoints: 2,
	CeilingDays:         3,
	DirtyMinGrowthBytes: 1 << 20,
}

// resStatMetric is the day's figures for one raw column, over the samples that had a value.
type resStatMetric struct {
	Samples int     `json:"samples"`
	Sum     float64 `json:"sum"`
	Min     float64 `json:"min"`
	Mean    float64 `json:"mean"`
	P95     float64 `json:"p95"`
	Max     float64 `json:"max"`
}

// resStatDerived holds the figures worked out from the metrics. A pointer that is nil means the sources were not
// available that day; it never means 0.
type resStatDerived struct {
	NetRxBytes            *float64       `json:"net_rx_bytes,omitempty"`
	WriteAmplification    *float64       `json:"write_amplification,omitempty"`
	IngestRatio           *float64       `json:"ingest_ratio,omitempty"`
	AvgCores              *float64       `json:"avg_cores,omitempty"`
	PSIIOSome5MinPeakMean *float64       `json:"psi_io_some_avg60_peak5_mean,omitempty"`
	HeapEndOverStart      *float64       `json:"go_heap_end_over_start,omitempty"`
	GoroutinesMean        *float64       `json:"go_goroutines_mean,omitempty"`
	FDsUsedPctMax         *float64       `json:"fds_used_pct_max,omitempty"`
	FSUsedPctMax          *float64       `json:"fs_used_pct_max,omitempty"`
	DirtyGrowing          *bool          `json:"cg_mem_file_dirty_growing,omitempty"`
	RestartsByCamera      map[string]int `json:"recorder_restarts_by_camera,omitempty"`
}

type resStatWarning struct {
	Metric    string  `json:"metric"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
	Note      string  `json:"note,omitempty"`
}

type resStatDaySummary struct {
	Date            string                   `json:"date"`
	Samples         int                      `json:"samples"`
	ExpectedSamples int                      `json:"expected_samples"`
	AppStarts       int                      `json:"app_starts"`
	Metrics         map[string]resStatMetric `json:"metrics"`
	Derived         resStatDerived           `json:"derived"`
	Status          string                   `json:"status"`
	Warnings        []resStatWarning         `json:"warnings"`
}

type resStatSummaryInput struct {
	Day               time.Time           // any instant inside the UTC day to summarise
	Samples           []resStatSample     // samples of that day; others are ignored
	AppStarts         int                 // how many times the app started that day
	IntervalSeconds   int                 // sampling interval, 60 unless changed
	Prior             []resStatDaySummary // earlier summaries; only the 7 days before Day are used
	FilesystemCeiling int                 // prune ceiling in percent, 0 when unknown
	Thresholds        resStatThresholds   // the zero value means the defaults
}

func resStatFloatPtr(v float64) *float64 { return &v }

// resStatPercentileValue is the nearest-rank percentile of an ascending slice.
func resStatPercentileValue(sorted []float64, p int) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func resStatMedian(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

func summarizeResStatSeries(values []float64) resStatMetric {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return resStatMetric{
		Samples: len(values),
		Sum:     sum,
		Min:     sorted[0],
		Mean:    sum / float64(len(values)),
		P95:     resStatPercentileValue(sorted, 95),
		Max:     sorted[len(sorted)-1],
	}
}

// parseResStatCameras reads the per-camera restart text, "cam1:2;cam7:1", and ignores anything malformed.
func parseResStatCameras(text string) map[string]int {
	out := map[string]int{}
	for _, part := range strings.Split(text, ";") {
		part = strings.TrimSpace(part)
		at := strings.LastIndex(part, ":")
		if at <= 0 {
			continue
		}
		count, err := strconv.Atoi(part[at+1:])
		if err != nil || count <= 0 {
			continue
		}
		out[part[:at]] += count
	}
	return out
}

// resStatDirtyGrowing reports whether the dirty-page figure rose through the whole day: the mean of each quarter
// of the day is above the one before, and the last quarter is at least minGrowth above the first. It needs 8
// samples and returns nil with fewer.
func resStatDirtyGrowing(values []float64, minGrowth float64) *bool {
	if len(values) < 8 {
		return nil
	}
	quarter := len(values) / 4
	means := make([]float64, 4)
	for i := 0; i < 4; i++ {
		part := values[i*quarter : (i+1)*quarter]
		if i == 3 {
			part = values[3*quarter:]
		}
		total := 0.0
		for _, v := range part {
			total += v
		}
		means[i] = total / float64(len(part))
	}
	growing := means[0] < means[1] && means[1] < means[2] && means[2] < means[3] && means[3]-means[0] >= minGrowth
	return &growing
}

// resStatPriorRun reports whether each of the `days` days before day has a summary that satisfies ok.
func resStatPriorRun(window []resStatDaySummary, day time.Time, days int, ok func(resStatDaySummary) bool) bool {
	for age := 1; age <= days; age++ {
		want := day.AddDate(0, 0, -age).Format("20060102")
		found := false
		for _, p := range window {
			if p.Date == want && ok(p) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func resStatPriorValues(window []resStatDaySummary, pick func(resStatDerived) *float64) []float64 {
	var values []float64
	for _, p := range window {
		if v := pick(p.Derived); v != nil {
			values = append(values, *v)
		}
	}
	return values
}

// buildResStatDaySummary works out one UTC day. It never fails: a source that was missing gives a missing figure,
// and a rule that needs a missing figure is skipped, so a day with no data is ok with no warnings.
func buildResStatDaySummary(in resStatSummaryInput) resStatDaySummary {
	day := in.Day.UTC().Truncate(24 * time.Hour)
	th := in.Thresholds
	if th == (resStatThresholds{}) {
		th = resStatDefaultThresholds
	}
	interval := in.IntervalSeconds
	if interval < 1 {
		interval = 60
	}
	samples := make([]resStatSample, 0, len(in.Samples))
	for _, s := range in.Samples {
		if s.Time.UTC().Truncate(24 * time.Hour).Equal(day) {
			samples = append(samples, s)
		}
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Time.Before(samples[j].Time) })

	out := resStatDaySummary{
		Date:            day.Format("20060102"),
		Samples:         len(samples),
		ExpectedSamples: 86400 / interval,
		AppStarts:       in.AppStarts,
		Metrics:         map[string]resStatMetric{},
		Status:          resStatStatusOK,
		Warnings:        []resStatWarning{},
	}
	series := map[string][]float64{}
	for _, name := range resStatColumns {
		for _, s := range samples {
			if v, ok := s.Values[name]; ok {
				series[name] = append(series[name], v)
			}
		}
		if len(series[name]) > 0 {
			out.Metrics[name] = summarizeResStatSeries(series[name])
		}
	}

	d := &out.Derived
	rxMetric, haveRx := out.Metrics["net_rx_bytes"]
	if haveRx {
		d.NetRxBytes = resStatFloatPtr(rxMetric.Sum)
	}
	if m, ok := out.Metrics["io_wchar"]; ok && haveRx && rxMetric.Sum > 0 {
		d.WriteAmplification = resStatFloatPtr(m.Sum / rxMetric.Sum)
	}
	if m, ok := out.Metrics["pub_bytes"]; ok && haveRx && rxMetric.Sum > 0 {
		d.IngestRatio = resStatFloatPtr(m.Sum / rxMetric.Sum)
	}
	if m, ok := out.Metrics["cg_cpu_usec"]; ok {
		seconds := float64(m.Samples * interval)
		if iv, ok := out.Metrics["interval_s"]; ok && iv.Sum > 0 {
			seconds = iv.Sum
		}
		d.AvgCores = resStatFloatPtr(m.Sum / seconds / 1e6)
	}
	if _, ok := out.Metrics["psi_io_some_avg60"]; ok {
		peaks := map[int64]float64{}
		for _, s := range samples {
			v, ok := s.Values["psi_io_some_avg60"]
			if !ok {
				continue
			}
			bucket := s.Time.UTC().Unix() / 300
			if cur, seen := peaks[bucket]; !seen || v > cur {
				peaks[bucket] = v
			}
		}
		total := 0.0
		for _, p := range peaks {
			total += p
		}
		d.PSIIOSome5MinPeakMean = resStatFloatPtr(total / float64(len(peaks)))
	}
	if heap := series["go_heap_inuse"]; len(heap) >= 2 && heap[0] > 0 {
		d.HeapEndOverStart = resStatFloatPtr(heap[len(heap)-1] / heap[0])
	}
	if m, ok := out.Metrics["go_goroutines"]; ok {
		d.GoroutinesMean = resStatFloatPtr(m.Mean)
	}
	if open, ok := out.Metrics["fds_open"]; ok {
		if limit, ok := out.Metrics["fds_limit"]; ok && limit.Max > 0 {
			d.FDsUsedPctMax = resStatFloatPtr(open.Max / limit.Max * 100)
		}
	}
	if m, ok := out.Metrics["fs_used_pct"]; ok {
		d.FSUsedPctMax = resStatFloatPtr(m.Max)
	}
	d.DirtyGrowing = resStatDirtyGrowing(series["cg_mem_file_dirty"], th.DirtyMinGrowthBytes)
	byCamera := map[string]int{}
	for _, s := range samples {
		for id, n := range parseResStatCameras(s.Cameras) {
			byCamera[id] += n
		}
	}
	if len(byCamera) > 0 {
		d.RestartsByCamera = byCamera
	}

	var window []resStatDaySummary
	for _, p := range in.Prior {
		previous, err := time.Parse("20060102", p.Date)
		if err != nil {
			continue
		}
		if age := int(day.Sub(previous) / (24 * time.Hour)); age >= 1 && age <= resStatPriorDays {
			window = append(window, p)
		}
	}
	sort.Slice(window, func(i, j int) bool { return window[i].Date < window[j].Date })

	warn := func(metric string, value, threshold float64, note string) {
		out.Warnings = append(out.Warnings, resStatWarning{Metric: metric, Value: value, Threshold: threshold, Note: note})
	}

	if d.NetRxBytes != nil {
		priors := resStatPriorValues(window, func(x resStatDerived) *float64 { return x.NetRxBytes })
		if len(priors) >= th.NetRxMinPriorDays {
			if median := resStatMedian(priors); median > 0 {
				if deviation := math.Abs(*d.NetRxBytes-median) / median; deviation > th.NetRxDeviation {
					warn("net_rx_bytes", deviation, th.NetRxDeviation, fmt.Sprintf("%.0f bytes against a 7-day median of %.0f", *d.NetRxBytes, median))
				}
			}
		}
	}
	if d.WriteAmplification != nil && *d.WriteAmplification > th.WriteAmplification {
		warn("write_amplification", *d.WriteAmplification, th.WriteAmplification, "bytes written over bytes received")
	}
	if d.IngestRatio != nil && *d.IngestRatio < th.IngestRatioMin {
		warn("ingest_ratio", *d.IngestRatio, th.IngestRatioMin, "bytes published over bytes received")
	}
	if m, ok := out.Metrics["pub_ms_p95"]; ok && m.P95 > th.PubP95Ms {
		warn("pub_ms_p95", m.P95, th.PubP95Ms, "")
	}
	for _, name := range []string{"pub_failed", "pub_queue_refused", "cg_oom_kill"} {
		if m, ok := out.Metrics[name]; ok && m.Sum > 0 {
			warn(name, m.Sum, 0, "")
		}
	}
	if d.PSIIOSome5MinPeakMean != nil && *d.PSIIOSome5MinPeakMean > th.PSIIOSome5MinPeak {
		warn("psi_io_some_avg60", *d.PSIIOSome5MinPeakMean, th.PSIIOSome5MinPeak, "mean of the 5-minute peaks")
	}
	if m, ok := out.Metrics["psi_io_full_avg60"]; ok && m.Mean > th.PSIIOFullMean {
		warn("psi_io_full_avg60", m.Mean, th.PSIIOFullMean, "day mean")
	}
	if d.DirtyGrowing != nil && *d.DirtyGrowing {
		warn("cg_mem_file_dirty", out.Metrics["cg_mem_file_dirty"].Max, th.DirtyMinGrowthBytes, "rose through the whole day")
	}
	if d.HeapEndOverStart != nil && *d.HeapEndOverStart > th.HeapGrowth {
		if resStatPriorRun(window, day, th.HeapGrowthDays-1, func(p resStatDaySummary) bool {
			return p.Derived.HeapEndOverStart != nil && *p.Derived.HeapEndOverStart > th.HeapGrowth
		}) {
			warn("go_heap_inuse", *d.HeapEndOverStart, th.HeapGrowth, fmt.Sprintf("end of day over start of day, %d days running", th.HeapGrowthDays))
		}
	}
	if d.GoroutinesMean != nil {
		priors := resStatPriorValues(window, func(x resStatDerived) *float64 { return x.GoroutinesMean })
		if len(priors) >= th.NetRxMinPriorDays {
			if median := resStatMedian(priors); median > 0 && *d.GoroutinesMean > median*th.GoroutineGrowth {
				warn("go_goroutines", *d.GoroutinesMean, median*th.GoroutineGrowth, fmt.Sprintf("7-day median of day means is %.1f", median))
			}
		}
	}
	if d.AvgCores != nil {
		priors := resStatPriorValues(window, func(x resStatDerived) *float64 { return x.AvgCores })
		if len(priors) >= th.NetRxMinPriorDays {
			if median := resStatMedian(priors); median > 0 && *d.AvgCores > median*th.CoresGrowth {
				warn("avg_cores", *d.AvgCores, median*th.CoresGrowth, fmt.Sprintf("7-day median is %.3f", median))
			}
		}
	}
	cameraIDs := make([]string, 0, len(byCamera))
	for id := range byCamera {
		cameraIDs = append(cameraIDs, id)
	}
	sort.Strings(cameraIDs)
	for _, id := range cameraIDs {
		if byCamera[id] > th.RestartsPerCamera {
			warn("recorder_restarts:"+id, float64(byCamera[id]), float64(th.RestartsPerCamera), "")
		}
	}
	if d.FDsUsedPctMax != nil && *d.FDsUsedPctMax > th.FDsUsedPct {
		warn("fds_open", *d.FDsUsedPctMax, th.FDsUsedPct, "percent of the limit")
	}
	if in.FilesystemCeiling > 0 && d.FSUsedPctMax != nil {
		limit := float64(in.FilesystemCeiling) - th.CeilingMarginPoints
		if *d.FSUsedPctMax >= limit && resStatPriorRun(window, day, th.CeilingDays-1, func(p resStatDaySummary) bool {
			return p.Derived.FSUsedPctMax != nil && *p.Derived.FSUsedPctMax >= limit
		}) {
			warn("fs_used_pct", *d.FSUsedPctMax, limit, fmt.Sprintf("within %.0f points of the %d%% ceiling, %d days running", th.CeilingMarginPoints, in.FilesystemCeiling, th.CeilingDays))
		}
	}

	if len(out.Warnings) > 0 {
		out.Status = resStatStatusWarn
	}
	return out
}

// writeResStatDaily writes daily/YYYYMMDD.json atomically.
func writeResStatDaily(dir string, s resStatDaySummary) error {
	if _, err := time.Parse("20060102", s.Date); err != nil {
		return fmt.Errorf("summary date %q: %w", s.Date, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "daily"), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeResStatFileAtomic(filepath.Join(dir, "daily", s.Date+".json"), append(data, '\n'))
}

// readResStatPriorDailies reads the summaries of the `days` days before day, oldest first. A missing or
// unreadable file, or one whose date does not match its name, is skipped.
func readResStatPriorDailies(dir string, day time.Time, days int) []resStatDaySummary {
	start := day.UTC().Truncate(24 * time.Hour)
	var out []resStatDaySummary
	for age := days; age >= 1; age-- {
		date := start.AddDate(0, 0, -age).Format("20060102")
		data, err := os.ReadFile(filepath.Join(dir, "daily", date+".json"))
		if err != nil {
			continue
		}
		var s resStatDaySummary
		if json.Unmarshal(data, &s) != nil || s.Date != date {
			continue
		}
		out = append(out, s)
	}
	return out
}

// pruneResStatDailies keeps the newest `keep` daily files and deletes the rest. Only regular files named
// YYYYMMDD.json with a real date are considered. A failed delete does not stop the others.
func pruneResStatDailies(dir string, keep int) (int, error) {
	if keep < 1 {
		return 0, errors.New("daily summary retention must be at least 1")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "daily"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || len(name) != len("20060102.json") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if _, err := time.Parse("20060102", name[:8]); err != nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) <= keep {
		return 0, nil
	}
	removed := 0
	var firstErr error
	for _, name := range names[:len(names)-keep] {
		if err := os.Remove(filepath.Join(dir, "daily", name)); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

var resStatHistoryHeader = []string{
	"date", "status", "samples", "net_rx_bytes", "io_wchar_bytes", "write_amplification",
	"avg_cores", "mem_anon_max", "pub_ms_p95", "psi_io_some_avg60_max", "warnings",
}

// resStatHistoryRecord is the one-line view of a day. A figure that was not available is an empty field.
func resStatHistoryRecord(s resStatDaySummary) []string {
	fixed := func(v float64, places int) string { return strconv.FormatFloat(v, 'f', places, 64) }
	optional := func(p *float64, places int) string {
		if p == nil {
			return ""
		}
		return fixed(*p, places)
	}
	metric := func(name string, pick func(resStatMetric) float64, places int) string {
		if m, ok := s.Metrics[name]; ok {
			return fixed(pick(m), places)
		}
		return ""
	}
	return []string{
		s.Date,
		s.Status,
		strconv.Itoa(s.Samples),
		optional(s.Derived.NetRxBytes, 0),
		metric("io_wchar", func(m resStatMetric) float64 { return m.Sum }, 0),
		optional(s.Derived.WriteAmplification, 3),
		optional(s.Derived.AvgCores, 3),
		metric("cg_mem_anon", func(m resStatMetric) float64 { return m.Max }, 0),
		metric("pub_ms_p95", func(m resStatMetric) float64 { return m.P95 }, 1),
		metric("psi_io_some_avg60", func(m resStatMetric) float64 { return m.Max }, 2),
		strconv.Itoa(len(s.Warnings)),
	}
}

// readResStatHistory returns the data rows of history.csv. A missing file gives no rows and no error. Rows with
// the wrong number of fields or no date are dropped.
func readResStatHistory(dir string) ([][]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "history.csv"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	var rows [][]string
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		var parseErr *csv.ParseError
		if errors.As(err, &parseErr) {
			continue
		}
		if err != nil {
			return rows, err
		}
		if len(record) != len(resStatHistoryHeader) {
			continue
		}
		if _, err := time.Parse("20060102", record[0]); err != nil {
			continue
		}
		rows = append(rows, record)
	}
}

// upsertResStatHistory adds or replaces the row for the summary's date, sorts the rows by date, keeps the newest
// `keep`, and rewrites history.csv atomically.
func upsertResStatHistory(dir string, s resStatDaySummary, keep int) error {
	if keep < 1 {
		return errors.New("history retention must be at least 1")
	}
	if _, err := time.Parse("20060102", s.Date); err != nil {
		return fmt.Errorf("summary date %q: %w", s.Date, err)
	}
	rows, err := readResStatHistory(dir)
	if err != nil {
		return err
	}
	byDate := map[string][]string{}
	for _, row := range rows {
		byDate[row[0]] = row
	}
	byDate[s.Date] = resStatHistoryRecord(s)
	dates := make([]string, 0, len(byDate))
	for date := range byDate {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	if len(dates) > keep {
		dates = dates[len(dates)-keep:]
	}
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.Write(resStatHistoryHeader); err != nil {
		return err
	}
	for _, date := range dates {
		if err := writer.Write(byDate[date]); err != nil {
			return err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeResStatFileAtomic(filepath.Join(dir, "history.csv"), buf.Bytes())
}
