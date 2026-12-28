package main

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Issue 54. The core of the recorder that replaces one FFmpeg per chunk with one long-lived FFmpeg that cuts
// files with the segment muxer (continuous_session.go runs it).
//
// FFmpeg writes every segment to a root-level file named by its own strftime pattern,
// <YYYYMMDD_HHMMSS>_<label>.mp4.tmp. That is the shape startup recovery already adopts after a crash
// (recoverStampedTemporary). When a segment is closed FFmpeg writes one line to a CSV list on a pipe:
// file name, start time and end time in seconds. FFmpeg must run with TZ=UTC so the pattern is UTC.
//
// The stamped times do not come from the file name. The muxer opens the first file only after FFmpeg has
// probed the input, so that file's name second can be several seconds later than the first media it holds
// (measured: a 2 s overlap at the first boundary). Instead a segment ends when its row arrives and starts where
// the previous segment of the session ended (anchoredAt). Consecutive names then overlap by 0 or 1 s and never
// leave a gap, whatever the jitter.

const continuousSegmentMaxSeconds = 24 * 3600

var errContinuousSegmentRow = errors.New("segment list row not usable")

// continuousSegmentPattern is the output pattern for FFmpeg's segment muxer. The label must be valid for
// stampedLabelValid, which also keeps it free of strftime directives.
func continuousSegmentPattern(label string) string {
	return "%Y%m%d_%H%M%S_" + label + ".mp4.tmp"
}

// continuousSegmentRow is one line of FFmpeg's CSV segment list.
type continuousSegmentRow struct {
	Path       string
	Begin, End float64
}

func parseContinuousSegmentRow(record []string) (continuousSegmentRow, error) {
	if len(record) < 3 {
		return continuousSegmentRow{}, errContinuousSegmentRow
	}
	begin, beginErr := strconv.ParseFloat(strings.TrimSpace(record[1]), 64)
	end, endErr := strconv.ParseFloat(strings.TrimSpace(record[2]), 64)
	duration := end - begin
	if beginErr != nil || endErr != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || duration > continuousSegmentMaxSeconds {
		return continuousSegmentRow{}, errContinuousSegmentRow
	}
	return continuousSegmentRow{Path: record[0], Begin: begin, End: end}, nil
}

// continuousSegment is a closed segment that is ready to be published. Partial marks a file that was closed
// because the session was interrupted, so it is shorter than requested.
type continuousSegment struct {
	Path       string
	Start, End time.Time
	Label      string
	Partial    bool
}

// newContinuousSegment accepts only a file named by continuousSegmentPattern(label). Any directory part of
// the row's path is ignored: the file is always taken from cameraDir. Start and End are provisional, taken from
// the file name and the media duration; the recorder re-stamps them with anchoredAt.
func newContinuousSegment(cameraDir string, row continuousSegmentRow, label string) (continuousSegment, error) {
	base := filepath.Base(row.Path)
	suffix := "_" + label + ".mp4.tmp"
	if !stampedLabelValid(label) || len(base) != 15+len(suffix) || !strings.HasSuffix(base, suffix) {
		return continuousSegment{}, errContinuousSegmentRow
	}
	start, err := time.ParseInLocation(stampTimeLayout, base[:15], time.UTC)
	duration := row.End - row.Begin
	if err != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || duration > continuousSegmentMaxSeconds {
		return continuousSegment{}, errContinuousSegmentRow
	}
	end := start.Add(time.Duration(math.Round(duration * float64(time.Second))))
	return continuousSegment{Path: filepath.Join(cameraDir, base), Start: start, End: end, Label: label}, nil
}

// anchoredAt re-stamps the segment from the wall clock. It ends when its row arrived, which is when the muxer
// closed the file, and it lasted the media duration, so it started that long before. When it follows another
// segment of the same session within a second of where that one ended, it starts exactly there, so two
// consecutive segments meet at one instant and their stamped names (start floored, end rounded up) overlap by
// 0 or 1 s. Anchoring to the arrival each time keeps camera clock drift from accumulating.
func (s continuousSegment) anchoredAt(arrival, previousEnd time.Time) continuousSegment {
	length := s.End.Sub(s.Start)
	s.End = arrival.UTC()
	s.Start = s.End.Add(-length)
	if !previousEnd.IsZero() && s.Start.Sub(previousEnd).Abs() < time.Second {
		s.Start = previousEnd
	}
	return s
}

// continuousOpenTolerance absorbs the whole-second file name and normal jitter in notAfterOpen.
const continuousOpenTolerance = 2 * time.Second

// notAfterOpen corrects a segment whose row arrived long after its last frame. That happens when the camera goes
// silent and FFmpeg closes the file only when the connection ends or times out: anchoredAt then places the whole
// file later by the length of the silence. The media cannot start after its file was opened, so a start later than
// that moves the segment back to it. The length does not change. A zero opened means unknown and changes nothing.
func (s continuousSegment) notAfterOpen(opened time.Time) continuousSegment {
	if opened.IsZero() {
		return s
	}
	if late := s.Start.Sub(opened); late > continuousOpenTolerance {
		s.Start = s.Start.Add(-late)
		s.End = s.End.Add(-late)
	}
	return s
}

