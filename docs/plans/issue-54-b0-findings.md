# Issue #54, B0 findings

Source-level reading of `main` at 5a9d41b, plus a CI measurement (workflow `issue-54-gap-measure.yml`, run 50062158383, commit f121889).

## Measured: real gap at a chunk boundary (synthetic camera)

Same FFmpeg input arguments as `recordSegment`, 10 s chunks, 6 chunks per run, 5 boundaries each. Media gap is the time between the last frame of one chunk and the first frame of the next, from wall-clock packet timestamps.

| Keyframe interval | Min | Median | Max |
|---|---|---|---|
| 1 s | 0.16 s | 0.76 s | 1.04 s |
| 2 s | 0.12 s | 0.40 s | 2.00 s |
| 4 s | 0.24 s | 2.08 s | 3.92 s |

- The gap equals the launch-to-first-frame delay: about 0.1 to 0.2 s of connect, plus a wait for the next keyframe. The worst case is about one keyframe interval.
- The footage is really missing, so only the segment-muxer change (B4) removes it. Hiding it in the timeline is cosmetic.
- Not measured: the recorder's validation and rename time between chunks (adds to the gap), and real cameras (keyframe interval and connect time vary).

## Stamped names (`recording_stamp_publish.go`)
- `stampedFinalPath` truncates the start and rounds the end up to the whole second.
- Back to back chunks therefore overlap by up to 1 s in their names (0 to 1 s, depending on whether validation crosses a second boundary). A name gap needs validation of more than about 1 s.
- So the names show an overlap while the media has a gap.

## Timeline drawing (`web/static/js/playback-canvas.js`, `renderTimeline`)
- No gap logic. Each segment is its own `fillRect` at fractional pixel positions. Touching or overlapping segments can still leave an anti-aliased seam. This is a drawing artefact separate from missing footage.
- Blocks are drawn at `blockHeight - 2`: a vertical separator between cameras, not a time gap.
- Fix for the seam: snap edges to whole pixels, or widen the rectangle slightly (no threshold needed).
- Real small gaps need a threshold merge in the drawing code (B2). Gaps measured above reach one keyframe interval, so the threshold must be above the camera's keyframe interval.

## Timeline data (`cmd/simplenvr/timeline_window.go`)
- Returns `TimelineSegment{StartTime, EndTime}` from stamped names (`X-Timeline-Duration-Policy: name-end`). No merging or gap detection; any gap shown is derived by the client.
- Unreadable in-window files are left out and counted in `X-Timeline-Unreadable-Count`, which also shows as a gap.

## Export plan (`cmd/simplenvr/export_plan.go`, `buildExportPlan`)
- Zero tolerance. `part.Start.After(cursor)` returns `errExportPlanGap` (409, gap). `part.Start.Before(cursor)` returns `errExportPlanOverlap` (409, overlap).
- Given the stamping above, an export across a chunk boundary should hit `overlap` almost every time. Unconfirmed: no test or run has exercised it, and the rest of the export path has not been read. B1 tests will settle it.

## Not yet read
- `TimelineGeometry.clip`.
- Playback roll-over code (a search for `ended` in `web/static/js` found nothing).
- How the continuous recorder loop (`runContinuousRecorder`) spaces chunks.
