# Issue 53 checkpoint 3 spike (throwaway)

Not part of the product. It answers one question before checkpoint 3 is built: can a browser play a growing
`hybrid_fragmented` MP4 by being given finite, box-aligned snapshots of it and swapping to a longer one near the end?

Results so far, in Chrome on a file of about 570 s at 1080p and 8 Mbit/s:

- Without an index Chrome probes every fragment header of the snapshot on each swap: about 150 to 260 requests and
  over a second per swap, and about 1 GB served. An appended `mfra` box changes nothing.
- With a synthesised `sidx` box inserted after `moov`, a swap takes two requests and about 100 ms, but still serves
  22 to 28 MiB: a `bytes=0-` request that streams about 22 MiB from the start of the file (read-ahead the player
  never uses) and a tail request of about 5.7 MiB. Swaps happen every 2 s.
- Swapping a single video element shows frame 0 for a moment at every swap. Two elements do not.

This version tests how to cut the data: a cap on the length of a Range response (`cap=`), staying behind the live
edge so swaps are less frequent (`behind=`), and starting elements with a media fragment so no frame 0 is shown.

- `server.go` (build tag `ignore`, so no Go package compiles it) records a synthetic camera with FFmpeg and serves
  `/snap.mp4?frags=K&idx=none|mfra|sidx&cap=N`: the file up to the end of its K-th complete `moof`+`mdat`, with Range
  support and `no-store`. `sidx` inserts a synthesised `sidx` box after `moov`; `mfra` appends one. `cap` limits any
  ranged response to N bytes. The recorded file is never changed. It logs status, bytes and completion time of every
  request.
- `page.html` plays the newest snapshot. Within `near` seconds (default 3) of the end it asks for a longer one. With
  `?mode=double` it loads the new snapshot into a second element and switches; with `?mode=single` it changes the
  source of one element. `?behind=` holds playback that many seconds behind the newest fragment. Elements start with
  a `#t=` media fragment. It flags jumps in media time of more than 1 s.
- `spike.py` runs a matrix and prints a comparison table. Chrome (Playwright): two elements and `sidx`, caps of none,
  4 MiB, 1 MiB and 256 KiB, each at 0 and 10 s behind live. Firefox (Selenium and a real Firefox with the system
  FFmpeg libraries, because Playwright's Firefox build has no H.264): four short runs.

## In CI

`.github/workflows/issue-53-spike.yml` runs on pushes to the spike branch that touch these files, and by manual
dispatch. The `chrome` job takes about 15 to 20 minutes; the `firefox` job is best effort and cannot fail the
workflow. Results are on each job's summary and in the `spike-out` and `spike-out-firefox` artifacts.

## By hand, for Safari and iOS

```
docker run --rm -p 8099:8099 -v "$PWD/scripts/spike/inprogress:/spike:ro" --tmpfs /tmp:exec,size=4g \
  -e GOCACHE=/tmp/gocache -e HOME=/tmp -w /spike golang:1.26-alpine \
  sh -c 'apk add --no-cache ffmpeg >/dev/null && go run server.go -addr :8099 -dir /tmp/spike -seconds 1800 -preroll 570 -size 1920x1080 -bitrate 8M'
```

Wait a couple of minutes for the pre-grown part, then open `http://<this machine>:8099/?mode=double&idx=sidx` (add
`&cap=1048576` and `&behind=10` to try the other settings) on the device. The line under the video shows the swap
count, frame gaps over 150 ms, media jumps and the last swap times. Watch for visible seams, a flash of the start of
the recording, frozen frames, and a video that stops at the end of a snapshot.
