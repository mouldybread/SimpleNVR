package main

import "testing"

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
