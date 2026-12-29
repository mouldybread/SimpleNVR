package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Issue 53, checkpoint 3. Snapshots of the open recording.
//
// While a hybrid_fragmented file is being written it is an ftyp and an empty moov followed by one moof+mdat
// pair per keyframe interval. A snapshot is that file up to the end of its K-th complete fragment, served as a
// finite MP4 with Range support, with a sidx box inserted between the moov and the first fragment. Without
// the sidx, Chrome probes every fragment header whenever a snapshot is opened (measured in the browser spike);
// with it the player seeks straight to the fragment it needs. The moov also gets the duration of the snapshot (an
// mehd box): Firefox does not read the sidx, and without the mehd it only knows the length of the part it has
// downloaded, which stops growing after a few minutes of footage. The same K always gives the same bytes, however
// much the file has grown since, so a page can keep requesting one snapshot while the file grows and switch to
// a longer one when it wants to.
//
// Range answers are capped at openRecordingRangeCap. The browser then asks for the next piece instead of
// reading ahead through the whole file, which the spike measured at about a third of the data.
//
// The file is opened from the server's own id with descriptor-relative, no-follow checks, never from a client
// path. The box walk is incremental: one index per camera remembers where it stopped, so a poll reads only what
// was appended since.

const (
	openRecordingRangeCap      = 1 << 20
	openRecordingMaxConcurrent = 16
	openRecordingMaxMoof       = 1 << 20
	openRecordingMaxMoov       = 1 << 20
	openRecordingMaxFragments  = 65535
)

var openRecordingSlots = make(chan struct{}, openRecordingMaxConcurrent)

func init() {
	http.HandleFunc(openRecordingPrefix, openRecordingHandler)
}

func openRecordingHandler(w http.ResponseWriter, r *http.Request) {
	serveOpenRecordingAt(w, r, nvr, "/recordings")
}

func (r *openRecordingRegistry) cameraOf(id string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.lookupLocked(id)
	return s.CameraID, ok
}

// ---- opening the file ----

