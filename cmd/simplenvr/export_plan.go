package main

import (
 "errors"
 "log"
 "net/http"
 "sort"
 "strconv"
 "time"
)

var errExportPlanInvalid=errors.New("invalid export intervals")
var errExportPlanGap=errors.New("requested export has missing coverage")
var errExportPlanOverlap=errors.New("requested export has ambiguous overlapping coverage")

// Stamped names floor the start and round the end up to the second, so two recordings whose media meet
// exactly still show up to a second of name overlap. That is rounding, not repeated footage, and is joined
// without a note. Longer overlaps and gaps are joined as well and recorded in plan.Notes.
const exportNameOverlapAllowance=time.Second

// The window is measured in stamped names and the media in real time, so the produced duration can differ from
// the window by the rounding at its two outer edges, which is just under two seconds.
const exportDurationSlack=2*time.Second+250*time.Millisecond

type exportPlanNote struct {
 Kind string
 At time.Time
 Length time.Duration
}
type exportPlanPart struct {
 Clip recordingInterval
 Start,End time.Time
 In,Out time.Duration
}
type exportPlan struct {
 Start,End time.Time
 MediaStart,MediaEnd time.Time
 Parts []exportPlanPart
 NeedsTrim bool
 // Notes lists what was repaired: "gap" (footage missing between two recordings), "overlap" (more than a
 // second of footage repeated) and "contained" (a recording inside another one, left out).
 Notes []exportPlanNote
 // Expected estimates joined duration from names. Trimmed Copy uses its measured concat portions instead.
 Expected time.Duration
}

// Planning is metadata-only. Subsection Copy verifies the offsets against IDR boundaries separately.
// The window edges must be covered. Between recordings a gap is joined, an overlap of up to a second is joined,
// a longer overlap keeps both recordings whole, and a recording inside another is left out. Each repair but the
// rounding overlap is recorded in the plan.
func buildExportPlan(clips []recordingInterval,window timelineWindow) (exportPlan,error) {
 plan:=exportPlan{Start:window.Start,End:window.End}
 span:=window.End.Sub(window.Start)
 if !window.End.After(window.Start) || !window.Start.Add(span).Equal(window.End) {return exportPlan{},errExportPlanInvalid}
 if len(clips)>maxPinnedExportInputs {return exportPlan{},errExportInputLimit}
 camera:=""
 for _,clip:=range clips {
  duration:=clip.End.Sub(clip.Start)
  if clip.Path=="" || clip.CameraID=="" || clip.Size<=0 || !clip.End.After(clip.Start) || !clip.Start.Add(duration).Equal(clip.End) {return exportPlan{},errExportPlanInvalid}
  if !intervalsOverlap(clip.Start,clip.End,window.Start,window.End) {continue}
  if camera=="" {camera=clip.CameraID} else if clip.CameraID!=camera {return exportPlan{},errExportPlanInvalid}
  start,end:=clip.Start,clip.End
  if start.Before(window.Start) {start=window.Start}
  if end.After(window.End) {end=window.End}
  plan.Parts=append(plan.Parts,exportPlanPart{Clip:clip,Start:start,End:end,In:start.Sub(clip.Start),Out:end.Sub(clip.Start)})
 }
 sort.Slice(plan.Parts,func(i,j int) bool {
  a,b:=plan.Parts[i],plan.Parts[j]
  if !a.Start.Equal(b.Start) {return a.Start.Before(b.Start)}
  // Visit the enclosing interval first, even when clipping created the tie.
  if !a.End.Equal(b.End) {return a.End.After(b.End)}
  if !a.Clip.Start.Equal(b.Clip.Start) {return a.Clip.Start.Before(b.Clip.Start)}
  if !a.Clip.End.Equal(b.Clip.End) {return a.Clip.End.After(b.Clip.End)}
  return a.Clip.Path<b.Clip.Path
 })
 cursor:=window.Start
 var kept []exportPlanPart
 var expected time.Duration
 for _,part:=range plan.Parts {
  if part.Start.Before(cursor) {
   overlap:=cursor.Sub(part.Start)
   if !part.End.After(cursor) {
    plan.Notes=append(plan.Notes,exportPlanNote{"contained",part.Start,part.End.Sub(part.Start)})
    continue
   }
   if overlap>exportNameOverlapAllowance {plan.Notes=append(plan.Notes,exportPlanNote{"overlap",part.Start,overlap})} else {expected-=overlap}
  } else if part.Start.After(cursor) {
   if len(kept)==0 {return exportPlan{},errExportPlanGap}
   plan.Notes=append(plan.Notes,exportPlanNote{"gap",cursor,part.Start.Sub(cursor)})
  }
  if !part.Start.Equal(part.Clip.Start) || !part.End.Equal(part.Clip.End) {plan.NeedsTrim=true}
  expected+=part.End.Sub(part.Start)
  kept=append(kept,part)
  if part.End.After(cursor) {cursor=part.End}
 }
 if len(kept)==0 || cursor.Before(window.End) {return exportPlan{},errExportPlanGap}
 plan.Parts=kept
 plan.Expected=expected
 plan.MediaStart=kept[0].Clip.Start
 plan.MediaEnd=kept[0].Clip.End
 for _,part:=range kept {if part.Clip.End.After(plan.MediaEnd) {plan.MediaEnd=part.Clip.End}}
 return plan,nil
}
func (plan exportPlan) clips() []recordingInterval {
 result:=make([]recordingInterval,0,len(plan.Parts))
 for _,part:=range plan.Parts {result=append(result,part.Clip)}
 return result
}

