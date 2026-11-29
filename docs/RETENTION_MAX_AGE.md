# Retention days as an optional maximum age (issue #14, CP5)

`retention_days` is each camera's maximum recording age.

- **1 to 365:** recordings older than that many days are removed by the periodic
  retention cleanup, as before.
- **0:** no age limit. Age cleanup never deletes this camera's recordings, and events
  for the camera's name are not expired by age.

The previous meaning of 0 ("use the seven-day default") is gone. There is no
migration: every install is new, and new cameras are registered with 7. A
`cameras.json` that still has `retention_days: 0` from before this change would now
mean no age limit, so check such a file before upgrading.

## Setting it

The per-camera box, the bulk control and the camera settings dialog accept 0 to 365
and say that 0 means no age limit. The API endpoints `/api/cameras/update-retention`
and `/api/cameras/update-retention-all` accept 0 to 365 and **require**
`retention_days`. A body that omits it, sends `null`, a string or a fraction, is
refused with 400 and changes nothing, so only an explicit `0` turns age cleanup off.
Values below 0 or above 365 are refused as before.

## Events

Event records carry a camera name, not an ID. Events for a name are not expired by
age if any camera with that name has no age limit. An invalid policy on any camera
with that name still preserves the name's events (fail closed). Events whose camera no
longer exists are still removed as orphans.

## With the filesystem ceiling

Age cleanup and ceiling pruning are independent. A recording is removed by whichever
rule reaches it first: age cleanup when it is older than the camera's limit, ceiling
pruning when the filesystem is at or above the trigger (see
[FILESYSTEM_PRUNING.md](FILESYSTEM_PRUNING.md)). They run as separate jobs behind the
same exclusive media lease, so they never delete at the same time. A camera with no age
limit is still subject to ceiling pruning, apart from its newest day folder.

The audit notes in `docs/audit/RETENTION_POLICY.md` and `docs/audit/EVENT_RETENTION.md`
still describe 0 as the seven-day default; this document replaces that rule.