// firstSegmentOpened is when the first file of a session was opened, from the second in its name. Later files are
// opened when the previous one closes, so they do not need it. The result is counted back from closed with the
// monotonic clock, so a clock correction during the file does not move it. It is zero when the name does not lie
// between the session start and closed, which means the clock was set in between.
func firstSegmentOpened(sessionStart, closed, name time.Time) time.Time {
	elapsed := closed.Sub(sessionStart)
	sinceStart := name.Sub(sessionStart.Round(0).Truncate(time.Second))
	if sinceStart < 0 || sinceStart > elapsed+time.Second {
		return time.Time{}
	}
	return closed.Add(sinceStart - elapsed)
}

// readContinuousSegmentList reads FFmpeg's CSV segment list until it ends and calls handle for every usable
// row. Rows that cannot be used are counted and skipped. A read error on the pipe itself stops the loop and
// is returned, so a broken pipe can never spin.
func readContinuousSegmentList(r io.Reader, cameraDir, label string, handle func(continuousSegment)) (int, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	skipped := 0
	for {
		record, err := reader.Read()
		if err == io.EOF {
			return skipped, nil
		}
		var parseErr *csv.ParseError
		if errors.As(err, &parseErr) {
			skipped++
			continue
		}
		if err != nil {
			return skipped, err
		}
		row, err := parseContinuousSegmentRow(record)
		if err != nil {
			skipped++
			continue
		}
		segment, err := newContinuousSegment(cameraDir, row, label)
		if err != nil {
			skipped++
			continue
		}
		handle(segment)
	}
}

// continuousSegmentPublisher publishes closed segments one at a time, in order, on its own goroutine, so the
// reader of FFmpeg's segment list never waits for validation or the disk. When the queue is full submit
// returns false. A file that was refused or could not be published is tried again after the next file that is
// published, so it does not stay invisible for as long as the session lasts. What is still left when the session
// ends is adopted by recovery.
type continuousSegmentPublisher struct {
	mu      sync.Mutex
	closed  bool
	jobs    chan continuousSegment
	done    chan struct{}
	publish func(continuousSegment) error
	report  func(continuousSegment, error)
	kept    []keptSegment // guarded by mu
}

// continuousPublishAttempts bounds the retries, so a damaged file is not checked for as long as the camera runs.
const continuousPublishAttempts = 6

// continuousKeptSegments bounds the list. Recovery adopts anything beyond it.
const continuousKeptSegments = 256

type keptSegment struct {
	segment  continuousSegment
	attempts int
}

func (p *continuousSegmentPublisher) keepLocked(k keptSegment) {
	if k.attempts < continuousPublishAttempts && len(p.kept) < continuousKeptSegments {
		p.kept = append(p.kept, k)
	}
}

// retryKept tries every kept file once. It stops early when the session is over or a new file is waiting.
func (p *continuousSegmentPublisher) retryKept() {
	p.mu.Lock()
	kept := p.kept
	p.kept = nil
	p.mu.Unlock()
	for _, k := range kept {
		p.mu.Lock()
		wait := p.closed || len(p.jobs) > 0
		if wait {
			p.keepLocked(k)
		}
		p.mu.Unlock()
		if wait {
			continue
		}
		if p.publish(k.segment) != nil {
			k.attempts++
			p.mu.Lock()
			p.keepLocked(k)
			p.mu.Unlock()
		}
	}
}

func newContinuousSegmentPublisher(depth int, publish func(continuousSegment) error, report func(continuousSegment, error)) *continuousSegmentPublisher {
	if depth < 1 {
		depth = 1
	}
	p := &continuousSegmentPublisher{jobs: make(chan continuousSegment, depth), done: make(chan struct{}), publish: publish, report: report}
	go func() {
		defer close(p.done)
		for segment := range p.jobs {
			err := p.publish(segment)
			if p.report != nil {
				p.report(segment, err)
			}
			if err == nil {
				p.retryKept()
				continue
			}
			p.mu.Lock()
			p.keepLocked(keptSegment{segment, 1})
			p.mu.Unlock()
		}
	}()
	return p
}

func (p *continuousSegmentPublisher) submit(segment continuousSegment) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	select {
	case p.jobs <- segment:
		resStatQueueDepth(len(p.jobs))
		return true
	default:
		resStatQueueRefused()
		p.keepLocked(keptSegment{segment, 0})
		return false
	}
}

// close stops accepting segments and waits until every queued segment has been published.
func (p *continuousSegmentPublisher) close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
	<-p.done
}

// publishContinuousSegment validates a closed segment and publishes it under its stamped name, under the media
// lease. It keeps working after ctx is cancelled so that the file open at shutdown is still published. A failed
// segment is left for a later attempt or for recovery unless it is empty.
func publishContinuousSegment(ctx context.Context, cameraDir string, segment continuousSegment) error {
	finalizeCtx, cancel := publicationContext(ctx)
	defer cancel()
	err := func() error {
		lease, err := recordingMediaOwnership.acquire(finalizeCtx)
		if err != nil {
			return err
		}
		defer lease.release()
		token := resStatPublishBegin(segment.Path)
		_, err = publishStampedRecordingLeased(finalizeCtx, lease, segment.Path, cameraDir, segment.Start, segment.End, segment.Label, segment.Partial)
		resStatPublishEnd(token, err)
		return err
	}()
	if err != nil {
		removeEmptyRecording(segment.Path)
	}
	return err
}
