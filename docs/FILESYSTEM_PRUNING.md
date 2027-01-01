# Filesystem pruning (issue #14, CP4)

When the recordings filesystem fills up to the configured ceiling, SimpleNVR deletes
the oldest recordings to make room. **Deleted footage is not recoverable.** There is
no recycle bin, no preview and no undo.

Settings and measurement are described in [FILESYSTEM_USAGE.md](FILESYSTEM_USAGE.md).

## When a pass runs

- Every 5 minutes, starting 5 minutes after startup. This is a separate job from
  retention cleanup.
- Soon after the ceiling is changed and saved, so lowering it below current usage
  prunes without waiting for the next tick. Opening settings or saving the same
  ceiling does not request a pass.

Until a save succeeds, readers and pruning use the previous ceiling. A pass
rechecks the ceiling after acquiring each camera's media lease and stops if it
changed. A failed save leaves the running policy unchanged. If the configuration
was renamed into place but syncing its directory failed, the new value may still
be present on restart. Check `cameras.json` before restarting after such an error.

The example Compose file allows 75 seconds to stop: 60 seconds for application
shutdown, including joining the pruner and saving state, plus 15 seconds for cleanup.

A pass does nothing unless usage is at or above the trigger level, which is the
ceiling minus 2 percentage points (78% for the default ceiling of 80%). A pass
measures usage itself, again after it has the first media lease, and does nothing if the
measurement fails. A failed measurement is logged.

## What a pass removes

One day per camera per pass: the oldest day folder (a UTC date folder such as
`20261101`) that contains at least one regular `.mp4` file.

- **The newest day folder is never removed.** It is the floor, even if it holds only
  a few minutes of recording just after UTC midnight, or if the camera stopped days
  ago.
- A day folder with no `.mp4` files (only leftovers) is skipped without a log line,
  and the pass moves on to the next older day that has footage.
- Only the `.mp4` files in that day are deleted, each one individually. The folder is
  removed only if it is then empty, so leftovers keep it.
- The camera's leftovers up to that day go with it: `.mp4.tmp` files that could not be
  recovered, and the working folders in `temp/` of events without a complete clip. Their
  last write decides, not their name. If no day can be removed, leftovers from before the
  newest day folder are still deleted, or all of them if the camera has no day folder.
- Leftovers written in the last 24 hours are never removed, so a file in use is safe. A
  working folder with an unknown or newer file in it is kept.
- Never touched: other `.tmp` files, anything else in `temp/`, `buffer/`, finished
  recordings directly in the camera folder, symlinks, and any other day.

If one file cannot be deleted, the rest of that day is still deleted. The camera is
logged as incomplete, by camera ID, and the pass continues with the other cameras.

## Safety model

Pruning uses the same deletion engine as retention cleanup: directories are opened
without following symlinks and pinned by identity, files are unlinked one at a time,
there is no recursive delete, and a folder is removed only with an atomic empty-folder
removal. The engine gained an opt-in day-scoped mode and an opt-in mode that continues
after a single file fails; retention and the other deletion paths do not use either.

Pruning takes the media lease like retention cleanup, in the same lock order: media
ownership, then the retention policy lock, then the camera registry. Because the
lease is exclusive, pruning and retention cleanup never delete at the same time. Camera
deletion and recovery that already use the lease are serialized the same way. Each
camera takes the lease on its own, so finished recordings can be published between
cameras.

## The 1 MiB guard

Available bytes are read right before and right after the deletion. If they rose by
less than 1 MiB, the pass had no effect (for example, snapshots still hold the space)
and pruning pauses. It resumes once available bytes are at least 1 MiB above the
reading taken after that pass, or once as much space has been used again as that pass
deleted. On a filesystem that does not free space, pruning therefore removes about as
much footage as is recorded instead of stopping for good. If the reading after a pass fails, the pause baseline
is the reading from before it. This stops a filesystem that does not free space from
being emptied day by day.

## Ceiling not met

If usage is at or above the ceiling and no day can be pruned (only each camera's
newest day remains, or other days hold no footage), pruning logs once that it cannot
meet the ceiling. It does not log again until usage has fallen below the trigger,
something was pruned, or the ceiling was changed. This state is in the log only.

## Events

When every `.mp4` in a pruned day was removed, event records whose camera name
matches and whose start time falls on that UTC day are removed, and the configuration
is saved. Cameras that share a name share the match. If any file of that day could not
be removed, its event records are kept.

## What it never does

- Stop, start or change a recorder, or reject a recording.
- Change `SIMPLENVR_MIN_FREE_BYTES` handling.
- Estimate days remaining or preview what will be deleted.

## Retention days

Age-based retention is separate: each camera's `retention_days` is an optional maximum
age, where 0 means no age limit (see [RETENTION_MAX_AGE.md](RETENTION_MAX_AGE.md)).
Whichever rule reaches a recording first removes it.
