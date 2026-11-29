package main

import (
 "context"
 "strings"
 "testing"
)

// The ceiling-not-met line is logged once per ceiling value. Saving the same ceiling
// again must not repeat it; a different ceiling logs it again once.
func TestPruneCeilingNotMetLogsOncePerCeilingValue(t *testing.T) {
 f:=newPruneFixture(t,"a")
 logs:=captureLog(t)
 f.file("a","20991231/floor.mp4")
 ctx:=context.Background()
 count:=func() int {return strings.Count(logs(),"cannot meet the ceiling")}
 f.p.runPass(ctx)
 if got:=count();got!=1 {t.Fatalf("first pass logged %d times",got)}
 for i:=0;i<3;i++ {
  f.p.requestPass()
  f.p.runPass(ctx)
 }
 if got:=count();got!=1 {t.Fatalf("same ceiling logged %d times after repeated requests",got)}
 f.ceiling.set(70)
 f.p.requestPass()
 f.p.runPass(ctx)
 if got:=count();got!=2 {t.Fatalf("a different ceiling logged %d times; want 2",got)}
 f.p.requestPass()
 f.p.runPass(ctx)
 if got:=count();got!=2 {t.Fatalf("the new ceiling repeated: %d",got)}
}