// openOpenRecordingAt opens <root>/<cameraID>/<name> for reading. Every component is opened with O_NOFOLLOW
// relative to the one before, the file's type is checked on the descriptor that names it, and it is reopened
// through procfs so the bytes come from the inode that was checked.
func openOpenRecordingAt(root, cameraID, name string) (*os.File, error) {
	if !privateMediaComponent(cameraID) || !privateMediaComponent(name) || !strings.HasSuffix(name, ".mp4.tmp") {
		return nil, errOpenRecordingUnavailable
	}
	flags := unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	rootFD, err := unix.Open(root, flags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFD)
	cameraFD, err := unix.Openat(rootFD, cameraID, flags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(cameraFD)
	identityFD, err := unix.Openat(cameraFD, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(identityFD)
	var before unix.Stat_t
	if err := unix.Fstat(identityFD, &before); err != nil {
		return nil, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errors.New("open recording is not a regular file")
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", identityFD), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if after.Mode&unix.S_IFMT != unix.S_IFREG || before.Dev != after.Dev || before.Ino != after.Ino {
		unix.Close(fd)
		return nil, errors.New("open recording identity changed")
	}
	return os.NewFile(uintptr(fd), name), nil
}

// ---- boxes of a file that is still being written ----

type openRecBox struct {
	typ     string
	payload []byte
}

func openRecBoxChildren(b []byte) []openRecBox {
	var out []openRecBox
	for len(b) >= 8 {
		sz := int(binary.BigEndian.Uint32(b[0:4]))
		typ := string(b[4:8])
		hdr := 8
		if sz == 1 {
			if len(b) < 16 {
				break
			}
			sz = int(binary.BigEndian.Uint64(b[8:16]))
			hdr = 16
		}
		if sz < hdr || sz > len(b) {
			break
		}
		out = append(out, openRecBox{typ, b[hdr:sz]})
		b = b[sz:]
	}
	return out
}

func openRecBoxFind(b []byte, path ...string) []byte {
	for _, name := range path {
		var next []byte
		found := false
		for _, c := range openRecBoxChildren(b) {
			if c.typ == name {
				next, found = c.payload, true
				break
			}
		}
		if !found {
			return nil
		}
		b = next
	}
	return b
}

// openRecTimescales returns the movie's and the first track's timescale. moov is the whole box.
func openRecTimescales(moov []byte) (movie, track uint32, err error) {
	if len(moov) < 8 {
		return 0, 0, errors.New("short moov box")
	}
	read := func(b []byte) (uint32, error) {
		if len(b) < 24 {
			return 0, errors.New("no mvhd or mdhd box")
		}
		if b[0] == 1 {
			return binary.BigEndian.Uint32(b[20:24]), nil
		}
		return binary.BigEndian.Uint32(b[12:16]), nil
	}
	if movie, err = read(openRecBoxFind(moov[8:], "mvhd")); err != nil {
		return 0, 0, err
	}
	track, err = read(openRecBoxFind(moov[8:], "trak", "mdia", "mdhd"))
	return movie, track, err
}

// openRecMoovWithDuration returns a copy of the moov box whose mvex box starts with an mehd box that holds the
// duration, given in ticks of the track's timescale.
func openRecMoovWithDuration(moov []byte, ticks uint64) ([]byte, error) {
	movie, track, err := openRecTimescales(moov)
	if err != nil {
		return nil, err
	}
	if movie == 0 || track == 0 || binary.BigEndian.Uint32(moov) != uint32(len(moov)) {
		return nil, errors.New("unsupported moov box")
	}
	mehd := make([]byte, 20)
	binary.BigEndian.PutUint32(mehd, uint32(len(mehd)))
	copy(mehd[4:], "mehd")
	mehd[8] = 1
	binary.BigEndian.PutUint64(mehd[12:], ticks/uint64(track)*uint64(movie)+ticks%uint64(track)*uint64(movie)/uint64(track))
	out := append(make([]byte, 0, len(moov)+len(mehd)), moov[:8]...)
	found := false
	for at := 8; at < len(moov); {
		if len(moov)-at < 8 {
			return nil, errors.New("malformed moov box")
		}
		size := int(binary.BigEndian.Uint32(moov[at:]))
		if size < 8 || size > len(moov)-at {
			return nil, errors.New("malformed moov box")
		}
		box := moov[at : at+size]
		at += size
		if string(box[4:8]) != "mvex" {
			out = append(out, box...)
			continue
		}
		if found || openRecBoxFind(box[8:], "mehd") != nil {
			return nil, errors.New("unexpected mvex or mehd box")
		}
		found = true
		start := len(out)
		out = append(append(append(out, box[:8]...), mehd...), box[8:]...)
		binary.BigEndian.PutUint32(out[start:], uint32(size+len(mehd)))
	}
	if !found {
		return nil, errors.New("no mvex box")
	}
	binary.BigEndian.PutUint32(out, uint32(len(out)))
	return out, nil
}

// readOpenRecMoof returns the decode time of the first sample of the fragment and its track id.
func readOpenRecMoof(f *os.File, at, size int64) (uint64, uint32, error) {
	b := make([]byte, size)
	if _, err := f.ReadAt(b, at); err != nil {
		return 0, 0, err
	}
	traf := openRecBoxFind(b[8:], "traf")
	tfdt := openRecBoxFind(traf, "tfdt")
	if len(tfdt) < 8 {
		return 0, 0, errors.New("no tfdt box")
	}
	var decode uint64
	if tfdt[0] == 1 {
		if len(tfdt) < 12 {
			return 0, 0, errors.New("short tfdt box")
		}
		decode = binary.BigEndian.Uint64(tfdt[4:12])
	} else {
		decode = uint64(binary.BigEndian.Uint32(tfdt[4:8]))
	}
	tfhd := openRecBoxFind(traf, "tfhd")
	if len(tfhd) < 8 {
		return 0, 0, errors.New("no tfhd box")
	}
	return decode, binary.BigEndian.Uint32(tfhd[4:8]), nil
}

// openRecordingIndex is the walk of one open file. It is advanced under mu and read through views, so a view
// is a stable copy while the file keeps growing.
type openRecordingIndex struct {
	mu          sync.Mutex
	name        string
	dev, ino    uint64
	pos         int64
	pending     bool
	pendingAt   int64
	pendingSize int64
	head        int64
	moovStart   int64
	moovEnd     int64
	moofs, ends []int64
	times       []uint64
	track       uint32
	timescale   uint32
	moov        []byte
}

type openRecordingView struct {
	head             int64
	moofs, ends      []int64
	times            []uint64
	track, timescale uint32
	moovStart        int64
	moov             []byte // never changed once it has been read
}

// advance walks the top-level boxes from where the last call stopped. A box that is not completely on disk
// yet stops the walk, so every recorded offset is box aligned.
func (idx *openRecordingIndex) advance(f *os.File, size int64) error {
	buf := make([]byte, 16)
	for idx.pos+8 <= size {
		n, _ := f.ReadAt(buf, idx.pos)
		if n < 8 {
			break
		}
		sz := int64(binary.BigEndian.Uint32(buf[0:4]))
		typ := string(buf[4:8])
		hdr := int64(8)
		if sz == 1 {
			if n < 16 {
				break
			}
			sz = int64(binary.BigEndian.Uint64(buf[8:16]))
			hdr = 16
		} else if sz == 0 {
			break
		}
		if sz < hdr || idx.pos+sz > size {
			break
		}
		switch typ {
		case "moof":
			if hdr != 8 || sz > openRecordingMaxMoof {
				return errors.New("unsupported moof box")
			}
			idx.pending, idx.pendingAt, idx.pendingSize = true, idx.pos, sz
		case "mdat":
			if idx.pending {
				decode, track, err := readOpenRecMoof(f, idx.pendingAt, idx.pendingSize)
				if err != nil {
					return err
				}
				idx.moofs = append(idx.moofs, idx.pendingAt)
				idx.ends = append(idx.ends, idx.pos+sz)
				idx.times = append(idx.times, decode)
				if idx.track == 0 {
					idx.track = track
				}
				idx.pending = false
			}
		default:
			if !idx.pending && len(idx.ends) == 0 {
				idx.head = idx.pos + sz
				if typ == "moov" {
					idx.moovStart, idx.moovEnd = idx.pos, idx.pos+sz
				}
			}
		}
		idx.pos += sz
	}
	if idx.timescale == 0 && idx.moovEnd > idx.moovStart {
		if idx.moovEnd-idx.moovStart > openRecordingMaxMoov {
			return errors.New("unsupported moov box")
		}
		moov := make([]byte, idx.moovEnd-idx.moovStart)
		if _, err := f.ReadAt(moov, idx.moovStart); err == nil {
			if _, scale, err := openRecTimescales(moov); err == nil {
				idx.timescale, idx.moov = scale, moov
			}
		}
	}
	return nil
}

func (idx *openRecordingIndex) refresh(f *os.File, size int64) (openRecordingView, error) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if err := idx.advance(f, size); err != nil {
		return openRecordingView{}, err
	}
	return openRecordingView{
		head:      idx.head,
		moofs:     append([]int64(nil), idx.moofs...),
		ends:      append([]int64(nil), idx.ends...),
		times:     append([]uint64(nil), idx.times...),
		track:     idx.track,
		timescale: idx.timescale,
		moovStart: idx.moovStart,
		moov:      idx.moov,
	}, nil
}

var openRecIndexes = struct {
	sync.Mutex
	m map[string]*openRecordingIndex
}{m: map[string]*openRecordingIndex{}}

// openRecIndexFor keeps one index per camera. A different file name or inode replaces it.
func openRecIndexFor(cameraID, name string, st *unix.Stat_t) *openRecordingIndex {
	openRecIndexes.Lock()
	defer openRecIndexes.Unlock()
	idx := openRecIndexes.m[cameraID]
	if idx == nil || idx.name != name || idx.dev != uint64(st.Dev) || idx.ino != uint64(st.Ino) {
		idx = &openRecordingIndex{name: name, dev: uint64(st.Dev), ino: uint64(st.Ino)}
		openRecIndexes.m[cameraID] = idx
	}
	return idx
}

func dropOpenRecIndex(cameraID string) {
	openRecIndexes.Lock()
	delete(openRecIndexes.m, cameraID)
	openRecIndexes.Unlock()
}

// buildOpenRecSidx makes a version 1 sidx box whose first reference starts right after the box itself, so it
// is inserted between the last box before the first fragment and the first moof. Every fragment starts with a
// keyframe. It also returns the total duration in timescale ticks.
func buildOpenRecSidx(track, timescale uint32, times []uint64, sizes []int64) ([]byte, uint64, error) {
	n := len(times)
	if n == 0 || n > openRecordingMaxFragments || len(sizes) != n || timescale == 0 {
		return nil, 0, errors.New("cannot index these fragments")
	}
	b := make([]byte, 40+12*n)
	binary.BigEndian.PutUint32(b[0:], uint32(len(b)))
	copy(b[4:], "sidx")
	b[8] = 1
	binary.BigEndian.PutUint32(b[12:], track)
	binary.BigEndian.PutUint32(b[16:], timescale)
	binary.BigEndian.PutUint64(b[20:], times[0])
	binary.BigEndian.PutUint64(b[28:], 0)
	binary.BigEndian.PutUint16(b[38:], uint16(n))
	var total uint64
	for i := 0; i < n; i++ {
		o := 40 + 12*i
		var dur uint64
		switch {
		case i+1 < n:
			dur = times[i+1] - times[i]
		case i > 0:
			dur = times[i] - times[i-1]
		default:
			dur = 2 * uint64(timescale)
		}
		if sizes[i] <= 0 || sizes[i] >= 1<<31 || dur >= 1<<32 {
			return nil, 0, errors.New("fragment too large to index")
		}
		binary.BigEndian.PutUint32(b[o:], uint32(sizes[i]))
		binary.BigEndian.PutUint32(b[o+4:], uint32(dur))
		binary.BigEndian.PutUint32(b[o+8:], 0x90000000)
		total += dur
	}
	return b, total, nil
}

// snapshot returns the first k fragments as one finite MP4 and its duration in timescale ticks.
func (view openRecordingView) snapshot(f io.ReaderAt, k int) (*openRecVirtualFile, uint64, error) {
	sizes := make([]int64, k)
	for i := range sizes {
		sizes[i] = view.ends[i] - view.moofs[i]
	}
	sidx, ticks, err := buildOpenRecSidx(view.track, view.timescale, view.times[:k], sizes)
	if err != nil {
		return nil, 0, err
	}
	moov, err := openRecMoovWithDuration(view.moov, ticks)
	if err != nil {
		return nil, 0, err
	}
	after := view.moovStart + int64(len(view.moov))
	file := &openRecVirtualFile{segs: []openRecSegment{
		{f, 0, view.moovStart},
		{bytes.NewReader(moov), 0, int64(len(moov))},
		{f, after, view.head - after},
		{bytes.NewReader(sidx), 0, int64(len(sidx))},
		{f, view.head, view.ends[k-1] - view.head},
	}}
	for _, segment := range file.segs {
		file.size += segment.n
	}
	return file, ticks, nil
}

// ---- a file made of several byte ranges, served with Range support by http.ServeContent ----

type openRecSegment struct {
	r   io.ReaderAt
	off int64
	n   int64
}

type openRecVirtualFile struct {
	segs []openRecSegment
	size int64
	pos  int64
}

func (v *openRecVirtualFile) ReadAt(p []byte, at int64) (int, error) {
	total := 0
	for _, s := range v.segs {
		if at >= s.n {
			at -= s.n
			continue
		}
		want := int64(len(p) - total)
		if avail := s.n - at; want > avail {
			want = avail
		}
		n, err := s.r.ReadAt(p[total:total+int(want)], s.off+at)
		total += n
		if int64(n) < want {
			if err == nil || err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return total, err
		}
		at = 0
		if total == len(p) {
			return total, nil
		}
	}
	if total < len(p) {
		return total, io.EOF
	}
	return total, nil
}

func (v *openRecVirtualFile) Read(p []byte) (int, error) {
	if v.pos >= v.size {
		return 0, io.EOF
	}
	n, err := v.ReadAt(p, v.pos)
	v.pos += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

func (v *openRecVirtualFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += v.pos
	case io.SeekEnd:
		off += v.size
	default:
		return 0, errors.New("bad whence")
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	v.pos = off
	return off, nil
}

// capOpenRecRange rewrites a single byte range so that it is at most limit bytes long. Suffix ranges, several
// ranges, malformed ranges and ranges that start past the end are left alone.
func capOpenRecRange(r *http.Request, size, limit int64) {
	if limit <= 0 {
		return
	}
	h := r.Header.Get("Range")
	if !strings.HasPrefix(h, "bytes=") || strings.Contains(h, ",") {
		return
	}
	spec := strings.TrimPrefix(h, "bytes=")
	dash := strings.Index(spec, "-")
	if dash <= 0 {
		return
	}
	start, err := strconv.ParseInt(spec[:dash], 10, 64)
	if err != nil || start >= size {
		return
	}
	end := size - 1
	if rest := spec[dash+1:]; rest != "" {
		e, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return
		}
		if e < end {
			end = e
		}
	}
	if end-start+1 > limit {
		end = start + limit - 1
	}
	r.Header.Set("Range", "bytes="+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10))
}

