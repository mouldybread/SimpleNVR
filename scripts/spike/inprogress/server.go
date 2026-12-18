//go:build ignore

// Throwaway spike for issue 53, checkpoint 3. Not part of the product.
//
// It records a synthetic camera with FFmpeg into one growing hybrid_fragmented MP4 and serves box-aligned
// snapshots of it: /snap.mp4?frags=K is the file up to the end of its K-th complete fragment, as a finite
// file with Range support. The test page plays the newest snapshot and swaps to a longer one near its end.
//
// Run it with: go run server.go -addr :8099 -dir /tmp/spike -seconds 200   (FFmpeg 7.1 or newer must be on PATH)
package main

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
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
	AtMS  int64  `json:"at_ms"`
	Path  string `json:"path"`
	Query string `json:"query"`
	Range string `json:"range"`
}

var (
	startedAt  time.Time
	mu         sync.Mutex
	requests   []requestRecord
	ffmpegDone bool
	ffmpegErr  string
)

func record(r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	if len(requests) < 5000 {
		requests = append(requests, requestRecord{time.Since(startedAt).Milliseconds(), r.URL.Path, r.URL.RawQuery, r.Header.Get(`Range`)})
	}
}

// scanFile walks the top-level boxes of a file that is still being written. head is the end of the boxes
// before the first fragment (ftyp, free, moov). ends holds the end offset of every complete moof+mdat
// pair. A box that is not fully on disk yet stops the walk, so every returned offset is box aligned.
func scanFile(f *os.File) (head int64, ends []int64) {
	st, err := f.Stat()
	if err != nil {
		return 0, nil
	}
	size := st.Size()
	buf := make([]byte, 16)
	var pos int64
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
		case `mdat`:
			if pending {
				ends = append(ends, pos+sz)
				pending = false
			}
		default:
			if !pending && len(ends) == 0 {
				head = pos + sz
			}
		}
		pos += sz
	}
	return head, ends
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set(`Content-Type`, `application/json`)
	w.Header().Set(`Cache-Control`, `no-store`)
	json.NewEncoder(w).Encode(v)
}

func snapshot(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		record(r)
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, `not ready`, http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		_, ends := scanFile(f)
		if len(ends) == 0 {
			http.Error(w, `no complete fragment yet`, http.StatusServiceUnavailable)
			return
		}
		k := len(ends)
		if q := r.URL.Query().Get(`frags`); q != `` {
			n, err := strconv.Atoi(q)
			if err != nil || n < 1 || n > len(ends) {
				http.Error(w, `that many fragments are not available`, http.StatusServiceUnavailable)
				return
			}
			k = n
		}
		end := ends[k-1]
		w.Header().Set(`Cache-Control`, `no-store`)
		w.Header().Set(`Content-Type`, `video/mp4`)
		w.Header().Set(`X-Snapshot-Fragments`, strconv.Itoa(k))
		w.Header().Set(`X-Snapshot-Bytes`, strconv.FormatInt(end, 10))
		http.ServeContent(w, r, `snapshot.mp4`, time.Time{}, io.NewSectionReader(f, 0, end))
	}
}

func finalFile(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		record(r)
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, `not ready`, http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		w.Header().Set(`Cache-Control`, `no-store`)
		w.Header().Set(`Content-Type`, `video/mp4`)
		http.ServeContent(w, r, `final.mp4`, time.Time{}, f)
	}
}

func state(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{`elapsed`: time.Since(startedAt).Seconds(), `fragments`: 0, `snapshot_bytes`: int64(0), `file_bytes`: int64(0)}
		if f, err := os.Open(path); err == nil {
			if st, err := f.Stat(); err == nil {
				out[`file_bytes`] = st.Size()
			}
			_, ends := scanFile(f)
			out[`fragments`] = len(ends)
			if len(ends) > 0 {
				out[`snapshot_bytes`] = ends[len(ends)-1]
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
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		log.Fatal(err)
	}
	out := filepath.Join(*dir, `open.mp4`)
	os.Remove(out)

	args := strings.Fields(`-hide_banner -loglevel error -y -re -f lavfi -i testsrc2=size=1280x720:rate=25 -t ` + strconv.Itoa(*seconds) +
		` -c:v libx264 -preset veryfast -b:v 3M -g 50 -keyint_min 50 -sc_threshold 0 -pix_fmt yuv420p` +
		` -f mp4 -movflags +frag_keyframe+empty_moov+default_base_moof+hybrid_fragmented `)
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
	log.Printf(`listening on %s, recording %d s to %s`, *addr, *seconds, out)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
