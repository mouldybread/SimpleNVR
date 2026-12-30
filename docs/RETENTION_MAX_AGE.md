# Retention days as an optional maximum age (issue #14, CP5)

`retention_days` is each camera's maximum recording age.

- **1 to 365:** recordings older than that many days are removed by the periodic
  retention cleanup, as before.
- **0:** no age limit. Age cleanup never deletes this camera's recordings, and events
  for the camera's name are not expired by age. They go with the footage instead (see
  [Events](#events)).

The previous meaning of 0 ("use the seven-day default") is gone. There is no
migration: every install is new, and new cameras are registered with 7. A
`cameras.json` that still has `retention_days: 0` from before this change would now
mean no age limit, so check such a file before upgrading.

## Setting it

The number in each row of the Cameras dialog and the one for the selected cameras above
the table accept 0 to 365 and say that 0 means no age limit. The API endpoints `/api/cameras/update-retention`
and `/api/cameras/update-retention-all` accept 0 to 365 and **require**
`retention_days`. A body that omits it, sends `null`, a string or a fraction, is
refused with 400 and changes nothing, so only an explicit `0` turns age cleanup off.
Values below 0 or above 365 are refused as before.

## Events

Event records carry a camera name, not an ID. Events for a name are not expired by
age if any camera with that name has no age limit. An invalid policy on any camera
with that name still preserves the name's events (fail closed).

Without an age limit, the disk limit still removes the oldest days. Events for such a
name are removed once they are older than the oldest day folder of all cameras with that
name. If those cameras have no day folder at all, the newest 10,000 events are kept. If
a camera folder cannot be read, all events are kept.

Events whose camera no longer exists are still removed as orphans.

## Unfinished recordings

A recording that could not be published or recovered stays in the camera folder as an
`.mp4.tmp` file, for example after a power loss. Age cleanup deletes such a file once it
was last written longer ago than the camera's retention. With retention 0 it is kept
until the disk limit removes the day it was last written, as are the working files of
events without a complete clip (see [FILESYSTEM_PRUNING.md](FILESYSTEM_PRUNING.md)).

## With the filesystem ceiling

Age cleanup and ceiling pruning are independent. A recording is removed by whichever
rule reaches it first: age cleanup when it is older than the camera's limit, ceiling
pruning when the filesystem is at or above the trigger (see
[FILESYSTEM_PRUNING.md](FILESYSTEM_PRUNING.md)). They run as separate jobs behind the
same exclusive media lease, so they never delete at the same time. A camera with no age
limit is still subject to ceiling pruning, apart from its newest day folder.
