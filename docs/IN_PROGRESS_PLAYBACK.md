# In-progress playback and timeline refresh (issue #53)

Status: plan only. Nothing here is implemented. The checkpoint plan is in the pull request description; this file records what was evaluated and why, so the reasoning survives the PR.

## What the code does today

- One long-lived FFmpeg per camera cuts files with the segment muxer (`continuous_session.go`). The production segment time is 600 s, and a file runs up to one keyframe interval longer.
- The open file is `<start>_<label>.mp4.tmp` directly in the camera folder, written with `movflags=+faststart`. The timeline, exports and cleanup ignore it, and `/recordings/` never serves it.
- A closed file is validated (`validateRecording`: ffprobe stream check plus one packet) and renamed to a stamped name in a UTC day folder. Its stamp comes from when FFmpeg closed it, not from the file name.
- The timeline lists files by name only. The browser joins files that are at most 5 s apart.
- The playback page loads the timeline once per day selection. `loadTimelineData` clears the segments and removes every video source, so it cannot be reused for a refresh.
- Every authenticated dashboard request renews the idle session deadline (default 20 minutes, 8 hours absolute). `TestSessionRenewalMatchesExpiryForDashboardRoutes` requires all dashboard routes to behave alike. `/auth/session` is a probe that does not renew.
- A killed FFmpeg leaves an MP4 with no index, so up to one segment of that session cannot be played (`RECORDING_LAYOUT.md`).

Issue #53 describes the older one-FFmpeg-per-chunk recorder. Its Option B (shorter chunks) assumed a reconnect gap at every boundary, and its Option C (segment muxer) is already how continuous recording works. CI measurements on a synthetic camera (10 s and 60 s segments) found boundary overlaps of exactly 1 s and wall time minus file length within 0.03 s per run.

## Options

| Option | Verdict | Reason |
| --- | --- | --- |
| Auto-refresh by polling with a validator | Adopt, with a non-renewing request class | Cheap and independent. Polling as the issue describes it would keep an idle session alive for up to 8 hours. |
| Auto-refresh by SSE | Defer | Needs per-client state, heartbeats and proxy buffering rules, and a long-lived request has its own session behaviour. Not needed at one update per segment per camera. |
| Shorter segments (Option B) | Measure, do not adopt now | Gap risk is gone, but file counts grow in proportion (table below) and the 20,000-candidate bound is reached with 13 cameras at 60 s. It also still leaves a wait of one segment. |
| `hybrid_fragmented` for the open file | Adopt | The open file stays readable while it grows and after a crash, and the finished file is a normal MP4. FFmpeg documents the flag as incompatible with `faststart`, so published files lose the up-front index. This must be measured. |
| Plain fragmented MP4 as the final file (Option A) | Reject | Weaker seeking in every finished recording, for no benefit over the hybrid form. |
| Per-viewer `ffmpeg -follow 1` chunked stream | Reject as first choice | One extra process per viewer, a live fMP4 stream into `<video src>` with unknown duration, and known Chrome stalls with live fragmented MP4. Keep as a fallback only. |
| Serve a box-aligned snapshot of the open file over Range, and have the page re-request near the end | Adopt, behind a spike gate | No extra process, reuses private-media serving and Range handling, and the player sees a finite file. Needs browser proof. |
| MSE player | Fallback | Best seeking, but a custom player, codec string handling (H.265 support is patchy) and more front-end code than this project has. |
| Tail the file in Go without FFmpeg | Subsumed | The snapshot design is this idea without the chunked response. |
| MKV, WebM or MPEG-TS for the open file | Reject | Changes every `.mp4` assumption in the pipeline, and Safari and iOS do not play Matroska. |
| `tee` second output or HLS | Reject for now | A second set of files and a JS dependency for what go2rtc already covers as live view. Revisit only if the snapshot design fails. |
| Wall-clock aligned cuts (`segment_atclocktime`) | Reject | Conflicts with the close-time stamping that makes boundaries gap-free. |

## Decision

1. Ship refresh first (checkpoint 2). It is useful on its own and has no format dependency.
2. Change the open file to `hybrid_fragmented` behind a setting, and measure it (checkpoint 1), together with a throwaway browser spike of snapshot playback. The spike decides the design for checkpoint 3.
3. Build in-progress playback as an opt-in timeline entry with a stable id that resolves to the open file, then to the published file (checkpoints 3 and 4).
4. Keep the 600 s segment time. Record the measured cost of shorter segments so the choice is documented.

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
- The published file must be a regular, non-fragmented MP4 after the hybrid change. A CI test checks the box layout, because upstream FFmpeg is still changing `hybrid_fragmented` behaviour.
- Chrome can be tested in CI. Firefox and Safari cannot with the available tooling, so their result is recorded by hand before the feature is enabled by default.
