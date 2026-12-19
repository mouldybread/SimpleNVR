package main

import (
 "context"
 "os"
 "path/filepath"
 "testing"
)

// A killed recording leaves a stamped .mp4.tmp that recovery cannot salvage. Removing the camera removes it too.
// Names that are not that shape (active.mp4.tmp and the others in TestCameraDeletionPreservesEvidenceBeforeAnyUnlink)
// still block removal.
func TestCameraDeletionRemovesUnrecoveredStampedTemporaries(t *testing.T) {
 dir:=filepath.Join(t.TempDir(),"camera");if err:=os.Mkdir(dir,0700);err!=nil {t.Fatal(err)}
 putCleanupFixture(t,filepath.Join(dir,"a.mp4"),"published")
 putCleanupFixture(t,filepath.Join(dir,"20261209_063318_HALLWAY_id_cd37aa8c3f698c8e7bb0d88d3c2e2aa5.mp4.tmp"),"unrecovered")
 if err:=removeCameraDirectory(context.Background(),dir,deletionGuard);err!=nil {t.Fatal(err)}
 if _,err:=os.Lstat(dir);!os.IsNotExist(err) {t.Fatal("directory not removed",err)}
}

func TestStampedTemporaryNameShape(t *testing.T) {
 for name,want:=range map[string]bool{
  "20261209_063318_HALLWAY_id_cd37aa8c3f698c8e7bb0d88d3c2e2aa5.mp4.tmp":true,
  "active.mp4.tmp":false,
  "notadate_063318_HALLWAY_id_cd37aa8c3f698c8e7bb0d88d3c2e2aa5.mp4.tmp":false,
  "20261209_063318_HALLWAY_id_cd37aa8c3f698c8e7bb0d88d3c2e2aa5.mp4":false,
 } {
  if got:=isStampedTemporaryName(name);got!=want {t.Fatal(name,got,want)}
 }
}
