package esphome

import "time"

// defaultListChangeInterval is how old the list a client was given must be before
// a change makes the server close that client. It limits a client to one close in
// each interval however fast the list changes.
const defaultListChangeInterval = 10 * time.Second

// entriesEqual reports whether two entity lists are the same: the same entities, in
// the same order, with the same text and settings. Entries hold only comparable
// fields.
func entriesEqual(a, b []entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// listChangeDue reports whether a list given to a client at listedAt is old enough
// to be replaced now.
func listChangeDue(listedAt, now time.Time, interval time.Duration) bool {
	return now.Sub(listedAt) >= interval
}
