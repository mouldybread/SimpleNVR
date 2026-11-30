package main

import (
 "log"
 "time"
)

// A capture's length never changes once FFmpeg starts. A repeat trigger while a
// capture is still open records its own event entry and, at most once, queues a
// follow-on request of the SAME duration. The request holds no slot and pins
// nothing until the open capture finishes; only then is the prebuffer pinned, so
// the follow-on's pre-roll covers the join. Lock order: queueMu, then followMu.

type triggerDisposition int

const (
 dispQueued triggerDisposition=iota // a capture job was admitted for this trigger
 dispFollowPending // logged only; one follow-on will start after the open capture
 dispFollowDropped // logged only; a follow-on is already pending
)

type followRequest struct {
 event Event
 duration int
}

func (bm *BufferManager) markOpen(job *bufferEvent,duration int) {
 bm.followMu.Lock();defer bm.followMu.Unlock()
 job.openHeld=true;bm.openCaptures++;bm.openDuration=duration
}

// closeOpen is idempotent per job. The pending request is returned only when the
// capture finished normally (promote); in every other case it is dropped.
func (bm *BufferManager) closeOpen(job *bufferEvent,promote bool) *followRequest {
 bm.followMu.Lock();defer bm.followMu.Unlock()
 if job==nil || !job.openHeld {return nil}
 job.openHeld=false
 if bm.openCaptures>0 {bm.openCaptures--}
 req:=bm.pending;bm.pending=nil
 if req!=nil && !promote {log.Printf("Dropped pending follow-on clip for camera %s event %s: capture did not finish",bm.camera.ID,req.event.ID)}
 if !promote {return nil}
 return req
}

// TriggerEventOrFollowOn admits a capture when none is open. While one is open it
// never touches it: the repeat is logged by the caller and queues at most one follow-on.
func (bm *BufferManager) TriggerEventOrFollowOn(event Event) (*EventLeadIn,triggerDisposition,error) {
 bm.queueMu.Lock();defer bm.queueMu.Unlock()
 if bm.stopping || bm.ctx.Err()!=nil {return nil,dispQueued,errEventStopped}
 if event.ID=="" || event.Duration<1 || event.Duration>maxEventSeconds {return nil,dispQueued,errEventInvalid}
 bm.followMu.Lock()
 if bm.openCaptures>0 {
  disposition:=dispFollowDropped
  if bm.pending==nil {bm.pending=&followRequest{event:event,duration:bm.openDuration};disposition=dispFollowPending}
  bm.followMu.Unlock()
  return nil,disposition,nil
 }
 bm.followMu.Unlock()
 leadIn,err:=bm.admitLocked(event,true)
 return leadIn,dispQueued,err
}

// promoteFollowOn runs once the open capture has finished successfully. The
// follow-on is a normal job: its own slot, its own late pin, its own recovery
// manifest and the repeat's event ID. Its start is now, not the repeat's time.
func (bm *BufferManager) promoteFollowOn(done *bufferEvent) {
 bm.queueMu.Lock();defer bm.queueMu.Unlock()
 req:=bm.closeOpen(done,true)
 if req==nil {return}
 if bm.stopping || bm.ctx.Err()!=nil {log.Printf("Dropped pending follow-on clip for camera %s event %s: recorder stopping",bm.camera.ID,req.event.ID);return}
 now:=time.Now().UTC()
 ev:=req.event;ev.StartTime=now;ev.CreatedAt=now;ev.Duration=req.duration
 select {case bm.slots<-struct{}{}:default:log.Printf("Dropped pending follow-on clip for camera %s event %s: no capture slot",bm.camera.ID,ev.ID);return}
 job,err:=bm.pinBuffer(ev)
 if err!=nil {<-bm.slots;log.Printf("Dropped pending follow-on clip for camera %s event %s: prebuffer pin failed",bm.camera.ID,ev.ID);return}
 bm.markOpen(job,ev.Duration)
 select {
 case bm.eventChan<-job:
 case <-bm.ctx.Done():job.keepStaging=true;bm.releaseJob(job)
 default:job.keepStaging=true;bm.releaseJob(job)
 }
}
