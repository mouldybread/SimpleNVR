package main

import (
 "fmt"
 "math"
 "sort"
 "time"
)

// Lead-in is the footage before the trigger. The request is always the fixed
// bufferDuration window ending at the event's trigger time. What is reported is
// the union of the pinned prebuffer segments' DECLARED time ranges (filename/CSV
// values, never verified media timestamps) clipped to that window. The result is
// metadata for people; it never authorizes cleanup and never claims more than was pinned.

const leadInFullTolerance=time.Second // declared segment times are second-granular

type EventLeadIn struct {
 RequestedSeconds float64 `json:"requested_seconds"`
 DeclaredSeconds float64 `json:"declared_seconds"`
 Status string `json:"status"` // full, partial or none
 Basis string `json:"basis"`
}

type leadInRange struct {Start,End time.Time}

func computeLeadIn(trigger time.Time,ranges []leadInRange) *EventLeadIn {
 winStart,winEnd:=trigger.Add(-bufferDuration),trigger
 clipped:=make([]leadInRange,0,len(ranges))
 for _,r:=range ranges {
  a,b:=r.Start,r.End
  if a.IsZero() || b.IsZero() || !b.After(a) {continue}
  if a.Before(winStart) {a=winStart}
  if b.After(winEnd) {b=winEnd}
  if b.After(a) {clipped=append(clipped,leadInRange{a,b})}
 }
 sort.Slice(clipped,func(i,j int) bool {return clipped[i].Start.Before(clipped[j].Start)})
 var covered time.Duration
 cursor:=winStart
 for _,r:=range clipped {
  a:=r.Start
  if a.Before(cursor) {a=cursor}
  if r.End.After(a) {covered+=r.End.Sub(a)}
  if r.End.After(cursor) {cursor=r.End}
 }
 li:=&EventLeadIn{RequestedSeconds:bufferDuration.Seconds(),DeclaredSeconds:math.Round(covered.Seconds()*1000)/1000,Basis:"declared_segment_times"}
 switch {
 case covered<=0:li.Status="none"
 case bufferDuration-covered<=leadInFullTolerance:li.Status="full"
 default:li.Status="partial"
 }
 return li
}

func leadInFromJob(job *bufferEvent) *EventLeadIn {
 if job==nil {return nil}
 ranges:=make([]leadInRange,0)
 if job.recovery!=nil {
  for _,input:=range job.recovery.Inputs {ranges=append(ranges,leadInRange{input.Start,input.End})}
 }
 return computeLeadIn(job.event.StartTime,ranges)
}

// TriggerEventWithLeadIn is TriggerEvent plus the lead-in of the pinned prebuffer.
// Keep the admission rules identical to TriggerEvent (still used by existing callers and tests).
// It does not track open captures; production triggers use TriggerEventOrFollowOn.
func (bm *BufferManager) TriggerEventWithLeadIn(event Event) (*EventLeadIn,error) {
 bm.queueMu.Lock();defer bm.queueMu.Unlock()
 return bm.admitLocked(event,false)
}

// admitLocked requires queueMu. With track set the job counts as the open capture
// until its capture finishes or it is released.
func (bm *BufferManager) admitLocked(event Event,track bool) (*EventLeadIn,error) {
 if bm.stopping || bm.ctx.Err()!=nil {return nil,errEventStopped}
 if event.ID=="" || event.Duration<1 || event.Duration>maxEventSeconds {return nil,errEventInvalid}
 select {case bm.slots<-struct{}{}:default:return nil,errEventBusy}
 job,err:=bm.pinBuffer(event)
 if err!=nil {<-bm.slots;return nil,fmt.Errorf("pin completed prebuffer: %w",err)}
 leadIn:=leadInFromJob(job) // before the job is handed to a worker
 if track {bm.markOpen(job,event.Duration)}
 select {
 case bm.eventChan<-job:return leadIn,nil
 case <-bm.ctx.Done():job.keepStaging=true;bm.releaseJob(job);return nil,errEventStopped
 default:job.keepStaging=true;bm.releaseJob(job);return nil,errEventBusy
 }
}
