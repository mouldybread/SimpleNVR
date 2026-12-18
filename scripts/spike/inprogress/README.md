# Issue 53 checkpoint 3 spike (throwaway)

Not part of the product. It answers one question before checkpoint 3 is built: can a browser play a growing
`hybrid_fragmented` MP4 by being given finite, box-aligned snapshots of it and swapping to a longer one near the end?

- `server.go` (build tag `ignore`, so no Go package compiles it) records a synthetic camera with FFmpeg and serves
  `/snap.mp4?frags=K`: the file up to the end of its K-th complete `moof`+`mdat`, with Range support and `no-store`.
- `page.html` plays the newest snapshot at the live edge. Within 3 s of the end it asks for a longer one. In
  `?mode=single` it changes the source of one video element; in `?mode=double` it loads the new snapshot into a second
  element, seeks it to the current position and switches.
- `spike.py` drives Chrome with Playwright and checks the criteria from the plan in #110.

## In CI

`.github/workflows/issue-53-spike.yml` runs on pushes to the spike branch that touch these files, and by manual
dispatch. The result is on the run summary and in the `spike-out` artifact.

## By hand, for Firefox, Safari and iOS

```
docker run --rm -p 8099:8099 -v "$PWD/scripts/spike/inprogress:/spike:ro" --tmpfs /tmp:exec,size=2g \
  -e GOCACHE=/tmp/gocache -e HOME=/tmp -w /spike golang:1.26-alpine \
  sh -c 'apk add --no-cache ffmpeg >/dev/null && go run server.go -addr :8099 -dir /tmp/spike -seconds 600'
```

Then open `http://<this machine>:8099/?mode=single` (and `?mode=double`) in the browser to try, wait about ten
seconds after starting the container before opening it. The line under the video shows the swap count, frame gaps over
150 ms and the last swap times. Watch for visible seams, frozen frames and a video that stops at the end of a snapshot.
