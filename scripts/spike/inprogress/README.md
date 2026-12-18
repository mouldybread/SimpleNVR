# Issue 53 checkpoint 3 spike (throwaway)

Not part of the product. It answers one question before checkpoint 3 is built: can a browser play a growing
`hybrid_fragmented` MP4 by being given finite, box-aligned snapshots of it and swapping to a longer one near the end?

The first run (a file of up to about 170 s, 720p) passed in Chrome but showed swap times and frame gaps rising with the
snapshot, and the request log showed Chrome probing every fragment header of the snapshot on each swap. This version
tests whether giving the snapshot an index stops that, on a file pre-grown to about 570 s at 1080p and 8 Mbit/s.

- `server.go` (build tag `ignore`, so no Go package compiles it) records a synthetic camera with FFmpeg and serves
  `/snap.mp4?frags=K&idx=none|mfra|sidx`: the file up to the end of its K-th complete `moof`+`mdat`, with Range support
  and `no-store`. `mfra` appends a synthesised `mfra` box; `sidx` inserts a synthesised `sidx` box after `moov`. The
  recorded file is never changed. It logs status, bytes and completion time of every request.
- `page.html` plays the newest snapshot at the live edge. Within 3 s of the end it asks for a longer one. In
  `?mode=single` it changes the source of one video element; in `?mode=double` it loads the new snapshot into a second
  element, seeks it to the current position and switches. `?idx=` picks the index form. It also flags jumps in media
  time of more than 1 s.
- `spike.py` drives Chrome with Playwright through all six combinations, 45 s each, and prints a comparison table.

## In CI

`.github/workflows/issue-53-spike.yml` runs on pushes to the spike branch that touch these files, and by manual
dispatch. It takes about 10 to 15 minutes. The result is on the run summary and in the `spike-out` artifact.

## By hand, for Firefox, Safari and iOS

```
docker run --rm -p 8099:8099 -v "$PWD/scripts/spike/inprogress:/spike:ro" --tmpfs /tmp:exec,size=4g \
  -e GOCACHE=/tmp/gocache -e HOME=/tmp -w /spike golang:1.26-alpine \
  sh -c 'apk add --no-cache ffmpeg >/dev/null && go run server.go -addr :8099 -dir /tmp/spike -seconds 1800 -preroll 570 -size 1920x1080 -bitrate 8M'
```

Wait until the server log stops showing encoder activity for a couple of minutes (the pre-grown part takes a while),
then open `http://<this machine>:8099/?mode=single&idx=mfra` (and the other combinations) in the browser to try. The
line under the video shows the swap count, frame gaps over 150 ms, media jumps and the last swap times. Watch for
visible seams, a flash of the start of the recording, frozen frames, and a video that stops at the end of a snapshot.
