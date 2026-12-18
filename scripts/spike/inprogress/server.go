//go:build ignore

// Throwaway spike for issue 53, checkpoint 3 (third version). Not part of the product.
//
// It records a synthetic camera with FFmpeg into one growing hybrid_fragmented MP4 and serves box-aligned
// snapshots of it: /snap.mp4?frags=K is the file up to the end of its K-th complete fragment, as a finite file
// with Range support. The query selects an index form and an optional cap on the length of a Range response:
//
//   idx=none  the bytes of the file, unchanged
//   idx=mfra  the same bytes plus a synthesised mfra box (tfra and mfro) appended
//   idx=sidx  a synthesised sidx box inserted between moov and the first fragment
//   cap=N     answer any Range request with at most N bytes (0 or absent: no cap); the request log keeps
//             the Range header as the browser sent it
//
// Run it with: go run server.go -addr :8099 -dir /tmp/spike -seconds 1800 -preroll 570 -size 1920x1080 -bitrate 8M
// FFmpeg 7.1 or newer must be on PATH. With -preroll the first N seconds of media are produced as fast as the
// encoder allows and the rest in real time.
package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var page []byte

type requestRecord struct {
	AtMS   int64  `json:"at_ms"`
	DoneMS int64  `json:"done_ms"`
	Path   string `json:"path"`
	Query  string `json:"query"`
	Range  string `json:"range"`
	Status int    `json:"status"`
	Bytes  int64  `json:"bytes"`
}

var (
	startedAt  time.Time
	mu         sync.Mutex
	requests   []requestRecord
	ffmpegDone bool
	ffmpegErr  string
)

func begin(r *http.Request) int {
	mu.Lock()
	defer mu.Unlock()
	if len(requests) >= 200000 {
		return -1
	}
	requests = append(requests, requestRecord{AtMS: time.Since(startedAt).Milliseconds(), Path: r.URL.Path, Query: r.URL.RawQuery, Range: r.Header.Get(`Range`)})
	return len(requests) - 1
}

type countWriter struct {
	http.ResponseWriter
	n      int64
	status int
}

func (c *countWriter) WriteHeader(s int) {
	c.status = s
	c.ResponseWriter.WriteHeader(s)
}

