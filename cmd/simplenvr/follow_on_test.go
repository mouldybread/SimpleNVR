package main

import (
 "testing"
 "time"
)

func followFixture(t *testing.T) *BufferManager {
 t.Helper()
 bm:=bufferFixture(t)
 now:=time.Now().UTC()
 bm.registerCompleted(leadInFixtureFile(t,bm,"seed.mp4"),now.Add(-5*time.Second),now)
 return bm
}

func openFirstClip(t *testing.T,bm *BufferManager) *bufferEvent {
 t.Helper()
 _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("first"))
 if err!=nil || disposition!=dispQueued {t.Fatalf("first trigger: %v %v",disposition,err)}
 return <-bm.eventChan
}

func pendingFollowOn(bm *BufferManager) *followRequest {
 bm.followMu.Lock();defer bm.followMu.Unlock()
 return bm.pending
}

func openCaptureCount(bm *BufferManager) int {
 bm.followMu.Lock();defer bm.followMu.Unlock()
 return bm.openCaptures
}

func TestRepeatDuringOpenCaptureQueuesOneFollowOn(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("repeat"));err!=nil || disposition!=dispFollowPending {t.Fatalf("repeat: %v %v",disposition,err)}
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("again"));err!=nil || disposition!=dispFollowDropped {t.Fatalf("second repeat: %v %v",disposition,err)}
 if len(bm.slots)!=1 || len(bm.eventChan)!=0 {t.Fatal("a repeat reserved a slot or queued work")}
 p:=pendingFollowOn(bm)
 if p==nil || p.event.ID!="repeat" || p.duration!=first.event.Duration {t.Fatalf("wrong pending request: %+v",p)}
}

func TestRepeatWhileOpenIsValidated(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 bad:=bufferTestEvent("bad");bad.Duration=0
 if _,_,err:=bm.TriggerEventOrFollowOn(bad);err!=errEventInvalid {t.Fatalf("invalid repeat accepted: %v",err)}
 if pendingFollowOn(bm)!=nil {t.Fatal("invalid repeat became pending")}
}

func TestPromoteFollowOnPinsLateWithSameDuration(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 repeat:=bufferTestEvent("repeat");repeat.StartTime=time.Now().UTC().Add(-time.Hour);repeat.Duration=first.event.Duration+1
 if _,disposition,err:=bm.TriggerEventOrFollowOn(repeat);err!=nil || disposition!=dispFollowPending {t.Fatalf("repeat: %v %v",disposition,err)}
 bm.promoteFollowOn(first)
 if len(bm.eventChan)!=1 || len(bm.slots)!=2 {t.Fatalf("follow-on not queued: chan=%d slots=%d",len(bm.eventChan),len(bm.slots))}
 follow:=<-bm.eventChan;defer bm.releaseJob(follow)
 if follow.event.ID!="repeat" || follow.event.Duration!=first.event.Duration {t.Fatalf("wrong follow-on identity: %+v",follow.event)}
 if age:=time.Since(follow.event.StartTime);age<0 || age>10*time.Second {t.Fatalf("follow-on start is not the promotion time: %v",follow.event.StartTime)}
 if len(follow.preFiles)!=1 {t.Fatalf("follow-on did not pin its own pre-roll: %d",len(follow.preFiles))}
 if !follow.openHeld || first.openHeld || openCaptureCount(bm)!=1 || pendingFollowOn(bm)!=nil {t.Fatal("open-capture state wrong after promotion")}
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("chain"));err!=nil || disposition!=dispFollowPending {t.Fatalf("repeat during follow-on should queue the next one: %v %v",disposition,err)}
}

func TestFailedCaptureDropsPendingFollowOn(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm)
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("repeat"));err!=nil || disposition!=dispFollowPending {t.Fatalf("repeat: %v %v",disposition,err)}
 bm.releaseJob(first)
 if pendingFollowOn(bm)!=nil || openCaptureCount(bm)!=0 || len(bm.slots)!=0 {t.Fatal("failed capture left follow-on state behind")}
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("next"));err!=nil || disposition!=dispQueued {t.Fatalf("admission not reopened: %v %v",disposition,err)}
 next:=<-bm.eventChan;bm.releaseJob(next)
}

func TestPromoteDropsFollowOnWhenStopped(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 if _,_,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("repeat"));err!=nil {t.Fatal(err)}
 bm.cancel()
 bm.promoteFollowOn(first)
 if len(bm.eventChan)!=0 || len(bm.slots)!=1 || pendingFollowOn(bm)!=nil {t.Fatal("stopping recorder started a follow-on")}
}

func TestPromoteDropsFollowOnWhenNoSlot(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 if _,_,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("repeat"));err!=nil {t.Fatal(err)}
 for len(bm.slots)<cap(bm.slots) {bm.slots<-struct{}{}}
 bm.promoteFollowOn(first)
 if len(bm.eventChan)!=0 || len(bm.slots)!=cap(bm.slots) || pendingFollowOn(bm)!=nil {t.Fatal("follow-on took a slot it did not have")}
 for len(bm.slots)>1 {<-bm.slots}
}

func TestFinishedCaptureWithoutRepeatReopensAdmission(t *testing.T) {
 bm:=followFixture(t)
 first:=openFirstClip(t,bm);defer bm.releaseJob(first)
 bm.promoteFollowOn(first)
 if openCaptureCount(bm)!=0 || len(bm.eventChan)!=0 {t.Fatal("promotion without a repeat changed state")}
 if _,disposition,err:=bm.TriggerEventOrFollowOn(bufferTestEvent("later"));err!=nil || disposition!=dispQueued {t.Fatalf("trigger after capture end should admit: %v %v",disposition,err)}
 later:=<-bm.eventChan;defer bm.releaseJob(later)
}
