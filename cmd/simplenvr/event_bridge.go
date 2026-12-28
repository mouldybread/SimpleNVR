package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The segment being written when a trigger arrives cannot be pinned with the
// others, because it is not closed yet. Without it the clip skips from the last
// closed segment to the first frame of the capture. The bridge adds that segment
// after the capture and cuts it at the capture's first video frame, which both
// connections received with identical bytes. If that frame is not found exactly
// once, nothing is added: a clip may keep the gap, but never repeats footage.
//
// A capture gets no video until the camera's next keyframe, so a short event can
// end without any. The segmenter was connected all the time and has that footage:
// the clip is then made of its segments alone, up to one that closed after the event.

const (
	bridgeHoldBefore  = 2 * segmentSize  // a segment can close just before the selection and register after it
	bridgeHoldAfter   = 45 * time.Second // covers a slow connection plus a long keyframe interval
	bridgeWait        = 15 * time.Second // for short captures that end before the segment closes
	bridgeConnect     = 10 * time.Second
	bridgeStreamSkew  = time.Second // the two connections do not deliver a frame at the same moment
	bridgeWaitCheck   = 250 * time.Millisecond
	bridgeProbeBudget = 10 * time.Second
	bridgeMatchFrames = 8
	// Cut just before the matched frame; the probe rounds times to a microsecond.
	bridgeCutMargin = 0.0005
	// Audio that starts this much before the first video frame is trimmed.
	bridgeAudioLead = 0.001
)

var (
	errEventBridge  = errors.New("prebuffer and capture could not be joined exactly")
	errEventNoVideo = errors.New("the capture has no video, because it ended before the camera sent a keyframe")
)

// eventJoin describes where input number `input` ends and the capture begins.
type eventJoin struct {
	noCapture bool // the inputs cover the event and the capture has no video; nothing else is set
	input     int
	cut       bool // false: the input is used whole
	frames    int  // video frames of a cut input that are used
	outpoint  float64
	duration  float64 // where the capture begins; 0 leaves it to FFmpeg
	trim      bool
	inpoint   float64
}

const maxEventConcatPlanBytes = maxRecoveryManifestBytes

// eventConcatPlan is the only place that formats concat.txt.
func eventConcatPlan(names []string, capture string, join *eventJoin) (string, error) {
	var list strings.Builder
	if join != nil && join.noCapture {
		join = nil
	} else {
		names = append(append([]string(nil), names...), capture)
	}
	for i, name := range names {
		if strings.ContainsAny(name, "/'\r\n\\") {
			return list.String(), errStagingInventory
		}
		fmt.Fprintf(&list, "file '%s'\n", name)
		if join == nil {
			continue
		}
		if i < len(names)-1 && i == join.input {
			if join.cut {
				fmt.Fprintf(&list, "outpoint %.6f\n", join.outpoint)
			}
			if join.duration > 0 {
				fmt.Fprintf(&list, "duration %.6f\n", join.duration)
			}
		}
		if i == len(names)-1 && join.trim {
			fmt.Fprintf(&list, "inpoint %.6f\n", join.inpoint)
		}
	}
	return list.String(), nil
}

// holdBridge keeps segments closing around this selection out of pruning until
// releaseBridge. bridgeMutex is a leaf lock.
func (bm *BufferManager) holdBridge(job *bufferEvent, selectedAt time.Time) {
	bm.bridgeMutex.Lock()
	defer bm.bridgeMutex.Unlock()
	if bm.bridgeHolds == nil {
		bm.bridgeHolds = make(map[*bufferEvent]time.Time)
	}
	bm.bridgeHolds[job] = selectedAt
}

func (bm *BufferManager) releaseBridge(job *bufferEvent) {
	bm.bridgeMutex.Lock()
	defer bm.bridgeMutex.Unlock()
	delete(bm.bridgeHolds, job)
}

func bridgeWindow(selectedAt time.Time, clock segmentClockEntry) bool {
	at := clock.observation.received
	return clock.observation.observed && at.After(selectedAt.Add(-bridgeHoldBefore)) && !at.After(selectedAt.Add(bridgeHoldAfter))
}

