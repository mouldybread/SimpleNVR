# Issue 55: export failures across recordings

Branch `fix/export-copy-failures-55`. Base: `main` after #72. Issue #54 is closed.

## Where #55 stands after #72

| Problem | After #72 |
| --- | --- |
| Names of consecutive recordings overlapped or left gaps | Fixed. Recorder stamps are anchored to segment close, and the planner joins gaps and overlaps. |
| Copy refuses a range because a keyframe is more than 30 s away (422) | Not addressed. |
| Canceled and failed jobs keep counting toward `NVR_EXPORT_MAX_JOBS` (8), so create returns 429 | Not addressed. Only `expired` records are evicted. |
| Copy can leave a timestamp pause when a recording's media is shorter than its name | Not measured. The duration check allows 2.25 s, so it passes. |
| Probe expectations for `gap-1s`, `gap-3s`, `overlap-1s` | Stale. They now join instead of returning 409. |

## Decisions needed

Defaults are used if nothing is said.

1. Accurate stays as the fallback for an unsafe Copy cut. Default: yes. One export test currently asserts the 422 text does not mention Accurate, which this plan changes. It is replaced, not deleted.
2. The Copy extension limit becomes a setting. Default: `NVR_EXPORT_COPY_MAX_EXTENSION`, default 30 s, range 1 s to 10 min.
3. A Copy pause caused by a short recording is repaired (the join uses the real media length), not just logged. Default: repair, and log when the shortfall is over 0.25 s.

## Checkpoints

Each checkpoint is one commit on this branch. CI runs after each, and the PR description is updated with what changed and what was measured.

### 1. Job slots and the probe

- A finished job (`failed`, `canceled`, `expired`) with no active reader is evicted, oldest first, when create finds the job table full. `ready`, `queued` and `preparing` jobs are never evicted. Tests in `export_jobs_test.go` and `export_queue_test.go`: a full table of canceled jobs admits a new one, a full table of ready jobs returns 429, an open reader keeps its record.
- The 429 text says what is full (ready or running exports) and how to free it.
- The two 422 reasons are separated: `errCopyUnsafeCut` and `errPreparedMediaProfile` get different `X-Export-Plan-Status` values and different browser messages. A profile mismatch (different resolution or audio) fails Accurate too, so its message must not suggest Accurate.
- The cross-chunk probe is updated to the new behaviour (gaps and overlaps up to 3 s join and finish, with the plan note in the log), gets a fixture whose media ends before its name, and checks the finished file's packet timestamps for a step, not only its duration. It runs on this branch with `workflow_dispatch` and its results go in the PR.

### 2. Copy timestamp pause

Based on what the probe shows in checkpoint 1.

- The concat `duration` directives for a join use the pinned file's real media length (probed once with the other profile checks), not the stamped span, so there is no step at the join.
- A note is logged when media is shorter than its name by more than 0.25 s.
- A fixture test builds two recordings where the first ends 1 s early and asserts the output has no timestamp step above one frame.
- If Accurate still fails on the long-name case, the failure gets its own `reason` code so the job list says why.

### 3. Sparse keyframes

- `NVR_EXPORT_COPY_MAX_EXTENSION` replaces the fixed 30 s, validated like the other export settings.
- The 422 text states the distance found and the limit, and the server log records both.
- After an unsafe-cut 422 the browser offers a one-click Retry as Accurate for the same range.
- Tests: the limit is read and validated, a cut inside the limit succeeds, a cut outside it returns 422 with both numbers.
- A short note in `docs` shows how to check an existing camera's keyframe spacing with `ffprobe`.

### 4. Documentation and closing

- Update `EXPORT_API_MODES.md`, `EXPORT_RENDERING.md`, `LARGE_MEDIA_EXPORTS.md` (settings table, 429 and eviction paragraph).
- Correct `RECORDING_LAYOUT.md`: its Exports paragraph says a direct download lists the plan notes in `X-Export-Plan-Notes`, but the header holds their number, and its stamping bullet should say a segment ends when its list row arrives and starts where the previous one ended.
- Re-run the probe on `main` after merge and comment on #55 with the result. #55 closes only when the probe is clean on `main`.

## Out of scope

- Real-camera timing and heavy-load qualification stay with the existing deployment checks.
- #53 and the stats instrumentation branch.

## Working rules

- Linux or CI runs the tests: `go build`, `go vet`, the full suite and the targeted tests per checkpoint. Windows cannot build `cmd/simplenvr`.
- Each checkpoint stops for review before the next starts.
