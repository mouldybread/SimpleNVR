package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// ---- a synthetic hybrid_fragmented file: ftyp, an empty moov, then one moof+mdat per fragment ----

const (
	orTimescale      = 90000
	orFragTicks      = 180000 // two seconds
	orMovieTimescale = 1000
	orMehdBytes      = 20
)

func orBox(typ string, parts ...[]byte) []byte {
	payload := bytes.Join(parts, nil)
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b, uint32(8+len(payload)))
	copy(b[4:], typ)
	return append(b, payload...)
}

func orU32(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

func orU64(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

func orHead() []byte {
	mdhd := make([]byte, 24)
	binary.BigEndian.PutUint32(mdhd[12:], orTimescale)
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], orMovieTimescale)
	moov := orBox("moov", orBox("mvhd", mvhd), orBox("trak", orBox("mdia", orBox("mdhd", mdhd))), orBox("mvex", orBox("trex", make([]byte, 24))))
	return append(orBox("ftyp", []byte("isom\x00\x00\x02\x00isomiso2")), moov...)
}

func orFragment(seq uint32, mdatBytes int) []byte {
	tfhd := orBox("tfhd", orU32(0x20020), orU32(1))
	tfdt := orBox("tfdt", []byte{1, 0, 0, 0}, orU64(uint64(seq-1)*orFragTicks))
	moof := orBox("moof", orBox("mfhd", orU32(0), orU32(seq)), orBox("traf", tfhd, tfdt))
	payload := make([]byte, mdatBytes)
	for i := range payload {
		payload[i] = byte(seq)
	}
	return append(moof, orBox("mdat", payload)...)
}

func orFile(fragments, mdatBytes int) []byte {
	b := orHead()
	for i := 1; i <= fragments; i++ {
		b = append(b, orFragment(uint32(i), mdatBytes)...)
	}
	return b
}

func orTopLevel(t *testing.T, b []byte) (types []string, offsets []int) {
	t.Helper()
	for pos := 0; pos < len(b); {
		if pos+8 > len(b) {
			t.Fatalf("truncated box header at %d", pos)
		}
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 || pos+sz > len(b) {
			t.Fatalf("bad box size %d at %d", sz, pos)
		}
		types = append(types, string(b[pos+4:pos+8]))
		offsets = append(offsets, pos)
		pos += sz
	}
	return types, offsets
}

// ---- the fixture: a camera, a running hybrid session and its open file ----

type orFixture struct {
	t        *testing.T
	n        *NVR
	root     string
	cameraID string
	label    string
	name     string
	path     string
	id       string
}

func newORFixture(t *testing.T, cameraID string, hybrid bool, file []byte) *orFixture {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, cameraID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	label := "Front_" + cameraID
	f := &orFixture{
		t: t, root: root, cameraID: cameraID, label: label,
		n:    &NVR{cameras: map[string]*Camera{cameraID: {ID: cameraID, Name: "Front", RecordDir: dir}}},
		name: "20260101_000000_" + label + ".mp4.tmp",
	}
	f.path = filepath.Join(dir, f.name)
	if err := os.WriteFile(f.path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	openRecordings.begin(cameraID, label, hybrid)
	t.Cleanup(func() {
		openRecordings.end(cameraID, label)
		dropOpenRecIndex(cameraID)
	})
	state, _ := openRecordings.current(cameraID)
	f.id = state.ID
	return f
}

func (f *orFixture) request(method, target string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://nvr.test"+target, nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	serveOpenRecordingAt(w, r, f.n, f.root)
	return w
}

func (f *orFixture) snapshotPath(query string) string {
	return openRecordingPrefix + f.id + "/snapshot.mp4" + query
}

func (f *orFixture) state() (openRecordingStateResponse, *httptest.ResponseRecorder) {
	f.t.Helper()
	w := f.request("GET", openRecordingPrefix+"state?camera_id="+f.cameraID, nil)
	var resp openRecordingStateResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			f.t.Fatal(err)
		}
	}
	return resp, w
}

