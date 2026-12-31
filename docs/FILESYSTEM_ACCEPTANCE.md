# Filesystem ceiling acceptance (issue #14, CP6)

This describes what the CI acceptance proves, what it cannot, and the steps the owner
runs on a real ZFS volume.

## What CI runs

`tests/acceptance/filesystem-prune-acceptance.sh` runs the real runtime image on a
real 64 MiB ext4 volume (a loopback mount), with headless Chrome and the real HTTP API.
Only the camera capture input is a file fixture. `filesystem_prune_acceptance.py` checks:

- The disk usage field shows the server's used %, and its input shows the saved
  ceiling; a valid ceiling saves and survives a reload; an invalid one sends nothing.
- Retention `0` is saved through the real UI (per camera and for all cameras) and persists.
- A ceiling above usage deletes nothing.
- Lowering the ceiling prunes the oldest day with `.mp4` files from each camera, one day
  per pass, removes that day's events, and stops when usage falls below the trigger.
- Evidence the pruner must not touch (`.tmp`, `temp/`, `buffer/`, a leftover-only day, the
  newest day, files in the camera folder) is byte-identical at the end. The recorder keeps
  running throughout.
- The 1 MiB guard: hard links on the same volume stand in for a snapshot, so deleting the
  names frees no space. Pruning pauses, then resumes once the links are removed.
- A partial failure (one file made immutable with `chattr +i`): the rest of the day is
  removed, the incomplete day is logged, and its events are kept.
- Ceiling-not-met is logged exactly once.
- A clean shutdown persists the ceiling (`cameras.json`, mode 0600) and a restart keeps it.

Saving a changed ceiling requests a pruning pass. Saving the same value again does
not. CI repeats the first low ceiling and checks that the second day stays intact,
then lowers the ceiling by one point to request another pass. It restores the first
value once usage is below the trigger. For the guard and failure checks it alternates
11% and 10%, ending at 10% for the no-prunable-day check and restart. The normal
5-minute timer is unchanged.

## What CI does not prove

Live RTSP cameras; ZFS or any snapshotting filesystem; the 5-minute timer and age cleanup
on that timer (unit tests cover age cleanup); unknown-usage handling inside the container
(unit-tested); performance with very large trees.

## Owner runbook: a real ZFS volume

**Use a throwaway dataset and a throwaway test instance. Pruning deletes recordings and
deleted footage is not recoverable. Do not point this at your real recordings.**

1. Create a small dataset with a quota, for example `zfs create -o quota=2G pool/simplenvr-test`,
   and mount it as the instance's `/recordings`.
2. Seed a few cameras with several day folders of `.mp4` files plus a newest day. Real or
   dummy files are fine. Note which files are evidence you expect to survive.
3. Take a snapshot: `zfs snapshot pool/simplenvr-test@before`.
4. Record `df -h` and `zfs list -o name,used,avail,refer` for the dataset.
5. Start the instance. Open the Cameras dialog and compare the disk usage field with `df`.
6. Set the ceiling a few points below the current usage. Read the instance log for each
   pass (`docker logs <name>`). Because a snapshot holds the deleted blocks, expect
   `Filesystem pruning paused: deleting did not raise available space by at least 1 MiB`
   after the first pass, and no further days removed.
7. Destroy the snapshot (`zfs destroy pool/simplenvr-test@before`) and choose a different
   valid ceiling still below current usage, or wait for the scheduled pass if usage is
   still above the trigger. Saving the same value does not request a pass. Expect
   `Filesystem pruning resumed` and further days removed, one per camera per pass.
8. Leave the instance running through at least one 5-minute interval and confirm the
   scheduled pass and (for a camera with a retention limit) age cleanup happen.
9. Confirm the newest day folder and the evidence files from step 2 are untouched, and
   the recorders (if any are active) kept recording.

Record what you saw: the log lines, `df` and `zfs list` before and after, and anything that
differed from the expectations above. CP6 is not complete without this, or without an
explicit owner waiver.
