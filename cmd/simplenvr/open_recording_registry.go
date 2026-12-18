package main

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"
)

// Issue 53, checkpoint 3. The open-recording registry records, for every camera, whether a continuous
// session is running, whether that session writes a file that can be read while it grows (the hybrid
// format), which file is open now, and a generation counter.
//
// The open file is addressed by an opaque id that the server holds, never by a client path. An id belongs to
// one open file: it is replaced whenever the muxer closes a segment and starts the next one, and dropped when
// the session ends. The first time an id is resolved it is bound to the newest file of the session's own name
// pattern that the muxer has not already closed, and it keeps that file for as long as it is current.
//
// The generation is one process-wide counter, so a value is never reused. It increases when a session starts,
// when a segment closes (the open file changes) and when the session ends. Between those events it is stable
// while the open file grows, which lets a timeline validator return 304 for a block that the page draws up to
// the current time itself.

var errOpenRecordingUnavailable = errors.New("no readable open recording for that id")

// openRecordingClosedMemory is how many closed file names are remembered per camera. A closed file is renamed
// away by the publication worker within moments, so a few names are enough.
const openRecordingClosedMemory = 8

type openRecordingState struct {
	CameraID   string
	Label      string
	Hybrid     bool
	Running    bool
	ID         string
	File       string
	Generation uint64
	// OpenedAt is when the registry saw the current open file begin: the session start, or the moment the
	// previous segment closed. It is the entry's start time on the timeline, which needs no file access.
	OpenedAt time.Time
}

type openRecordingRegistry struct {
	mu      sync.Mutex
	counter uint64
	cameras map[string]*openRecordingState
	byID    map[string]string
	closed  map[string][]string
}

func newOpenRecordingRegistry() *openRecordingRegistry {
	return &openRecordingRegistry{
		cameras: map[string]*openRecordingState{},
		byID:    map[string]string{},
		closed:  map[string][]string{},
	}
}

var openRecordings = newOpenRecordingRegistry()

func (r *openRecordingRegistry) bumpLocked(s *openRecordingState) {
	r.counter++
	s.Generation = r.counter
}

func (r *openRecordingRegistry) newIDLocked(s *openRecordingState) {
	s.ID = generateID("open", time.Now())
	s.File = ""
	s.OpenedAt = time.Now()
	r.byID[s.ID] = s.CameraID
}

func (r *openRecordingRegistry) dropIDLocked(s *openRecordingState) {
	if s.ID != "" {
		delete(r.byID, s.ID)
	}
	s.ID, s.File = "", ""
}

// begin records that a continuous session started for the camera. It replaces whatever an earlier session left.
func (r *openRecordingRegistry) begin(cameraID, label string, hybrid bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.cameras[cameraID]
	if s == nil {
		s = &openRecordingState{CameraID: cameraID}
		r.cameras[cameraID] = s
	}
	r.dropIDLocked(s)
	s.Label, s.Hybrid, s.Running = label, hybrid, true
	delete(r.closed, cameraID)
	r.newIDLocked(s)
	r.bumpLocked(s)
}

// rotate records that the muxer closed the named segment, so the open file is now a different one. A call for a
// session that is not the current one is ignored.
func (r *openRecordingRegistry) rotate(cameraID, label, closedName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.cameras[cameraID]
	if s == nil || !s.Running || s.Label != label {
		return
	}
	closed := append(r.closed[cameraID], closedName)
	if len(closed) > openRecordingClosedMemory {
		closed = closed[len(closed)-openRecordingClosedMemory:]
	}
	r.closed[cameraID] = closed
	r.dropIDLocked(s)
	r.newIDLocked(s)
	r.bumpLocked(s)
}

// end records that the session is over. A call for a session that is not the current one is ignored.
func (r *openRecordingRegistry) end(cameraID, label string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.cameras[cameraID]
	if s == nil || !s.Running || s.Label != label {
		return
	}
	r.dropIDLocked(s)
	s.Running = false
	delete(r.closed, cameraID)
	r.bumpLocked(s)
}

// current returns a copy of the camera's state.
func (r *openRecordingRegistry) current(cameraID string) (openRecordingState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.cameras[cameraID]
	if s == nil {
		return openRecordingState{}, false
	}
	return *s, true
}

// generationFor is 0 for a camera that has never had a session.
func (r *openRecordingRegistry) generationFor(cameraID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.cameras[cameraID]; s != nil {
		return s.Generation
	}
	return 0
}

func (r *openRecordingRegistry) lookupLocked(id string) (openRecordingState, bool) {
	cameraID, ok := r.byID[id]
	if !ok {
		return openRecordingState{}, false
	}
	s := r.cameras[cameraID]
	if s == nil || s.ID != id {
		return openRecordingState{}, false
	}
	return *s, true
}

// resolve returns the state and the base name of the open file that id names, found in cameraDir. It fails when
// the id is unknown or no longer current, when the session is not running, when the session does not write a
// file that can be read while it grows, and when the muxer has not created its next file yet. The registry lock
// is not held while the directory is read.
func (r *openRecordingRegistry) resolve(id, cameraDir string) (openRecordingState, string, error) {
	r.mu.Lock()
	state, ok := r.lookupLocked(id)
	exclude := map[string]bool{}
	for _, name := range r.closed[state.CameraID] {
		exclude[name] = true
	}
	r.mu.Unlock()
	if !ok || !state.Running || !state.Hybrid {
		return openRecordingState{}, "", errOpenRecordingUnavailable
	}
	if state.File != "" {
		return state, state.File, nil
	}
	name, err := newestOpenFile(cameraDir, state.Label, exclude)
	if err != nil {
		return openRecordingState{}, "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok = r.lookupLocked(id)
	if !ok {
		return openRecordingState{}, "", errOpenRecordingUnavailable
	}
	s := r.cameras[state.CameraID]
	if s.File == "" {
		s.File = name
	}
	state.File = s.File
	return state, s.File, nil
}

// newestOpenFile picks the file of the session's name pattern, <YYYYMMDD_HHMMSS>_<label>.mp4.tmp, with the
// latest stamp, skipping names in exclude. Anything else in the folder is ignored.
func newestOpenFile(dir, label string, exclude map[string]bool) (string, error) {
	suffix := "_" + label + ".mp4.tmp"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", errOpenRecordingUnavailable
	}
	best := ""
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || len(name) != 15+len(suffix) || !strings.HasSuffix(name, suffix) || exclude[name] {
			continue
		}
		if _, err := time.ParseInLocation(stampTimeLayout, name[:15], time.UTC); err != nil {
			continue
		}
		if name > best {
			best = name
		}
	}
	if best == "" {
		return "", errOpenRecordingUnavailable
	}
	return best, nil
}