func (c *countWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

func finish(i int, c *countWriter) {
	if i < 0 {
		return
	}
	mu.Lock()
	requests[i].DoneMS = time.Since(startedAt).Milliseconds()
	requests[i].Status = c.status
	requests[i].Bytes = c.n
	mu.Unlock()
}

// capRange rewrites a single byte range so that it is at most limit bytes long. Suffix ranges, several ranges,
// malformed ranges and ranges that start past the end are left alone.
func capRange(r *http.Request, size, limit int64) {
	if limit <= 0 {
		return
	}
	h := r.Header.Get(`Range`)
	if !strings.HasPrefix(h, `bytes=`) || strings.Contains(h, `,`) {
		return
	}
	spec := strings.TrimPrefix(h, `bytes=`)
	dash := strings.Index(spec, `-`)
	if dash <= 0 {
		return
	}
	start, err := strconv.ParseInt(spec[:dash], 10, 64)
	if err != nil || start >= size {
		return
	}
	end := size - 1
	if rest := spec[dash+1:]; rest != `` {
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
	r.Header.Set(`Range`, `bytes=`+strconv.FormatInt(start, 10)+`-`+strconv.FormatInt(end, 10))
}

// ---- top-level boxes of a file that is still being written ----

type layout struct {
	head      int64 // end of the boxes before the first fragment
	moovStart int64
	moovEnd   int64
	moofs     []int64 // start of every complete moof+mdat pair
	ends      []int64 // end of every complete moof+mdat pair
}

// scanFile walks the top-level boxes. A box that is not fully on disk yet stops the walk, so every returned
// offset is box aligned.
func scanFile(f *os.File) layout {
	var l layout
	st, err := f.Stat()
	if err != nil {
		return l
	}
	size := st.Size()
	buf := make([]byte, 16)
	var pos, pendingAt int64
	pending := false
	for pos+8 <= size {
		n, _ := f.ReadAt(buf, pos)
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
		if sz < hdr || pos+sz > size {
			break
		}
		switch typ {
		case `moof`:
			pending = true
			pendingAt = pos
		case `mdat`:
			if pending {
				l.moofs = append(l.moofs, pendingAt)
				l.ends = append(l.ends, pos+sz)
				pending = false
			}
		default:
			if !pending && len(l.ends) == 0 {
				l.head = pos + sz
				if typ == `moov` {
					l.moovStart = pos
					l.moovEnd = pos + sz
				}
			}
		}
		pos += sz
	}
	return l
}

type box struct {
	typ     string
	payload []byte
}

func children(b []byte) []box {
	var out []box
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
		out = append(out, box{typ, b[hdr:sz]})
		b = b[sz:]
	}
	return out
}

func find(b []byte, path ...string) []byte {
	for _, name := range path {
		var next []byte
		found := false
		for _, c := range children(b) {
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

func trackTimescale(f *os.File, l layout) (uint32, error) {
	b := make([]byte, l.moovEnd-l.moovStart)
	if _, err := f.ReadAt(b, l.moovStart); err != nil {
		return 0, err
	}
	mdhd := find(b[8:], `trak`, `mdia`, `mdhd`)
	if len(mdhd) < 24 {
		return 0, errors.New(`no mdhd`)
	}
	if mdhd[0] == 1 {
		return binary.BigEndian.Uint32(mdhd[20:24]), nil
	}
	return binary.BigEndian.Uint32(mdhd[12:16]), nil
}

// fragmentTimes returns the track id and the decode time of the first sample of each of the first k fragments.
func fragmentTimes(f *os.File, l layout, k int) (uint32, []uint64, error) {
	times := make([]uint64, k)
	var track uint32
	hdr := make([]byte, 8)
	for i := 0; i < k; i++ {
		if _, err := f.ReadAt(hdr, l.moofs[i]); err != nil {
			return 0, nil, err
		}
		sz := int64(binary.BigEndian.Uint32(hdr[0:4]))
		if sz < 8 || sz > 1<<20 {
			return 0, nil, errors.New(`odd moof size`)
		}
		b := make([]byte, sz)
		if _, err := f.ReadAt(b, l.moofs[i]); err != nil {
			return 0, nil, err
		}
		traf := find(b[8:], `traf`)
		tfdt := find(traf, `tfdt`)
		if len(tfdt) < 8 {
			return 0, nil, errors.New(`no tfdt`)
		}
		if tfdt[0] == 1 {
			if len(tfdt) < 12 {
				return 0, nil, errors.New(`short tfdt`)
			}
			times[i] = binary.BigEndian.Uint64(tfdt[4:12])
		} else {
			times[i] = uint64(binary.BigEndian.Uint32(tfdt[4:8]))
		}
		if i == 0 {
			tfhd := find(traf, `tfhd`)
			if len(tfhd) < 8 {
				return 0, nil, errors.New(`no tfhd`)
			}
			track = binary.BigEndian.Uint32(tfhd[4:8])
		}
	}
	return track, times, nil
}

// buildSidx makes a version 1 sidx box whose first reference starts right after the box itself, so it is
// inserted between the last pre-fragment box and the first moof. Every fragment starts with a keyframe.
func buildSidx(track, timescale uint32, times []uint64, sizes []int64) []byte {
	n := len(times)
	b := make([]byte, 40+12*n)
	binary.BigEndian.PutUint32(b[0:], uint32(len(b)))
	copy(b[4:], `sidx`)
	b[8] = 1
	binary.BigEndian.PutUint32(b[12:], track)
	binary.BigEndian.PutUint32(b[16:], timescale)
	binary.BigEndian.PutUint64(b[20:], times[0])
	binary.BigEndian.PutUint64(b[28:], 0)
	binary.BigEndian.PutUint16(b[38:], uint16(n))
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
		binary.BigEndian.PutUint32(b[o:], uint32(sizes[i]))
		binary.BigEndian.PutUint32(b[o+4:], uint32(dur))
		binary.BigEndian.PutUint32(b[o+8:], 0x90000000)
	}
	return b
}

// buildMfra makes an mfra box (one tfra with one entry per fragment, then mfro) to be appended at the end.
func buildMfra(track uint32, times []uint64, offsets []int64) []byte {
	n := len(times)
	tfra := make([]byte, 24+19*n)
	binary.BigEndian.PutUint32(tfra[0:], uint32(len(tfra)))
	copy(tfra[4:], `tfra`)
	tfra[8] = 1
	binary.BigEndian.PutUint32(tfra[12:], track)
	binary.BigEndian.PutUint32(tfra[20:], uint32(n))
	for i := 0; i < n; i++ {
		o := 24 + 19*i
		binary.BigEndian.PutUint64(tfra[o:], times[i])
		binary.BigEndian.PutUint64(tfra[o+8:], uint64(offsets[i]))
		tfra[o+16], tfra[o+17], tfra[o+18] = 1, 1, 1
	}
	total := 8 + len(tfra) + 16
	out := make([]byte, 8, total)
	binary.BigEndian.PutUint32(out[0:], uint32(total))
	copy(out[4:], `mfra`)
	out = append(out, tfra...)
	mfro := make([]byte, 16)
	binary.BigEndian.PutUint32(mfro[0:], 16)
	copy(mfro[4:], `mfro`)
	binary.BigEndian.PutUint32(mfro[12:], uint32(total))
	return append(out, mfro...)
}

// ---- a file made of several byte ranges, served with Range support by http.ServeContent ----

type segment struct {
	r   io.ReaderAt
	off int64
	n   int64
}

type virtualFile struct {
	segs []segment
	size int64
	pos  int64
}

func (v *virtualFile) ReadAt(p []byte, at int64) (int, error) {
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

func (v *virtualFile) Read(p []byte) (int, error) {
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

func (v *virtualFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += v.pos
	case io.SeekEnd:
		off += v.size
	default:
		return 0, errors.New(`bad whence`)
	}
	if off < 0 {
		return 0, errors.New(`negative position`)
	}
	v.pos = off
	return off, nil
}

// ---- handlers ----

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set(`Content-Type`, `application/json`)
	w.Header().Set(`Cache-Control`, `no-store`)
	json.NewEncoder(w).Encode(v)
}

func snapshot(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := begin(r)
		cw := &countWriter{ResponseWriter: w}
		defer func() { finish(id, cw) }()
		f, err := os.Open(path)
		if err != nil {
			http.Error(cw, `not ready`, http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		l := scanFile(f)
		if len(l.ends) == 0 {
			http.Error(cw, `no complete fragment yet`, http.StatusServiceUnavailable)
			return
		}
		k := len(l.ends)
		if q := r.URL.Query().Get(`frags`); q != `` {
			n, err := strconv.Atoi(q)
			if err != nil || n < 1 || n > len(l.ends) {
				http.Error(cw, `that many fragments are not available`, http.StatusServiceUnavailable)
				return
			}
			k = n
		}
		end := l.ends[k-1]
		kind := r.URL.Query().Get(`idx`)
		segs := []segment{{f, 0, end}}
		size := end
		if kind == `mfra` || kind == `sidx` {
			scale, err1 := trackTimescale(f, l)
			track, times, err2 := fragmentTimes(f, l, k)
			if err1 != nil || err2 != nil {
				http.Error(cw, `index build failed`, http.StatusInternalServerError)
				return
			}
			if kind == `mfra` {
				m := buildMfra(track, times, l.moofs[:k])
				segs = append(segs, segment{bytes.NewReader(m), 0, int64(len(m))})
				size += int64(len(m))
			} else {
				sizes := make([]int64, k)
				for i := range sizes {
					sizes[i] = l.ends[i] - l.moofs[i]
				}
				s := buildSidx(track, scale, times, sizes)
				segs = []segment{{f, 0, l.head}, {bytes.NewReader(s), 0, int64(len(s))}, {f, l.head, end - l.head}}
				size += int64(len(s))
			}
		}
		limit, _ := strconv.ParseInt(r.URL.Query().Get(`cap`), 10, 64)
		capRange(r, size, limit)
		cw.Header().Set(`Cache-Control`, `no-store`)
		cw.Header().Set(`Content-Type`, `video/mp4`)
		cw.Header().Set(`X-Snapshot-Fragments`, strconv.Itoa(k))
		cw.Header().Set(`X-Snapshot-Length`, strconv.FormatInt(size, 10))
		http.ServeContent(cw, r, `snapshot.mp4`, time.Time{}, &virtualFile{segs: segs, size: size})
	}
}

func finalFile(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := begin(r)
		cw := &countWriter{ResponseWriter: w}
		defer func() { finish(id, cw) }()
		f, err := os.Open(path)
		if err != nil {
			http.Error(cw, `not ready`, http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		cw.Header().Set(`Cache-Control`, `no-store`)
		cw.Header().Set(`Content-Type`, `video/mp4`)
		http.ServeContent(cw, r, `final.mp4`, time.Time{}, f)
	}
}

func state(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{`elapsed`: time.Since(startedAt).Seconds(), `fragments`: 0, `snapshot_bytes`: int64(0), `file_bytes`: int64(0)}
		if f, err := os.Open(path); err == nil {
			if st, err := f.Stat(); err == nil {
				out[`file_bytes`] = st.Size()
			}
			l := scanFile(f)
			out[`fragments`] = len(l.ends)
			if len(l.ends) > 0 {
				out[`snapshot_bytes`] = l.ends[len(l.ends)-1]
			}
			f.Close()
		}
		mu.Lock()
		out[`done`] = ffmpegDone
		out[`ffmpeg_error`] = ffmpegErr
		mu.Unlock()
		writeJSON(w, out)
	}
}

func main() {
	addr := flag.String(`addr`, `:8099`, `listen address`)
	dir := flag.String(`dir`, `/tmp/spike`, `directory for the growing file`)
	seconds := flag.Int(`seconds`, 200, `how long FFmpeg records`)
	preroll := flag.Int(`preroll`, 0, `seconds of media to produce as fast as possible before real time starts`)
	size := flag.String(`size`, `1280x720`, `frame size`)
	bitrate := flag.String(`bitrate`, `3M`, `video bitrate`)
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		log.Fatal(err)
	}
	out := filepath.Join(*dir, `open.mp4`)
	os.Remove(out)

	args := []string{`-hide_banner`, `-loglevel`, `error`, `-y`, `-readrate`, `1`}
	if *preroll > 0 {
		args = append(args, `-readrate_initial_burst`, strconv.Itoa(*preroll))
	}
	args = append(args, `-f`, `lavfi`, `-i`, `testsrc2=size=`+*size+`:rate=25`, `-t`, strconv.Itoa(*seconds))
	args = append(args, strings.Fields(`-c:v libx264 -preset ultrafast -tune zerolatency -b:v `+*bitrate+` -g 50 -keyint_min 50 -sc_threshold 0 -pix_fmt yuv420p -f mp4 -movflags +frag_keyframe+empty_moov+default_base_moof+hybrid_fragmented`)...)
	args = append(args, out)
	cmd := exec.Command(`ffmpeg`, args...)
	cmd.Stderr = os.Stderr
	startedAt = time.Now()
	if err := cmd.Start(); err != nil {
		log.Fatal(err)
	}
	go func() {
		err := cmd.Wait()
		mu.Lock()
		ffmpegDone = true
		if err != nil {
			ffmpegErr = err.Error()
		}
		mu.Unlock()
		log.Printf(`ffmpeg finished: %v`, err)
	}()

	mux := http.NewServeMux()
	mux.HandleFunc(`/`, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != `/` {
			http.NotFound(w, r)
			return
		}
		w.Header().Set(`Content-Type`, `text/html; charset=utf-8`)
		w.Header().Set(`Cache-Control`, `no-store`)
		w.Write(page)
	})
	mux.HandleFunc(`/snap.mp4`, snapshot(out))
	mux.HandleFunc(`/final.mp4`, finalFile(out))
	mux.HandleFunc(`/api/state`, state(out))
	mux.HandleFunc(`/api/requests`, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writeJSON(w, requests)
	})
	log.Printf(`listening on %s, recording %d s to %s (preroll %d s, %s, %s)`, *addr, *seconds, out, *preroll, *size, *bitrate)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
