# Export rendering

Copy and Accurate are connected to the HTTP job planner and selectable in the browser. Neither mode silently falls back to the other. [Large-media exports](LARGE_MEDIA_EXPORTS.md) describes storage, limits, job lifetime and the API.

## Copy

A single complete source is copied byte for byte into bounded prepared-output storage. Multiple complete sources are remuxed with explicit video/audio mapping and matching codec configuration/extradata checks. Packet conversion is disabled for compatible concatenation, preserving compressed payloads. Nominal or average frame-rate equality is not used as a substitute for actual configuration compatibility. Extra tracks and incompatible configurations are refused, never silently selected, dropped or transcoded.

Recordings are joined with the concat demuxer. Gaps between recordings are skipped and overlaps are joined as described in [export modes](EXPORT_API_MODES.md#gaps-and-overlaps-between-recordings). Whole-clip joins use the demuxer's file durations. Trimmed Copy supplies explicit durations, shortening a portion that reaches the stamped end if the actual video ends sooner. The sum of those same durations is the validation target. Subtracting name overlaps from this total would count the same rounding twice.

### Part of a recording

For N inputs, trimmed Copy planning runs N stream-profile probes instead of 2N. The keyframe planner uses the same inspected tracks as the compatibility check, only while the original files remain pinned in the same order. Frame and packet checks still run. Rendering pins the inputs again and runs N fresh input profile probes plus one output profile probe. Duration checks and full output decoding are unchanged.

Subsection copy supports H.264 video, including B-frames, with verified IDR boundaries. The server plans an earlier video start and later video end at available keyframe or file boundaries, at most the Copy extension limit (30 seconds by default, `NVR_EXPORT_COPY_MAX_EXTENSION`) beyond the request at each end, and plans the expanded range again from the recordings it covers. If those recordings differ from the first selection, the export is refused, so overlapping media outside the original selection cannot become an implicit source choice. The job is created without an approval step and reports the range it will save. The browser displays that saved range and marks it when it differs from the requested range.

Missing safe IDR boundaries, incompatible tracks, an extension beyond the Copy extension limit or undecodable candidate output are refused; the user must explicitly choose Accurate instead.

AAC packet boundaries can extend outside the video-aligned interval by up to one AAC frame. Candidate copy output is duration-probed and externally decoded before readiness. A prepared copy is not zero-copy HTTP delivery of the original recording.

## Accurate

Audio/video windows share the video timestamp origin and cut reference, preserving supported relative audio offset rather than independently resetting each track. AAC is re-encoded; sample rate and channel count are validated. Missing leading/trailing audio within an accepted input window is represented as silence to keep its duration without stretching audio. The stamped end is rounded up, so a recording's media can stop before its planned end. In that case each part's audio is padded and cut to the video that exists in the part, which keeps both tracks the same length across a join. A shortfall of up to a quarter second is left to the planned span. Mixed audio presence or mismatched audio configurations across parts are refused.

8-bit `yuv420p` and full-range `yuvj420p` are supported within the renderer's dimension bounds. Full-range input is explicitly converted to limited-range `yuv420p`. Video is encoded with libx264 CRF 18, so accurate output is not byte-identical or lossless. Copy does not perform that conversion. Extra tracks, rotation and higher bit depths remain unsupported.

Video timing is frame-granular, not calibrated camera wall-clock time. Accurate fragmented MP4 uses delayed `moov`/edit-list handling and permits negative timestamps for AAC encoder priming so encoder delay is not treated as source timing.

## Safeguards

Output must be a fresh empty regular file, never an existing recording. Inputs are pinned and revalidated, output writes are bounded, track configuration/durations are probed, and subprocesses are joined before return. These checks do not certify every frame, colour value or audio sample.

The finished video duration (and, for Accurate and whole-clip Copy, any audio duration) is compared with the joined footage, which a skipped gap makes shorter than the requested range. The job fails if the difference is more than 2.25 seconds, the most that rounding the stamped names at the outer edges of the range can cause. A single trimmed Copy clip is cut at exact offsets and is held to 0.1 seconds. Every gap, longer overlap and omitted recording is written to the server log when the export renders.

## Evidence and remaining qualification

GitHub reported all 11 check runs successful on PR #8 head `b8a6178136f620d88f82099ddc7a3a91cdd5cff7`, including Go build/race/vet, the prepared-job Chrome runs and safety verification. The Go tests include original-byte copy, copied packet hashes, accurate audio offset, external decode, source immutability and resource/cancellation checks. The live-browser harness uses real authenticated HTTPS jobs and browser downloads. See [prepared export verification](PREPARED_EXPORT_VERIFICATION.md).

The join behaviour is covered by `export_plan_test.go` (gaps, overlaps and contained recordings), `chunk_boundary_names_test.go` (stamped names at a boundary against the plan) and `export_audio_span_test.go` (audio padding). The cross-chunk export probe workflow ran Copy and Accurate against synthetic two-recording fixtures before the join change; it still expects the old 409 results for gaps and overlaps and has not been re-run.

That synthetic evidence is not full-resolution real-camera, multi-GiB, colour-fidelity or heavy-load qualification. Representative fractional/B-frame timing and real-camera colour behaviour still need deployment-specific validation. Original-file delivery without a prepared copy is not implemented. The older routed-fixture browser script remains separate from the migrated live-runtime harness.