// Replanning from kept clips can reconstruct gaps and overlaps, but not omitted clips.
func (plan *exportPlan) inheritOmissions(previous exportPlan) {
 for _,note:=range previous.Notes {if note.Kind=="contained" {plan.Notes=append(plan.Notes,note)}}
}

// expectedDuration is the name-based estimate. Without a computed value it is the window.
func (plan exportPlan) expectedDuration() time.Duration {
 if plan.Expected>0 {return plan.Expected}
 return plan.End.Sub(plan.Start)
}

// logNotes writes one line per repair, so an export that joined a gap or repeated footage is traceable.
func (plan exportPlan) logNotes() {
 if len(plan.Notes)==0 || len(plan.Parts)==0 {return}
 camera:=plan.Parts[0].Clip.CameraID
 window:=plan.Start.UTC().Format(time.RFC3339)+" to "+plan.End.UTC().Format(time.RFC3339)
 for _,note:=range plan.Notes {
  at:=note.At.UTC().Format(time.RFC3339)
  switch note.Kind {
  case "gap":log.Printf("Export of camera %s, %s, is underlapped: %s of footage is missing at %s and the recordings on either side were joined",camera,window,note.Length,at)
  case "overlap":log.Printf("Export of camera %s, %s, is overlapped: %s of footage is repeated at %s",camera,window,note.Length,at)
  default:log.Printf("Export of camera %s, %s: a %s recording at %s lies inside another recording and was left out",camera,window,note.Length,at)
  }
 }
}
func writeExportPlanError(w http.ResponseWriter,err error) {
 status,kind,message:=http.StatusBadRequest,"invalid","Invalid recording intervals for export"
 switch {
 case errors.Is(err,errExportInputLimit):status,kind,message=413,"input-limit","Too many export clips; reduce the requested time range"
 case errors.Is(err,errExportPlanGap):status,kind,message=409,"gap","Requested range has missing recording coverage at its start or end; no export was started"
 case errors.Is(err,errExportPlanOverlap):status,kind,message=409,"overlap","Requested range has overlapping recordings; no automatic clip choice was made"
 }
 w.Header().Set("X-Export-Plan-Status",kind)
 http.Error(w,message,status)
}
func (plan exportPlan) setHeaders(w http.ResponseWriter) {
 w.Header().Set("X-Export-Plan-Status","validated")
 w.Header().Set("X-Export-Range-Policy","whole-clips-untrimmed")
 w.Header().Set("X-Export-Requested-Start",plan.Start.UTC().Format(time.RFC3339Nano))
 w.Header().Set("X-Export-Requested-End",plan.End.UTC().Format(time.RFC3339Nano))
 w.Header().Set("X-Export-Media-Start",plan.MediaStart.UTC().Format(time.RFC3339Nano))
 w.Header().Set("X-Export-Media-End",plan.MediaEnd.UTC().Format(time.RFC3339Nano))
 trim:="false";if plan.NeedsTrim {trim="true"}
 w.Header().Set("X-Export-Trim-Required",trim)
 if len(plan.Notes)>0 {w.Header().Set("X-Export-Plan-Notes",strconv.Itoa(len(plan.Notes)))}
}