func (f *orFixture) appendBytes(b []byte) {
	f.t.Helper()
	file, err := os.OpenFile(f.path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(b); err != nil {
		f.t.Fatal(err)
	}
}

func TestOpenRecordingStateDescribesTheOpenFile(t *testing.T) {
	file := orFile(3, 1000)
	f := newORFixture(t, "orstate", true, file)
	resp, w := f.state()
	if w.Code != http.StatusOK || !resp.Available || resp.ID != f.id || resp.Fragments != 3 {
		t.Fatalf("state: %d %+v", w.Code, resp)
	}
	current, _ := openRecordings.current(f.cameraID)
	if resp.Generation != current.Generation || resp.Generation == 0 {
		t.Fatalf("generation %d, registry %d", resp.Generation, current.Generation)
	}
	if resp.DurationMS != 6000 {
		t.Fatalf("duration %d ms, want 6000", resp.DurationMS)
	}
	if want := int64(len(file) + orMehdBytes + 40 + 12*3); resp.Bytes != want {
		t.Fatalf("snapshot bytes %d, want %d (file plus an mehd and a sidx for 3 fragments)", resp.Bytes, want)
	}
	if resp.StartedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("started at %q", resp.StartedAt)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", w.Header().Get("Cache-Control"))
	}
}

func TestOpenRecordingStateWithoutAReadableFile(t *testing.T) {
	plain := newORFixture(t, "orplain", false, orFile(2, 100))
	resp, w := plain.state()
	if w.Code != http.StatusOK || resp.Available || resp.ID != "" || resp.Generation == 0 {
		t.Fatalf("non-hybrid session: %d %+v", w.Code, resp)
	}

	noFragment := newORFixture(t, "orempty", true, orHead())
	resp, w = noFragment.state()
	if w.Code != http.StatusOK || resp.Available {
		t.Fatalf("no fragment yet: %d %+v", w.Code, resp)
	}
	if w := noFragment.request("GET", noFragment.snapshotPath(""), nil); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("snapshot before the first fragment: %d", w.Code)
	}

	if w := plain.request("GET", openRecordingPrefix+"state?camera_id=nobody", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown camera: %d", w.Code)
	}
	other := newORFixture(t, "orother", true, orFile(1, 100))
	other.n.cameras[other.cameraID].RecordDir = "/somewhere/else"
	if resp, w := other.state(); w.Code != http.StatusNotFound || resp.Available {
		t.Fatalf("camera with another directory: %d", w.Code)
	}
}