// bridgeHeld is called with bufferMutex held.
func (bm *BufferManager) bridgeHeld(path string) bool {
	bm.bridgeMutex.Lock()
	defer bm.bridgeMutex.Unlock()
	for _, selectedAt := range bm.bridgeHolds {
		if bridgeWindow(selectedAt, bm.segmentClocks[path]) {
			return true
		}
	}
	return false
}

type bridgeSegment struct {
	segment BufferSegment
	clock   segmentClockEntry
	pinned  bool
}

func (bm *BufferManager) bridgeCandidates(t *eventSelectionTiming) []bridgeSegment {
	pinned := make(map[string]bool, len(t.inputs))
	for _, input := range t.inputs {
		pinned[input.source] = true
	}
	bm.bufferMutex.RLock()
	defer bm.bufferMutex.RUnlock()
	var out []bridgeSegment
	for _, segment := range bm.buffer {
		clock := bm.segmentClocks[segment.FilePath]
		if pinned[segment.FilePath] || !bridgeWindow(t.selectedAt, clock) {
			continue
		}
		if n := len(t.inputs); n > 0 && segment.StartTime.Before(t.inputs[n-1].declaredStart) {
			continue
		}
		out = append(out, bridgeSegment{segment: segment, clock: clock})
	}
	return out
}

// waitForBridge returns once a segment has closed that must reach past the
// capture's first video frame. The capture's clock starts at the connection and
// its duration counts from there, but video starts at the next keyframe, which
// can be seconds later. firstFrame is that frame's time on the capture's clock.
func (bm *BufferManager) waitForBridge(ctx context.Context, t *eventSelectionTiming, firstFrame float64) []bridgeSegment {
	began := t.runReturned.Add(-time.Duration(t.duration) * time.Second)
	if !t.captureComplete() {
		// An interrupted capture was shorter. Allow for a slow connection instead.
		began = t.runReturned
		if latest := t.runEntered.Add(bridgeConnect); began.After(latest) {
			began = latest
		}
	}
	started := began.Add(time.Duration(firstFrame*float64(time.Second)) + bridgeStreamSkew)
	// A complete join is not worth refusing the next event for.
	segments, _ := bm.waitForSegment(ctx, t, started, time.Now().Add(bridgeWait), bm.slotsFull)
	return segments
}

// waitForEventSegments does the same for the end of an event whose capture has
// no video. Its footage is nowhere else, so it gives up its place only to a newer
// event, whose own prebuffer then has the same footage.
func (bm *BufferManager) waitForEventSegments(ctx context.Context, t *eventSelectionTiming) ([]bridgeSegment, bool) {
	ended := t.selectedAt.Add(time.Duration(t.duration)*time.Second + bridgeStreamSkew)
	return bm.waitForSegment(ctx, t, ended, t.selectedAt.Add(bridgeHoldAfter), func() bool {
		return bm.slotsFull() && bm.newerBridge(t.selectedAt)
	})
}

func (bm *BufferManager) slotsFull() bool { return len(bm.slots) == cap(bm.slots) }

func (bm *BufferManager) newerBridge(selectedAt time.Time) bool {
	bm.bridgeMutex.Lock()
	defer bm.bridgeMutex.Unlock()
	for _, other := range bm.bridgeHolds {
		if other.After(selectedAt) {
			return true
		}
	}
	return false
}

// waitForSegment returns the segments up to the first that closed at `until` or
// later, and whether there is one.
func (bm *BufferManager) waitForSegment(ctx context.Context, t *eventSelectionTiming, until, deadline time.Time, yield func() bool) ([]bridgeSegment, bool) {
	for {
		candidates := bm.bridgeCandidates(t)
		for i, c := range candidates {
			if !c.clock.observation.received.Before(until) {
				return candidates[:i+1], true
			}
		}
		if yield() || !bm.segmenting.Load() || !time.Now().Before(deadline) || !waitContext(ctx, bridgeWaitCheck) {
			return candidates, false
		}
	}
}

func waitContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type bridgePacket struct {
	hash     string
	pts, dts float64
}

type bridgeMedia struct {
	start, duration float64
	packets         []bridgePacket
}

