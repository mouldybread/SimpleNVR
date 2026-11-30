# Recording filesystem usage and ceiling (issue #14, CP2 and CP3)

SimpleNVR measures how full the recordings filesystem is and stores the highest
used percentage the owner accepts (the ceiling). These checkpoints only measure,
store and display; they add no deletion.

## What is measured

The used percentage of the filesystem that holds `/recordings`. Every camera
directory is `/recordings/<id>`, so one filesystem is measured. The value is
filesystem-wide: it includes anything else stored on that filesystem and is not a
count of camera media bytes. The per-camera Disk Usage figure in the camera list
is a different number and is unchanged (see [DISK_USAGE.md](DISK_USAGE.md)).

## Formula

From `fstatfs` block counts, the same convention as `df`:

    used    = total blocks - free blocks
    percent = used / (used + available blocks) * 100

"Available" is the blocks a non-privileged process may use, so blocks reserved
for privileged users count as used. Counts are converted to floating point so
large filesystems cannot overflow. Zero total blocks, free blocks above total,
available blocks above free, or nothing used and nothing available are treated
as a failed measurement, not as a percentage.

The directory is opened without following symlinks and must be a directory, so
a missing or replaced directory is an error rather than another filesystem.

## When it runs

A background job started through the shutdown gate measures every 5 minutes. The
first measurement is 5 minutes after startup, so the job's own value is unknown
until then. Shutdown cancels and joins the job before final persistence.

Opening the Cameras dialog (the camera button in the dashboard header) does not
use the job's value. It asks the server for a fresh reading, so the usage row is
accurate even in the first 5 minutes.

## When measurement fails

Usage becomes unknown (an earlier value is not kept), and a log line says that
recording filesystem usage is unavailable. The log does not include the path.
Later checkpoints must not delete anything while usage is unknown.

## The ceiling setting (CP3)

- **Stored as** the top-level key `max_filesystem_used_percent` in
  `cameras.json`, beside `cameras`, `camera_order` and `events`.
- **Default** is 80. A file without the key reads as 80. Every save writes the
  value out explicitly, including when it is still the default.
- **Valid values** are whole numbers from 10 to 95. A stored value outside that
  range, or one that is not an integer (a string, fraction, exponent or null),
  makes the configuration invalid: startup is refused, and saves are refused until
  it is fixed, the same as invalid retention.
- **Trigger level** is the ceiling minus 2 percentage points (78 for the default).
  It is derived and never stored. Nothing uses it yet.

## API

`GET /api/storage/ceiling` returns:

    {
      "max_filesystem_used_percent": 80,
      "filesystem_prune_trigger_percent": 78,
      "filesystem_used_percent": 61.3,
      "filesystem_observed_at": "2026-11-29T12:00:00Z"
    }

It takes a fresh reading on each request. If the reading fails, the last two
fields are `null` and the status is still 200, so the ceiling stays visible.

`POST /api/storage/ceiling` takes `{"max_filesystem_used_percent": <integer>}`,
validates it, saves it, and returns the same body as GET. Anything invalid is
refused with 400 and changes nothing. If the save fails, the previous value is
restored and the response is a generic 500. Other methods get 405.

The per-camera `/api/storage/status` endpoint is unchanged.

## Settings display

The Cameras dialog has a "Filesystem Usage" row. Its first line holds the number
input with the ceiling and the Set Ceiling button, followed on the same line by the
used percentage (or "unknown"). Under it is a note that the percentage covers the
whole recordings filesystem. The trigger level is not shown; the API still returns
it. The row refreshes each time the dialog opens.

## Limits

- Quotas, ZFS datasets and snapshots, and other volume features decide what the
  filesystem reports. The percentage is whatever `fstatfs` reports for that
  directory.
- It is not a quota, a reservation, or proof that recording can continue.
- `SIMPLENVR_MIN_FREE_BYTES` is unchanged and independent.
- Verified only by unit tests and CI. It has not been run on the deployment
  filesystem.