func TestOpenRecordingSnapshotInsertsAnIndexAndKeepsTheFragments(t *testing.T) {
	file := orFile(3, 1000)
	f := newORFixture(t, "orsnap", true, file)
	w := f.request("GET", f.snapshotPath(""), nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("X-Snapshot-Fragments") != "3" {
		t.Fatalf("snapshot: %d %v", w.Code, w.Header())
	}
	body := w.Body.Bytes()
	if want := len(file) + orMehdBytes + 76; len(body) != want {
		t.Fatalf("snapshot is %d bytes, want %d", len(body), want)
	}
	types, offsets := orTopLevel(t, body)
	want := []string{"ftyp", "moov", "sidx", "moof", "mdat", "moof", "mdat", "moof", "mdat"}
	if len(types) != len(want) {
		t.Fatalf("boxes %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("boxes %v, want %v", types, want)
		}
	}
	s := offsets[2]
	if body[s+8] != 1 || binary.BigEndian.Uint32(body[s+12:]) != 1 || binary.BigEndian.Uint32(body[s+16:]) != orTimescale ||
		binary.BigEndian.Uint64(body[s+20:]) != 0 || binary.BigEndian.Uint64(body[s+28:]) != 0 || binary.BigEndian.Uint16(body[s+38:]) != 3 {
		t.Fatalf("sidx header: % x", body[s:s+40])
	}
	after := s + 40 + 12*3
	sum := 0
	for i := 0; i < 3; i++ {
		ref := s + 40 + 12*i
		sum += int(binary.BigEndian.Uint32(body[ref:]) & 0x7fffffff)
		if binary.BigEndian.Uint32(body[ref+4:]) != orFragTicks {
			t.Fatalf("reference %d lasts %d ticks", i, binary.BigEndian.Uint32(body[ref+4:]))
		}
	}
	if sum != len(body)-after {
		t.Fatalf("references cover %d bytes, fragments are %d", sum, len(body)-after)
	}
	// The moov is the one of the file with the duration of the snapshot added; everything else is unchanged.
	moov := body[offsets[1]:offsets[2]]
	mehd := openRecBoxFind(moov[8:], "mvex", "mehd")
	if len(mehd) != orMehdBytes-8 || mehd[0] != 1 || binary.BigEndian.Uint64(mehd[4:]) != 6*orMovieTimescale {
		t.Fatalf("mehd: % x, want 6 seconds", mehd)
	}
	head := len(orHead())
	original := file[offsets[1]:head]
	for _, name := range []string{"mvhd", "trak"} {
		if !bytes.Equal(openRecBoxFind(moov[8:], name), openRecBoxFind(original[8:], name)) {
			t.Fatalf("the snapshot changed the %s box", name)
		}
	}
	if !bytes.Equal(openRecBoxFind(moov[8:], "mvex", "trex"), openRecBoxFind(original[8:], "mvex", "trex")) {
		t.Fatal("the snapshot changed the trex box")
	}
	if !bytes.Equal(body[:offsets[1]], file[:offsets[1]]) || !bytes.Equal(body[after:], file[head:]) {
		t.Fatal("the snapshot changed bytes of the file")
	}
	// A shorter snapshot of the same file states its own length.
	w = f.request("GET", f.snapshotPath("?frags=2"), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("shorter snapshot: %d", w.Code)
	}
	body = w.Body.Bytes()
	_, offsets = orTopLevel(t, body)
	if mehd = openRecBoxFind(body[offsets[1]+8:offsets[2]], "mvex", "mehd"); len(mehd) != orMehdBytes-8 || binary.BigEndian.Uint64(mehd[4:]) != 4*orMovieTimescale {
		t.Fatalf("mehd of two fragments: % x, want 4 seconds", mehd)
	}
}

func TestOpenRecordingMoovThatCannotCarryADuration(t *testing.T) {
	moov := orHead()
	_, offsets := orTopLevel(t, moov)
	moov = moov[offsets[1]:]
	good, err := openRecMoovWithDuration(moov, 90000)
	if err != nil {
		t.Fatal(err)
	}
	truncated := append([]byte(nil), moov...)
	binary.BigEndian.PutUint32(truncated[8:], uint32(len(moov)))
	for name, b := range map[string][]byte{"empty": nil, "truncated child": truncated, "short": moov[:len(moov)-1], "already has one": good} {
		if _, err := openRecMoovWithDuration(b, 90000); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestOpenRecordingSnapshotRangeAndCap(t *testing.T) {
	f := newORFixture(t, "orrange", true, orFile(3, 600*1024))
	full := f.request("GET", f.snapshotPath(""), nil)
	if full.Code != http.StatusOK {
		t.Fatalf("full snapshot: %d", full.Code)
	}
	total := full.Body.Len()
	if total <= openRecordingRangeCap {
		t.Fatalf("fixture too small to show the cap: %d", total)
	}

	w := f.request("GET", f.snapshotPath(""), map[string]string{"Range": "bytes=0-"})
	if w.Code != http.StatusPartialContent || w.Body.Len() != openRecordingRangeCap {
		t.Fatalf("open-ended range: %d, %d bytes, want 206 and %d", w.Code, w.Body.Len(), openRecordingRangeCap)
	}
	if want := "bytes 0-" + strconv.Itoa(openRecordingRangeCap-1) + "/" + strconv.Itoa(total); w.Header().Get("Content-Range") != want {
		t.Fatalf("Content-Range %q, want %q", w.Header().Get("Content-Range"), want)
	}
	if !bytes.Equal(w.Body.Bytes(), full.Body.Bytes()[:openRecordingRangeCap]) {
		t.Fatal("range bytes differ from the full snapshot")
	}

	w = f.request("GET", f.snapshotPath(""), map[string]string{"Range": "bytes=100-199"})
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), full.Body.Bytes()[100:200]) {
		t.Fatalf("small range: %d, %d bytes", w.Code, w.Body.Len())
	}

	w = f.request("HEAD", f.snapshotPath(""), nil)
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Length") != strconv.Itoa(total) {
		t.Fatalf("HEAD: %d, %d body bytes, Content-Length %q", w.Code, w.Body.Len(), w.Header().Get("Content-Length"))
	}
}

func TestOpenRecordingSnapshotFragmentCount(t *testing.T) {
	f := newORFixture(t, "orfrags", true, orFile(3, 500))
	two := f.request("GET", f.snapshotPath("?frags=2"), nil)
	if two.Code != http.StatusOK || two.Header().Get("X-Snapshot-Fragments") != "2" {
		t.Fatalf("frags=2: %d %v", two.Code, two.Header())
	}
	types, _ := orTopLevel(t, two.Body.Bytes())
	if len(types) != 7 {
		t.Fatalf("frags=2 has boxes %v", types)
	}
	for _, query := range []string{"?frags=0", "?frags=-1", "?frags=x"} {
		if w := f.request("GET", f.snapshotPath(query), nil); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", query, w.Code)
		}
	}
	if w := f.request("GET", f.snapshotPath("?frags=4"), nil); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("frags=4 of 3: %d", w.Code)
	}
}

