package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// cameraRemoval is what happened to one camera folder.
type cameraRemoval struct {
	Files    int   // files deleted
	Missing  bool  // the folder was already gone
	Kept     int   // entries SimpleNVR did not create; left in place
	Failures int   // entries that could not be read or deleted; left in place
	Err      error // the first of those failures
}

func (r *cameraRemoval) fail(err error) {
	r.Failures++
	if r.Err == nil {
		r.Err = err
	}
}

// cameraFolderRemover deletes one camera folder. Something that is already gone counts
// as deleted, and an entry that cannot be deleted is counted and skipped, so one bad
// file never keeps the rest of the folder or the camera itself. Only the guard
// (shutdown, or a changed registration) ends it early.
//
// Everything goes through os.Root, which cannot leave the opened folder through a link.
type cameraFolderRemover struct {
	guard     func() error
	onDeleted func()
	unlink    func(*os.Root, string) error
	result    cameraRemoval
}

func removeCameraDirectory(ctx context.Context, dir string, guard func() error, onDeleted func()) (cameraRemoval, error) {
	return removeCameraDirectoryWith(ctx, dir, guard, onDeleted, (*os.Root).Remove)
}

func removeCameraDirectoryWith(ctx context.Context, dir string, guard func() error, onDeleted func(), unlink func(*os.Root, string) error) (cameraRemoval, error) {
	r := &cameraFolderRemover{onDeleted: onDeleted, unlink: unlink, guard: func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return guard()
	}}
	err := r.run(dir)
	return r.result, err
}

func (r *cameraFolderRemover) run(dir string) error {
	if err := r.guard(); err != nil {
		return err
	}
	name := filepath.Base(dir)
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err == nil {
		defer parent.Close()
		var info fs.FileInfo
		if info, err = parent.Lstat(name); err == nil && !info.IsDir() {
			r.result.Kept++
			return nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		r.result.Missing = true
		return nil
	}
	if err != nil {
		r.result.fail(err)
		return nil
	}
	return r.folder(parent, name, cameraRootEntry)
}

type cameraEntryRule func(name string, isDir bool) (deletable bool, inside cameraEntryRule)

// cameraRootEntry: published recordings, unfinished recordings, day folders, and the
// two working folders. Anything else was put there by someone else and stays.
func cameraRootEntry(name string, isDir bool) (bool, cameraEntryRule) {
	switch {
	case !isDir:
		return isRecordingFileName(name), nil
	case name == "temp" || name == "buffer":
		return true, cameraWorkingEntry
	case isStampedDayName(name):
		return true, cameraDayEntry
	}
	return false, nil
}

func cameraDayEntry(name string, isDir bool) (bool, cameraEntryRule) {
	return !isDir && isRecordingFileName(name), nil
}

// cameraWorkingEntry: only SimpleNVR writes below temp/ and buffer/, so all of it goes.
func cameraWorkingEntry(string, bool) (bool, cameraEntryRule) { return true, cameraWorkingEntry }

func isRecordingFileName(name string) bool {
	return strings.HasSuffix(name, ".mp4") || strings.HasSuffix(name, ".mp4.tmp")
}

// folder empties parent/name as far as the rule allows, then removes it if it is empty.
func (r *cameraFolderRemover) folder(parent *os.Root, name string, rule cameraEntryRule) error {
	left := r.result.Kept + r.result.Failures
	if err := r.contents(parent, name, rule); err != nil {
		return err
	}
	err := r.unlink(parent, name)
	switch {
	case err == nil || errors.Is(err, fs.ErrNotExist):
	case errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST):
		// Expected when something was left inside. Otherwise a file arrived meanwhile.
		if left == r.result.Kept+r.result.Failures {
			r.result.Kept++
		}
	default:
		r.result.fail(err)
	}
	return nil
}

func (r *cameraFolderRemover) contents(parent *os.Root, name string, rule cameraEntryRule) error {
	root, err := parent.OpenRoot(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.result.fail(err)
		}
		return nil
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.result.fail(err) // the entries that were read are still handled
	}
	for _, entry := range entries {
		if err := r.guard(); err != nil {
			return err
		}
		regular := entry.Type().IsRegular()
		deletable, inside := rule(entry.Name(), entry.IsDir())
		switch {
		case !deletable || (inside == nil && !regular):
			r.result.Kept++
		case entry.IsDir():
			if err := r.folder(root, entry.Name(), inside); err != nil {
				return err
			}
		default:
			if err := r.unlink(root, entry.Name()); err == nil {
				r.result.Files++
				if r.onDeleted != nil {
					r.onDeleted()
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				r.result.fail(err)
			}
		}
	}
	return nil
}
