# Checkpoint verification

Every pull request runs the Checkpoint verification workflow (`.github/workflows/checkpoint-ci.yml`), whatever branch it targets. It can also be run by hand from Actions > Checkpoint verification > Run workflow, and a manual run always runs everything.

A first job, `Detect docs-only changes`, lists the files in the pull request and decides what can be skipped. Skipped jobs still report, so the names of the required checks do not change.

| Files changed | Skipped |
| --- | --- |
| Only `docs/`, `*.md` or `LICENSE` | Every heavy job (docs-only) |
| Only the above plus `web/` and `tests/frontend/` | `safety / Core` and `safety / Ordered content` (web-only) |
| Anything else, including `.github/` | Nothing |

On pull requests the `safety / Chrome acceptance` jobs are also skipped. `prepared_browser` runs the same `tests/acceptance/runtime-browser-acceptance.sh` twice, so the safety copies add no new coverage there. Manual runs and the release workflow run them.

## One race suite per change

`safety / Core` and `prepared_go` run the same `tests/acceptance/core-ci-evidence.sh` (the full race-enabled Go suite, which also runs the Node frontend tests). To avoid running it twice, `prepared_go` runs it only when Core does not:

- When Core runs (any change that is not docs-only or web-only, and every manual run), `prepared_go` skips its build, race suite and vet. It still runs the prepared protocol regression test and still reports, so its required check name does not change. `safety / Required checks - all must pass` fails if Core did not succeed.
- When Core is skipped (web-only), `prepared_go` runs the whole suite. It is then the only Go and Node frontend test for that change.
- When `prepared-export-go.yml` is run on its own, it runs the whole suite.

## Required checks

- `prepared_go / Full Go build, race suite and vet`
- `prepared_browser / Prepared jobs and native playback`, attempt 1 and attempt 2
- `safety / Required checks - all must pass`

The last one works out which safety jobs should have run and which should have been skipped, and fails if any result differs. A job skipped by mistake therefore fails it.

## What still runs on a web-only change

`prepared_go` (the full race-enabled Go suite, which also runs the Node frontend tests), both `prepared_browser` attempts, both safety Chrome attempts only on manual runs, and the filesystem pruning job. Pruning drives the Filesystem Usage controls in Chrome, so it depends on the web files.

## Evidence

- Record the head SHA and the run URL of the checkpoint you rely on.
- A skipped job is not evidence for what it skipped. A pull request that changes backend files, or anything under `.github/`, always runs every job.
- A push after a run makes the new head unverified until it has its own run. Do not reuse an older green result.
- The final pull request into `main` includes the Go changes, so it runs everything.

## Releases

The Release Docker Image workflow runs on `v*` tags and calls `safety-ci.yml` without any skip input, so every safety job runs before an image is published.
