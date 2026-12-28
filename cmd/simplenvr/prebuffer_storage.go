package main

import (
 "fmt"
 "log"
 "os"
 "path/filepath"
 "strings"
)

// A retained directory may be reused, but a stable symlink or special entry
// must not redirect a new event recorder. Parent paths remain operator-trusted.
func ensureEventStorageDirectory(dir string) error {
 if err:=os.Mkdir(dir,0700);err!=nil && !os.IsExist(err) {return err}
 info,err:=os.Lstat(dir)
 if err!=nil {return err}
 if !info.IsDir() || info.Mode()&os.ModeSymlink!=0 {return fmt.Errorf("event storage is not a real directory")}
 return nil
}

// The prebuffer is only useful to the recorder that wrote it: an event links the
// segments it needs into its own folder, and nothing else can show them. Files
// left by a stopped recorder or an earlier process are therefore deleted. Only
// call this while no recorder runs for the camera. Other names are not ours.
func clearPrebuffer(cam *Camera) {
 dir:=filepath.Join(cam.RecordDir,"buffer")
 if info,err:=os.Lstat(dir);err!=nil || !info.IsDir() {
  if err!=nil && !os.IsNotExist(err) {log.Printf("Unable to inspect the prebuffer of camera %s: %v",cam.ID,err)}
  return
 }
 entries,err:=os.ReadDir(dir)
 if err!=nil {log.Printf("Unable to list the prebuffer of camera %s: %v",cam.ID,err)}
 failed:=0
 for _,entry:=range entries {
  if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(),"buffer_") || !strings.HasSuffix(entry.Name(),".mp4") {continue}
  if err:=os.Remove(filepath.Join(dir,entry.Name()));err!=nil && !os.IsNotExist(err) {failed++}
 }
 if failed>0 {log.Printf("Unable to delete %d prebuffer files of camera %s",failed,cam.ID)}
}
