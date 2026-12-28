package main

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// A recording that could not be published or recovered stays in the camera folder
// as an .mp4.tmp file, for example after a power loss. It is kept for inspection
// for as long as the camera's recordings are, and then deleted like them. A file
// that is being written always has a recent modification time, and the shortest
// retention is one day.
func expireRecordingTempsLeased(ctx context.Context, lease *mediaMutationLease, camera string, retention time.Duration, guard func() error) error {
	if retention <= 0 || guard == nil || !lease.held() {
		return errCameraRetention
	}
	root, err := openCameraDirectoryNoFollow(camera)
	if errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return err
	}
	defer root.Close()
	names, err := readDirNamesLimited(root)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-retention)
	deleted := 0
	var failed error
	for _, name := range names {
		if !isStampedTemporaryName(name) {
			continue
		}
		if err := guard(); err != nil {
			return errors.Join(failed, err)
		}
		var stat unix.Stat_t
		err := unix.Fstatat(int(root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			if stat.Mode&unix.S_IFMT != unix.S_IFREG || !time.Unix(stat.Mtim.Unix()).Before(cutoff) {
				continue
			}
			err = unix.Unlinkat(int(root.Fd()), name, 0)
		}
		if err == nil {
			deleted++
		} else if !errors.Is(err, unix.ENOENT) {
			failed = errors.Join(failed, err)
		}
	}
	if deleted > 0 {
		log.Printf("Deleted %d expired unfinished recordings in %s", deleted, filepath.Base(camera))
	}
	return failed
}
