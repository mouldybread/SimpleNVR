# Export modes

The HTTP planner and browser use prepared Copy and Accurate exports. Copy is the default and never silently changes to re-encoding. A single complete source is copied byte for byte into prepared storage. Compatible complete sources are remuxed with compressed audio/video payloads preserved. This is not zero-copy original-file delivery.

## Recording selection

Source recordings are selected from UTC start-day folders using stamped start/end filenames, not duration probes. Timeline and export interval selection trust the stamped end. `/api/download` reports `X-Recording-Duration-Policy: name-end`. Profile and keyframe inspection remain separate export-rendering checks. A wrong stamped end can therefore give a wrong timeline or export range. Clients must use timeline `file_path` values including their day segment; `/api/recordings/list` is retired (410 Gone). See [recording layout and window selection](RECORDING_LAYOUT.md) for the filename format, API bounds, skipped-name reporting and retention rules.

## Gaps and overlaps between recordings

An export that crosses recordings is planned from the stamped names, and the planner joins what it finds instead of refusing.

- The start and the end of the requested range must be covered by a recording. If either is not, create returns `409` with `X-Export-Plan-Status: gap` and no job is queued.
- A gap between two recordings is skipped. The output is shorter than the requested range by the missing time.
- An overlap of up to one second is accepted without comment. Names truncate the start and round the end up to the second, so two recordings whose media meet exactly can overlap by up to a second in their names.
- A longer overlap keeps both recordings whole, so that footage is repeated.
- A recording whose selected interval lies entirely inside another is left out. For equal starts, the longer selected interval wins. If selected intervals match, prefer the earlier original start, then the later original end, then the lexicographically first path.

Each gap, longer overlap and omitted recording is written to the server log when the export renders, with the camera, the requested range, the time and the length. The direct download (`/api/download`) also sets `X-Export-Plan-Notes` to their number. Overlapping recordings no longer produce a `409` with `X-Export-Plan-Status: overlap`.

After rendering, the output duration is compared with the joined footage, not the requested range, because a joined gap makes the output shorter than the range. The job fails if the difference is more than 2.25 seconds, or more than 0.1 seconds for a single trimmed Copy clip. Trimmed Copy checks video duration and decodes all selected tracks; Accurate and whole-clip Copy also check audio duration when present.

Trimmed Copy uses the selected duration of each part. When a part reaches the stamped end but video ends earlier, the join uses the shorter media duration. The duration check sums those same portions without subtracting stamped overlaps again. For example, four 10-second videos stamped 0–11, 10–21, 20–31 and 30–41 seconds produce 38 seconds for a cut from 1 to 39 seconds at IDR boundaries.

## Subsection copy and range extension

Copy of part of a recording supports H.264 video with verified IDR boundaries, including B-frames. The server moves the video start earlier and the end later to the nearest safe keyframe or file boundaries, by at most the Copy extension limit per end (30 seconds unless `NVR_EXPORT_COPY_MAX_EXTENSION` sets another value), then plans the expanded range again from the recordings it covers and refuses the export if those recordings changed. There is no approval step: the first create request is accepted with `202`, and the job reports the range it will save as `saved_start` and `saved_end`. The browser shows that saved range and marks it when it is wider than the request.

If the nearest safe cut is farther than the Copy extension limit, the request is refused with `422` and `X-Export-Plan-Status: unsafe-cut`. The message gives the distance and the limit. Export the range with Accurate, or raise `NVR_EXPORT_COPY_MAX_EXTENSION`. The browser offers Retry as Accurate for this refusal. Unsupported copy must be changed to Accurate explicitly. AAC packet edges may extend slightly outside the video-aligned interval, by up to one AAC frame.

## Accurate and timing

Accurate uses libx264 CRF 18 and AAC encoding, sharing the video/cut origin between tracks and preserving supported audio offsets. Full-range input becomes limited-range `yuv420p`, so the result is neither byte-identical nor lossless. Leading/trailing silence can maintain the selected window without stretching audio. Where a recording's media ends before its stamped end, its audio is padded and cut to the video that exists, so audio and video keep the same length across a join. Mixed audio configurations, extra tracks, rotation and higher bit depths are unsupported.

Timing is frame/packet-granular, not calibrated camera-clock time. Duration probes and candidate copy decode do not prove completeness or fidelity of every frame/sample.

## Setup and evidence

The live-container browser harness now uses prepared jobs, normal downloads and server release with private export scratch configured. Go and Chrome checks passed on PR #8's recorded combined head; see [prepared export verification](PREPARED_EXPORT_VERIFICATION.md) for the exact result and scope. The older routed-fixture browser script remains separate and unmigrated.

See [large-media exports](LARGE_MEDIA_EXPORTS.md) for scratch settings, quotas, session isolation, leases and request fields, and [export rendering](EXPORT_RENDERING.md) for implementation limits. Synthetic CI results do not qualify real-camera/full-resolution/multi-GiB or heavy-load operation. A new release or deployment still needs checks appropriate to its exact candidate and storage.
