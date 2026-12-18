package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// A validator is only trusted when none of the day folders it covers changed in
// the last timelineQuietPeriod. Filesystem timestamps are coarse, so a second
// change in the same tick as the validator's stat would leave the validator
// unchanged. Requiring quiet closes that gap: any change after a quiet stat gets
// a later timestamp.
const timelineQuietPeriod = 2 * time.Second

// timelineClock is replaced in tests so a freshly created folder can count as quiet.
var timelineClock = time.Now

func timelineRecent(ts unix.Timespec, now time.Time) bool {
	return now.Sub(time.Unix(int64(ts.Sec), int64(ts.Nsec))) < timelineQuietPeriod
}

// timelineValidator describes the timeline answer without scanning the folders'
// entries. It stats exactly the day folders collectStampedIntervals would open,
// with the same no-follow opener, and mixes in the window and each camera's id,
// name and directory, so a rename or a camera change also changes it. quiet is
// false when any folder changed within timelineQuietPeriod of now.
func timelineValidator(cameras []timelineCamera, window timelineWindow, now time.Time) (etag string, quiet bool, err error) {
	days, err := stampedScanDays(window.Start, window.End)
	if err != nil {
		return "", false, err
	}
	h := sha256.New()
	put := func(parts ...string) {
		h.Write([]byte(strings.Join(parts, "|")))
		h.Write([]byte{'\n'})
	}
	put("timeline-v1", strconv.FormatInt(window.Start.UnixNano(), 10), strconv.FormatInt(window.End.UnixNano(), 10), strconv.FormatBool(window.Legacy))
	quiet = true
	for _, cam := range cameras {
		put("camera", cam.ID, cam.Name, cam.Dir)
		if !filepath.IsAbs(cam.Dir) {
			return "", false, errRecordingMetadata
		}
		root, openErr := openCameraDeleteDirectory(unix.AT_FDCWD, cam.Dir)
		if errors.Is(openErr, os.ErrNotExist) {
			put("root", "absent")
			continue
		}
		if openErr != nil {
			return "", false, errRecordingMetadata
		}
		for _, day := range days {
			dir, dayErr := openCameraDeleteDirectory(int(root.Fd()), day)
			if errors.Is(dayErr, os.ErrNotExist) || errors.Is(dayErr, unix.ELOOP) || errors.Is(dayErr, unix.ENOTDIR) {
				put("day", day, "absent")
				continue
			}
			if dayErr != nil {
				root.Close()
				return "", false, errRecordingMetadata
			}
			var st unix.Stat_t
			statErr := unix.Fstat(int(dir.Fd()), &st)
			dir.Close()
			if statErr != nil {
				root.Close()
				return "", false, errRecordingMetadata
			}
			put("day", day,
				strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(uint64(st.Ino), 10),
				strconv.FormatInt(int64(st.Mtim.Sec), 10), strconv.FormatInt(int64(st.Mtim.Nsec), 10),
				strconv.FormatInt(int64(st.Ctim.Sec), 10), strconv.FormatInt(int64(st.Ctim.Nsec), 10))
			if timelineRecent(st.Mtim, now) || timelineRecent(st.Ctim, now) {
				quiet = false
			}
		}
		root.Close()
	}
	sum := h.Sum(nil)
	return "\"" + hex.EncodeToString(sum[:16]) + "\"", quiet, nil
}

// etagMatches reports whether an If-None-Match value names etag. Weak
// validators compare equal, and * matches any current representation.
func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" {
			return true
		}
		if strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}