// ---- handlers ----

type openRecordingStateResponse struct {
	Available  bool   `json:"available"`
	ID         string `json:"id,omitempty"`
	Generation uint64 `json:"generation"`
	Fragments  int    `json:"fragments,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Bytes      int64  `json:"snapshot_bytes,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
}

func openRecordingCamera(n *NVR, root, cameraID string) (string, bool) {
	if !privateMediaComponent(cameraID) {
		return "", false
	}
	dir := filepath.Join(root, cameraID)
	n.mu.RLock()
	cam := n.cameras[cameraID]
	ok := cam != nil && cam.ID == cameraID && cam.RecordDir == dir
	n.mu.RUnlock()
	return dir, ok
}

// loadOpenRecording resolves the id, opens its file and brings the camera's index up to date. The caller
// closes the file.
func loadOpenRecording(n *NVR, root, id string) (*os.File, openRecordingState, openRecordingView, error) {
	cameraID, ok := openRecordings.cameraOf(id)
	if !ok {
		return nil, openRecordingState{}, openRecordingView{}, errOpenRecordingUnavailable
	}
	dir, ok := openRecordingCamera(n, root, cameraID)
	if !ok {
		return nil, openRecordingState{}, openRecordingView{}, errOpenRecordingUnavailable
	}
	state, name, err := openRecordings.resolve(id, dir)
	if err != nil {
		return nil, openRecordingState{}, openRecordingView{}, err
	}
	f, err := openOpenRecordingAt(root, cameraID, name)
	if err != nil {
		return nil, openRecordingState{}, openRecordingView{}, errOpenRecordingUnavailable
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		f.Close()
		return nil, openRecordingState{}, openRecordingView{}, errOpenRecordingUnavailable
	}
	view, err := openRecIndexFor(cameraID, name, &st).refresh(f, st.Size)
	if err != nil {
		f.Close()
		return nil, openRecordingState{}, openRecordingView{}, err
	}
	return f, state, view, nil
}

func openRecordingWriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func serveOpenRecordingAt(w http.ResponseWriter, r *http.Request, n *NVR, root string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(r.URL.Path, openRecordingPrefix) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, openRecordingPrefix)
	parts := strings.Split(rest, "/")
	var serve func()
	switch {
	case rest == "state":
		serve = func() { serveOpenRecordingState(w, r, n, root) }
	case len(parts) == 2 && parts[1] == "snapshot.mp4" && privateMediaComponent(parts[0]):
		serve = func() { serveOpenRecordingSnapshot(w, r, n, root, parts[0]) }
	default:
		http.NotFound(w, r)
		return
	}
	select {
	case openRecordingSlots <- struct{}{}:
		defer func() { <-openRecordingSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Too many requests for open recordings", http.StatusServiceUnavailable)
		return
	}
	serve()
}

func serveOpenRecordingState(w http.ResponseWriter, r *http.Request, n *NVR, root string) {
	cameraID := r.URL.Query().Get("camera_id")
	if _, ok := openRecordingCamera(n, root, cameraID); !ok {
		http.NotFound(w, r)
		return
	}
	resp := openRecordingStateResponse{}
	state, known := openRecordings.current(cameraID)
	resp.Generation = state.Generation
	if !known || !state.Running {
		dropOpenRecIndex(cameraID)
	}
	if known && state.Running && state.Hybrid {
		if f, current, view, err := loadOpenRecording(n, root, state.ID); err == nil {
			f.Close()
			if k := len(view.ends); k > 0 && view.timescale != 0 {
				if file, ticks, err := view.snapshot(nil, k); err == nil {
					resp.Available = true
					resp.ID = current.ID
					resp.Fragments = k
					resp.DurationMS = int64(ticks * 1000 / uint64(view.timescale))
					resp.Bytes = file.size
					if started, err := time.ParseInLocation(stampTimeLayout, current.File[:15], time.UTC); err == nil {
						resp.StartedAt = started.Format(time.RFC3339)
					}
				}
			}
		}
	}
	openRecordingWriteJSON(w, resp)
}

func serveOpenRecordingSnapshot(w http.ResponseWriter, r *http.Request, n *NVR, root, id string) {
	f, _, view, err := loadOpenRecording(n, root, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	k := len(view.ends)
	if k == 0 || view.timescale == 0 || view.head == 0 {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "No complete fragment yet", http.StatusServiceUnavailable)
		return
	}
	if q := r.URL.Query().Get("frags"); q != "" {
		want, err := strconv.Atoi(q)
		if err != nil || want < 1 {
			http.Error(w, "Invalid fragment count", http.StatusBadRequest)
			return
		}
		if want > k {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "That many fragments are not available yet", http.StatusServiceUnavailable)
			return
		}
		k = want
	}
	file, _, err := view.snapshot(f, k)
	if err != nil {
		http.Error(w, "Unable to index the open recording", http.StatusInternalServerError)
		return
	}
	capOpenRecRange(r, file.size, openRecordingRangeCap)
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("X-Snapshot-Fragments", strconv.Itoa(k))
	w.Header().Set("X-Snapshot-Length", strconv.FormatInt(file.size, 10))
	http.ServeContent(w, r, "snapshot.mp4", time.Time{}, file)
}
