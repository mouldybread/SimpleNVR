# In-progress playback and timeline refresh (issue #53)

Status: implemented. With `SIMPLENVR_RECORDING_FORMAT=hybrid` the open file is written as `hybrid_fragmented`, the timeline refreshes every 15 seconds (`timeline-refresh.js`), and the newest recording is served as a snapshot of its complete fragments (`open_recording_snapshot.go`) and drawn as an amber block that grows in 10-second steps (`playback-open-recording.js`). The default format stays `faststart`. See [development](DEVELOPMENT.md#playback) for how playback works now. The rest of this page records what was evaluated before it was built and why.

## What the code did before

- One long-lived FFmpeg per camera cuts files with the segment muxer (`continuous_session.go`). The production segment time is 600 s, and a file runs up to one keyframe interval longer.
- The open file is `<start>_<label>.mp4.tmp` directly in the camera folder, written with `movflags=+faststart`. The timeline, exports and cleanup ignore it, and `/recordings/` never serves it.
- A closed file is validated (`validateRecording`: ffprobe stream check plus one packet) and renamed to a stamped name in a UTC day folder. Its stamp comes from when FFmpeg closed it, not from the file name.
- The timeline lists files by name only. The browser joins files that are at most 5 s apart.
- The playback page loads the timeline once per day selection. `loadTimelineData` clears the segments and removes every video source, so it cannot be reused for a refresh.
- Every authenticated dashboard request renews the idle session deadline (default 20 minutes, 8 hours absolute). `TestSessionRenewalMatchesExpiryForDashboardRoutes` requires all dashboard routes to behave alike. `/auth/session` is a probe that does not renew.
- A killed FFmpeg leaves an MP4 with no index, so up to one segment of that session cannot be played (`RECORDING_LAYOUT.md`).

Issue #53 describes the older one-FFmpeg-per-chunk recorder. Its Option B (shorter chunks) assumed a reconnect gap at every boundary, and its Option C (segment muxer) is already how continuous recording works. CI measurements on a synthetic camera (10 s and 60 s segments) found boundary overlaps of exactly 1 s and wall time minus file length within 0.03 s per run.

## How other projects handle it

None of the projects checked plays a file while it is still being written. They either cut short segments or keep a separate live channel.

- **Frigate.** Writes 10 s segments to an in-memory cache, validates each one, then moves it to disk and records it in SQLite. Recordings play through generated HLS (`/vod/...`); live view uses MSE, WebRTC or jsmpeg. A [maintainer-era discussion](https://github.com/blakeblackshear/frigate/discussions/3406) says the 10 s segment time is also the delay before a clip can be viewed, and users report stutter every 10 s in review playback that goes away with 600 s segments. A [2026 report](https://github.com/blakeblackshear/frigate/discussions/23452) describes Safari and iOS stalling on stitched HLS playback that works for a server-side concatenated export. Short segments also cause cache backlog warnings at scale.
- **Moonfire NVR.** Rotates recordings every 60 s at keyframes (configurable), keeps an index in SQLite, builds MP4 files on demand over Range requests, and serves live video as segments over a WebSocket.
- **Kerberos Agent.** Records MP4 with a default maximum recording length of 30 s, and has an option for fragmented MP4 with 8 s fragments ([README](https://github.com/kerberos-io/agent)). Live view is separate: low-resolution MQTT, WebRTC for high resolution, and low-latency HLS played with hls.js that the agent builds only while someone is watching ([HLS tutorial](https://learn.uug.ai/tutorials/hub/setup-hls-live-view/)). It does not play a recording while it is being written. Its documentation disagrees on whether recordings are always fragmented.
- **PlainNVR.** Plays per recording segment and uses go2rtc for live view, as SimpleNVR does.
- **Vedetta.** Records continuous fragmented MP4 and offers MSE, HLS and WebRTC live view. Only its README was read, so how it plays recordings is not known.

What this changes here:

- Playing a growing file in the browser is not the field's norm, so the browser spike stays a hard gate and Safari and iOS get a manual check.
- A plain progressive `<video>` assumes the file length never changes. A [Stack Overflow report](https://stackoverflow.com/questions/48853113/html5-progressive-streaming-no-follow-up-range-requests) of answering range requests with a growing file saw Chrome, Firefox and VLC play the first bytes and never ask again. The snapshot design serves finite files and has the page re-request them, and the spike checks that this works.
- Frigate's index lets it afford 10 s segments. SimpleNVR scans names within fixed bounds, so shorter segments cost more here (table below).
- Boundary stutter is a real complaint with short segments. The spike therefore measures the gap at a source swap, which also bounds what many short files would cost.

## Options

| Option | Verdict | Reason |
| --- | --- | --- |
| Auto-refresh by polling with a folder-stat validator | Adopt, with a non-renewing request class | Cheap and independent. Polling as the issue describes it would keep an idle session alive for up to 8 hours. |
| Auto-refresh by SSE | Defer | Needs per-client state, heartbeats and proxy buffering rules, and a long-lived request has its own session behaviour. Not needed at one update per segment per camera. |
| Shorter segments (Option B) | Measure, do not adopt now | Gap risk is gone, but file counts grow in proportion (table below) and the 20,000-candidate bound is reached with 13 cameras at 60 s. It also still leaves a wait of one segment. This is what Frigate does, with an index SimpleNVR does not have. |
| `hybrid_fragmented` for the open file | Adopt | The open file stays readable while it grows and after a crash, and the finished file is a normal MP4. FFmpeg documents the flag as incompatible with `faststart`, so published files lose the up-front index. This must be measured. |
| Plain fragmented MP4 as the final file (Option A) | Reject | Weaker seeking in every finished recording, for no benefit over the hybrid form. |
| Serve a box-aligned snapshot of the open file over Range, and have the page re-request near the end | Adopt, behind a spike gate | No extra process, reuses private-media serving and Range handling, and the player sees a finite file. Unproven in browsers. |
| Short pieces in a recent area, merged into 600 s files later (the issue's third option; Frigate's cache then store) | First fallback | Only finished, validated MP4 files are ever served, which is safest for Safari and iOS and keeps the serving model unchanged. Cost: a merge job and a two-tier state machine across publication, retention, deletion and orphan cleanup, plus join risks that the Copy export tests already show (B-frames, audio). |
| MSE player | Second fallback | Best seeking, but a custom player, codec string handling (H.265 support is patchy) and more front-end code than this project has. MSE support on older iPhones is limited and would need checking. |
| Per-viewer `ffmpeg -follow 1` chunked stream | Reject as first choice | One extra process per viewer, a live fMP4 stream into `<video src>` with unknown duration, and known Chrome stalls with live fragmented MP4. |
| Tail the file in Go without FFmpeg | Subsumed | The snapshot design is this idea without the chunked response. |
| MKV, WebM or MPEG-TS for the open file | Reject | Changes every `.mp4` assumption in the pipeline, and Safari and iOS do not play Matroska. |
| `tee` second output or HLS | Reject for now | A second set of files and a JS dependency for what go2rtc already covers as live view. |
| Wall-clock aligned cuts (`segment_atclocktime`) | Reject | Conflicts with the close-time stamping that makes boundaries gap-free. |

## Decision

1. Change the open file to `hybrid_fragmented` behind a setting, and measure it (checkpoint 1). It improves crash recovery whatever happens to the rest.
2. Ship refresh (checkpoint 2). It is useful on its own and has no format dependency.
3. Start checkpoint 3 with a browser spike of snapshot playback. If it passes, build in-progress playback as an opt-in timeline entry with a stable id that resolves to the open file, then to the published file. If it fails, move to the pieces and merge design, or MSE.
4. Keep the 600 s segment time. Record the measured cost of shorter segments so the choice is documented.

## Timeline validator

The refresh validator is built from `stat` of the UTC day folders that the scan would open for the window and cameras: inode, mtime and ctime, with absent folders recorded as absent. Creating, renaming or deleting a file changes its folder, so no mutation path can be missed, including retention, delete-all, camera deletion and manual deletion. If any covered folder changed within the last 2 s, the server does not answer 304, which covers two changes in one timestamp tick. A 304 costs a few `stat` calls per camera instead of a directory read, and there is no periodic forced refresh. Network filesystems that cache attributes can delay a change by seconds, which is acceptable at a 15 s poll.

Once in-progress entries exist (checkpoint 3), day folders alone are not enough. The open file lives in the camera folder, so starting, stopping or restarting a recorder mid-segment does not change a day folder. The validator therefore also includes the recorder registry's generation for each covered camera, a counter that changes whenever the open file's identity or existence changes. Between publications the generation is stable, so polling still returns 304 while the open block grows, because the page draws that block up to the current time itself.

## Segment length and scale

The scan limits in `RECORDING_LAYOUT.md` constrain shorter segments: 8,192 entries per folder, 20,000 relevant candidates per call, and a 26 hour window.

| Segment | Files per camera per day | Candidates per camera in a 26 h scan | Cameras before 20,000 | Files for 34 cameras, 365 days |
| --- | --- | --- | --- | --- |
| 600 s | 144 | 156 | 128 | 1.79 million |
| 120 s | 720 | 780 | 25 | 8.94 million |
| 60 s | 1,440 | 1,560 | 12 | 17.87 million |
| 30 s | 2,880 | 3,120 | 6 | 35.74 million |

Below about 11 s a day folder would pass 8,192 entries.

## Constraints the implementation must keep

- The open file is addressed by a server-held id, never a client path. Opening it uses the same descriptor-relative, no-follow checks as published files.
- The in-progress entry is opt-in on the timeline API so existing clients keep receiving published files only.
- Exports, downloads, retention and cleanup keep ignoring the open file.
- Background refresh requests must not extend the idle session deadline.
- Snapshot requests made by the video element must also not extend the idle session deadline, or an idle tab left playing would keep the session alive for up to 8 hours. The decision on how media requests are classified is made in checkpoint 3 and tested the same way as the refresh class.
- The published file must be a regular, non-fragmented MP4 after the hybrid change. A CI test checks the box layout, because upstream FFmpeg is still changing `hybrid_fragmented` behaviour.
- Chrome can be tested in CI. Firefox and Safari cannot with the available tooling, so their result is recorded by hand before the feature is enabled by default.