func TestOpenRecordingGrowthIsPickedUpAndOldSnapshotsStayTheSame(t *testing.T) {
	f := newORFixture(t, "orgrow", true, orFile(2, 800))
	before := f.request("GET", f.snapshotPath("?frags=2"), nil)
	if resp, _ := f.state(); resp.Fragments != 2 {
		t.Fatalf("fragments %d, want 2", resp.Fragments)
	}
	generation, _ := f.state()

	third, fourth := orFragment(3, 800), orFragment(4, 800)
	f.appendBytes(third)
	f.appendBytes(fourth[:len(fourth)-300]) // the last fragment is only partly on disk
	resp, _ := f.state()
	if resp.Fragments != 3 {
		t.Fatalf("fragments %d with a partial fourth, want 3", resp.Fragments)
	}
	if resp.Generation != generation.Generation {
		t.Fatalf("generation moved from %d to %d while the same file grew", generation.Generation, resp.Generation)
	}
	f.appendBytes(fourth[len(fourth)-300:])
	if resp, _ = f.state(); resp.Fragments != 4 || resp.DurationMS != 8000 {
		t.Fatalf("after the fourth fragment: %+v", resp)
	}

	after := f.request("GET", f.snapshotPath("?frags=2"), nil)
	if after.Code != http.StatusOK || !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) {
		t.Fatal("a snapshot changed when the file grew")
	}
	latest := f.request("GET", f.snapshotPath(""), nil)
	if latest.Header().Get("X-Snapshot-Fragments") != "4" {
		t.Fatalf("latest snapshot has %q fragments", latest.Header().Get("X-Snapshot-Fragments"))
	}
}

func TestOpenRecordingRefusals(t *testing.T) {
	file := orFile(2, 400)
	f := newORFixture(t, "orrefuse", true, file)

	w := f.request("POST", f.snapshotPath(""), nil)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d Allow=%q", w.Code, w.Header().Get("Allow"))
	}
	for _, target := range []string{
		openRecordingPrefix + "id_unknown/snapshot.mp4",
		openRecordingPrefix + f.id + "/other.mp4",
		openRecordingPrefix + f.id,
		openRecordingPrefix + f.id + "/snapshot.mp4/extra",
		openRecordingPrefix,
	} {
		if w := f.request("GET", target, nil); w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d, want 404", target, w.Code)
		}
	}

	plain := newORFixture(t, "orrefuse2", false, file)
	if w := plain.request("GET", plain.snapshotPath(""), nil); w.Code != http.StatusNotFound {
		t.Fatalf("non-hybrid session: %d, want 404", w.Code)
	}

	// Once the muxer closes the file, its id stops working.
	stale := f.snapshotPath("")
	if w := f.request("GET", stale, nil); w.Code != http.StatusOK {
		t.Fatalf("before rotation: %d", w.Code)
	}
	openRecordings.rotate(f.cameraID, f.label, f.name)
	if w := f.request("GET", stale, nil); w.Code != http.StatusNotFound {
		t.Fatalf("after rotation: %d, want 404", w.Code)
	}
}

func TestOpenRecordingDoesNotFollowASymlinkInPlaceOfTheFile(t *testing.T) {
	f := newORFixture(t, "orlink", true, orFile(2, 400))
	if w := f.request("GET", f.snapshotPath(""), nil); w.Code != http.StatusOK {
		t.Fatalf("before the swap: %d", w.Code)
	}
	secret := bytes.Repeat([]byte("SECRET"), 1000)
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, append(orFile(2, 400), secret...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, f.path); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", f.snapshotPath(""), nil)
	if w.Code != http.StatusNotFound || bytes.Contains(w.Body.Bytes(), []byte("SECRET")) {
		t.Fatalf("a symlink was followed: %d", w.Code)
	}
}

func TestOpenRecordingConcurrencyLimit(t *testing.T) {
	f := newORFixture(t, "orlimit", true, orFile(1, 100))
	for i := 0; i < openRecordingMaxConcurrent; i++ {
		openRecordingSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < openRecordingMaxConcurrent; i++ {
			<-openRecordingSlots
		}
	}()
	w := f.request("GET", f.snapshotPath(""), nil)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d", w.Code)
	}
	if w := f.request("GET", f.snapshotPath("")+"/x", nil); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown path should not take a slot: %d", w.Code)
	}
}
