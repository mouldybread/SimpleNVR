package main

import (
 "errors"
 "time"
)

const maxCameraRetentionDays=365
var errCameraRetention=errors.New("retention days must be 0 (no age limit) or 1 to 365")

// cameraRetentionDuration validates a camera's maximum age. 0 means no age limit and
// returns a zero duration without an error; callers must check for 0 before using the
// duration as a cutoff. cleanupExpiredPublishedLeased refuses a nonpositive duration,
// so a missed check cannot delete media.
func cameraRetentionDuration(days int) (time.Duration,error) {
 if days<0 || days>maxCameraRetentionDays {return 0,errCameraRetention}
 // Validation must precede conversion and multiplication.
 return time.Duration(days)*24*time.Hour,nil
}