func probeBridgeMedia(parent context.Context, path string, limit int) (bridgeMedia, error) {
	ctx, cancel := context.WithTimeout(parent, bridgeProbeBudget)
	defer cancel()
	args := []string{"-v", "error", "-select_streams", "v:0", "-show_data_hash", "md5", "-show_entries", "packet=pts_time,dts_time,data_hash:format=start_time,duration", "-of", "json"}
	if limit > 0 {
		args = append(args, "-read_intervals", "%+#"+strconv.Itoa(limit))
	}
	cmd := exec.CommandContext(ctx, "ffprobe", append(args, path)...)
	cmd.WaitDelay = 2 * time.Second
	data, err := cmd.Output()
	if err != nil {
		return bridgeMedia{}, err
	}
	return decodeBridgeMedia(data)
}

func decodeBridgeMedia(data []byte) (bridgeMedia, error) {
	var raw struct {
		Packets []struct {
			PTS  string `json:"pts_time"`
			DTS  string `json:"dts_time"`
			Hash string `json:"data_hash"`
		} `json:"packets"`
		Format struct {
			Start    string `json:"start_time"`
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return bridgeMedia{}, err
	}
	number := func(s string) (float64, bool) {
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	var out bridgeMedia
	var ok bool
	if out.start, ok = number(raw.Format.Start); !ok {
		return bridgeMedia{}, errEventBridge
	}
	if out.duration, ok = number(raw.Format.Duration); !ok {
		return bridgeMedia{}, errEventBridge
	}
	for _, p := range raw.Packets {
		pts, ptsOK := number(p.PTS)
		dts, dtsOK := number(p.DTS)
		if !ptsOK || !dtsOK || p.Hash == "" {
			return bridgeMedia{}, errEventBridge
		}
		out.packets = append(out.packets, bridgePacket{p.Hash, pts, dts})
	}
	return out, nil
}

// matchBridge finds the only place where the capture's first frames occur.
func matchBridge(files []bridgeMedia, capture bridgeMedia) (file, packet int, found bool) {
	want := capture.packets
	if len(want) > bridgeMatchFrames {
		want = want[:bridgeMatchFrames]
	}
	if len(want) == 0 {
		return 0, 0, false
	}
	type position struct{ file, packet int }
	var all []position
	for f, media := range files {
		for p := range media.packets {
			all = append(all, position{f, p})
		}
	}
	for i := range all {
		// The capture can start in the last frames of the newest segment, so a
		// run may end with the data. A very short capture can hold a single frame.
		// Either way the first frame is a whole picture and must be unique.
		n := min(len(want), len(all)-i)
		same := true
		for k := 0; k < n && same; k++ {
			same = files[all[i+k].file].packets[all[i+k].packet].hash == want[k].hash
		}
		if !same {
			continue
		}
		if found {
			return 0, 0, false
		}
		file, packet, found = all[i].file, all[i].packet, true
	}
	return file, packet, found
}

// newEventJoin places the capture's first video frame exactly where the matched
// frame was. Cutting uses decode times and placing uses presentation times, which
// differ when the camera sends B-frames.
//
// media is the input that ends at the join: cut at `packet`, or whole when that is 0.
func newEventJoin(input int, media bridgeMedia, packet int, capture bridgeMedia) *eventJoin {
	first := capture.packets[0]
	join := &eventJoin{input: input}
	origin := capture.start
	if first.pts-capture.start > bridgeAudioLead {
		join.trim, join.inpoint, origin = true, first.dts, first.dts
	}
	if packet > 0 {
		matched := media.packets[packet]
		join.cut, join.frames = true, packet
		join.outpoint = matched.dts - bridgeCutMargin
		join.duration = matched.pts - media.start - (first.pts - origin)
	} else if join.trim && first.pts > first.dts {
		join.duration = media.duration - (first.pts - origin)
	}
	return join
}

// bridgeEventGap runs on the job's worker between capture and assembly. Every
// failure leaves the clip as it would be without a bridge.
func (bm *BufferManager) bridgeEventGap(job *bufferEvent, eventFile string) {
	defer bm.releaseBridge(job)
	if job.inventory == nil || !job.timing.bound(bm, job) || !job.timing.captureComplete() {
		return
	}
	if err := bm.tryBridgeEventGap(bm.ctx, job, eventFile); err != nil && bm.ctx.Err() == nil {
		log.Printf("Event clip for camera %s event %s is assembled without the footage around the trigger: %v", bm.camera.ID, job.event.ID, err)
	}
}

func (bm *BufferManager) tryBridgeEventGap(ctx context.Context, job *bufferEvent, eventFile string) error {
	t := job.timing
	// Checked first: a capture without any stream has no times to probe either.
	if frames, err := countMediaFrames(ctx, eventFile); err != nil {
		return err
	} else if frames.video == 0 {
		return bm.useEventSegments(ctx, job)
	}
	capture, err := probeBridgeMedia(ctx, eventFile, bridgeMatchFrames)
	if err != nil {
		return err
	}
	segments := bm.waitForBridge(ctx, t, capture.packets[0].pts)
	// A server that replays its last frames to new clients can start the capture
	// inside the newest pinned segment, so that one is searched as well.
	base := len(t.inputs)
	if base > 0 {
		last := t.inputs[base-1]
		base--
		segments = append([]bridgeSegment{{segment: BufferSegment{FilePath: last.staged}, pinned: true}}, segments...)
	}
	files := make([]bridgeMedia, 0, len(segments))
	for _, s := range segments {
		media, err := probeBridgeMedia(ctx, s.segment.FilePath, 0)
		if err != nil {
			return err
		}
		files = append(files, media)
	}
	file, packet, found := matchBridge(files, capture)
	if !found {
		return errEventBridge
	}
	// Starting on a segment's first frame makes the previous segment the last one.
	last := file
	if packet == 0 {
		last--
	}
	if last < 0 {
		if base == 0 && !(len(segments) > 0 && segments[0].pinned) {
			return nil // nothing was recorded before the capture
		}
		return errEventBridge
	}
	for _, s := range segments[:last+1] {
		if s.pinned {
			continue
		}
		if err := job.pinBridgeSegment(ctx, s); err != nil {
			return err
		}
	}
	job.join = newEventJoin(base+last, files[last], packet, capture)
	return nil
}

// useEventSegments leaves the capture out only when the segments cover the event.
// Otherwise the clip gets what there is, and the working files are kept.
func (bm *BufferManager) useEventSegments(ctx context.Context, job *bufferEvent) error {
	segments, covered := bm.waitForEventSegments(ctx, job.timing)
	for _, s := range segments {
		if err := job.pinBridgeSegment(ctx, s); err != nil {
			return err
		}
	}
	if !covered {
		return errEventNoVideo
	}
	job.join = &eventJoin{noCapture: true}
	return nil
}

// clipEnd is the end time in the clip's name. Segments used in place of the
// capture end at a keyframe, which can be well after the event.
func (job *bufferEvent) clipEnd() time.Time {
	end := job.event.StartTime.Add(time.Duration(job.event.Duration) * time.Second)
	if n := len(job.recovery.Inputs); n > 0 && job.join != nil && job.join.noCapture && job.recovery.Inputs[n-1].End.After(end) {
		return job.recovery.Inputs[n-1].End
	}
	return end
}

// pinBridgeSegment extends the pinned inputs, the manifest and the selection
// together, so later checks see one consistent list. The next checkpoint
// ("assembling") persists it.
func (job *bufferEvent) pinBridgeSegment(parent context.Context, s bridgeSegment) error {
	t := job.timing
	if len(job.preFiles) >= maxRecoveryInputs {
		return errEventBridge
	}
	ctx, cancel := context.WithTimeout(parent, recordingFinalizeGrace)
	defer cancel()
	lease, err := recordingMediaOwnership.acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.release()
	name := fmt.Sprintf("pre_%03d.mp4", len(job.preFiles))
	if err := pinOwnedJobInput(ctx, lease, job.inventory, s.segment.FilePath, name); err != nil {
		return err
	}
	if len(job.preFiles) == 0 {
		job.preStart, t.preStart = s.segment.StartTime, s.segment.StartTime
	}
	staged := filepath.Join(job.dir, name)
	entry := job.inventory.entries[name]
	job.preFiles = append(job.preFiles, staged)
	job.recovery.Inputs = append(job.recovery.Inputs, eventRecoveryInput{Name: name, Start: s.segment.StartTime.UTC(), End: s.segment.EndTime.UTC()})
	t.inputs = append(t.inputs, eventSelectedInputTiming{source: s.segment.FilePath, staged: staged, declaredStart: s.segment.StartTime, declaredEnd: s.segment.EndTime, file: entry.file, identity: entry.identity, segmentClock: s.clock.freeze(s.segment, entry.identity)})
	return nil
}
