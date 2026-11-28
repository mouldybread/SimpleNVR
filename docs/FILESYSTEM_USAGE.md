# Recording filesystem usage (issue #14, CP2)

SimpleNVR measures how full the recordings filesystem is. This checkpoint only
measures; it adds no setting, no display and no deletion.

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
first measurement is 5 minutes after startup, so usage is unknown until then.
Shutdown cancels and joins the job before final persistence.

## When measurement fails

Usage becomes unknown (an earlier value is not kept), and a log line says that
recording filesystem usage is unavailable. The log does not include the path.
Later checkpoints must not delete anything while usage is unknown.

## Limits

- Quotas, ZFS datasets and snapshots, and other volume features decide what the
  filesystem reports. The percentage is whatever `fstatfs` reports for that
  directory.
- It is not a quota, a reservation, or proof that recording can continue.
- `SIMPLENVR_MIN_FREE_BYTES` is unchanged and independent.
- Verified only by unit tests and CI. It has not been run on the deployment
  filesystem.
