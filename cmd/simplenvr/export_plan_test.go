package main

import (
 "context"
 "errors"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func planClip(base time.Time,path string,start,end time.Duration) recordingInterval {
 return recordingInterval{CameraID:"front",Path:path,Start:base.Add(start),End:base.Add(end),Size:1}
}
func TestExportPlanIntersectionsAndOrdering(t *testing.T) {
 base:=time.Date(2026,11,10,0,0,0,0,time.UTC)
 window:=timelineWindow{Start:base,End:base.Add(10*time.Second)}
 cases:=[]struct{name string;clips []recordingInterval;parts int;trim bool;in,out time.Duration}{
  {"whole",[]recordingInterval{planClip(base,"a",0,10*time.Second)},1,false,0,10*time.Second},
  {"inside-one",[]recordingInterval{planClip(base,"a",-5*time.Second,20*time.Second)},1,true,5*time.Second,15*time.Second},
  {"adjacent",[]recordingInterval{planClip(base,"b",5*time.Second,12*time.Second),planClip(base,"a",-2*time.Second,5*time.Second)},2,true,2*time.Second,7*time.Second},
  {"touching-outside",[]recordingInterval{planClip(base,"before",-2*time.Second,0),planClip(base,"a",0,10*time.Second),planClip(base,"after",10*time.Second,12*time.Second)},1,false,0,10*time.Second},
 }
 for _,tc:=range cases {t.Run(tc.name,func(t *testing.T){
  first:=tc.clips[0].Path
  plan,err:=buildExportPlan(tc.clips,window);if err!=nil {t.Fatal(err)}
  if tc.clips[0].Path!=first || len(plan.Parts)!=tc.parts || plan.NeedsTrim!=tc.trim || plan.Parts[0].In!=tc.in || plan.Parts[0].Out!=tc.out {t.Fatalf("bad plan: %+v",plan)}
  var total time.Duration
  for _,part:=range plan.Parts {total+=part.End.Sub(part.Start);if part.In<0 || part.Out<=part.In {t.Fatal("invalid offsets")}}
  if total!=10*time.Second || plan.clips()[0].Path!="a" || len(plan.Notes)!=0 || plan.expectedDuration()!=10*time.Second {t.Fatal("plan is not ordered exact requested coverage")}
 })}
 window=timelineWindow{Start:base.Add(500*time.Millisecond),End:base.Add(1500*time.Millisecond)}
 plan,err:=buildExportPlan([]recordingInterval{planClip(base,"a",0,2*time.Second)},window)
 if err!=nil || plan.Parts[0].In!=500*time.Millisecond || plan.Parts[0].Out!=1500*time.Millisecond {t.Fatal(plan,err)}
}
func TestExportPlanRejectsMissingEdgesAndInvalidInput(t *testing.T) {
 base:=time.Date(2026,11,10,0,0,0,0,time.UTC);window:=timelineWindow{Start:base,End:base.Add(10*time.Second)}
 for _,tc:=range []struct{name string;clips []recordingInterval;want error}{
  {"none",nil,errExportPlanGap},
  {"leading",[]recordingInterval{planClip(base,"a",time.Second,10*time.Second)},errExportPlanGap},
  {"trailing-partial",[]recordingInterval{planClip(base,"partial",0,9*time.Second)},errExportPlanGap},
  {"zero-clip",[]recordingInterval{planClip(base,"a",0,0)},errExportPlanInvalid},
 } {t.Run(tc.name,func(t *testing.T){if _,err:=buildExportPlan(tc.clips,window);!errors.Is(err,tc.want) {t.Fatal(err)}})}
 a:=planClip(base,"a",0,5*time.Second);b:=planClip(base,"b",5*time.Second,10*time.Second);b.CameraID="other"
 if _,err:=buildExportPlan([]recordingInterval{a,b},window);!errors.Is(err,errExportPlanInvalid) {t.Fatal("mixed cameras accepted")}
 if _,err:=buildExportPlan([]recordingInterval{a},timelineWindow{Start:base,End:base});!errors.Is(err,errExportPlanInvalid) {t.Fatal("empty range accepted")}
 many:=make([]recordingInterval,maxPinnedExportInputs+1)
 if _,err:=buildExportPlan(many,window);!errors.Is(err,errExportInputLimit) {t.Fatal("input bound missing")}
}

// Between recordings nothing is refused: a gap is joined, a name overlap of up to a second is just rounding,
// a longer overlap keeps both recordings whole and a recording inside another is left out. Every repair except
// the rounding overlap is noted, and the expected duration follows the joined footage.
func TestExportPlanJoinsGapsAndOverlapsAndNotesThem(t *testing.T) {
 base:=time.Date(2026,11,10,0,0,0,0,time.UTC);window:=timelineWindow{Start:base,End:base.Add(10*time.Second)}
 s:=time.Second
 for _,tc:=range []struct{name string;clips []recordingInterval;parts int;notes string;expected time.Duration}{
  {"name-overlap-of-one-second",[]recordingInterval{planClip(base,"a",0,6*s),planClip(base,"b",5*s,10*s)},2,"",10*s},
  {"interior-gap",[]recordingInterval{planClip(base,"a",0,4*s),planClip(base,"b",5*s,10*s)},2,"gap",9*s},
  {"larger-overlap",[]recordingInterval{planClip(base,"a",0,7*s),planClip(base,"b",5*s,10*s)},2,"overlap",12*s},
  {"duplicate",[]recordingInterval{planClip(base,"a",0,10*s),planClip(base,"b",0,10*s)},1,"contained",10*s},
  {"inside-another",[]recordingInterval{planClip(base,"a",0,10*s),planClip(base,"b",2*s,5*s)},1,"contained",10*s},
 } {t.Run(tc.name,func(t *testing.T){
  plan,err:=buildExportPlan(tc.clips,window);if err!=nil {t.Fatal(err)}
  kinds:=make([]string,0,len(plan.Notes));for _,note:=range plan.Notes {kinds=append(kinds,note.Kind)}
  if len(plan.Parts)!=tc.parts || strings.Join(kinds,",")!=tc.notes || plan.expectedDuration()!=tc.expected {t.Fatalf("parts %d notes %v expected %s",len(plan.Parts),kinds,plan.expectedDuration())}
  plan.logNotes()
 })}
 plan,err:=buildExportPlan([]recordingInterval{planClip(base,"a",0,4*s),planClip(base,"b",5*s,10*s)},window)
 if err!=nil || plan.Notes[0].Length!=s || !plan.Notes[0].At.Equal(base.Add(4*s)) {t.Fatal("gap note must give where and how long",plan.Notes,err)}
}
func TestExportPlanContainmentOrder(t *testing.T) {
 base:=time.Date(2026,11,10,0,0,0,0,time.UTC)
 s:=time.Second
 window:=timelineWindow{Start:base,End:base.Add(10*s)}
 for _,tc:=range []struct{name string;a,b recordingInterval;paths,kind string;duration time.Duration}{
  {"same start",planClip(base,"a",0,5*s),planClip(base,"b",0,10*s),"b","contained",10*s},
  {"clipped start",planClip(base,"a",-s,6*s),planClip(base,"b",-2*s,10*s),"b","contained",10*s},
  {"clipped tie",planClip(base,"a",-s,11*s),planClip(base,"b",-2*s,12*s),"b","contained",10*s},
  {"exact tie",planClip(base,"a",0,10*s),planClip(base,"b",0,10*s),"a","contained",10*s},
  {"partial overlap",planClip(base,"a",0,8*s),planClip(base,"b",5*s,10*s),"a,b","overlap",13*s},
  {"gap",planClip(base,"a",0,4*s),planClip(base,"b",6*s,10*s),"a,b","gap",8*s},
 } {t.Run(tc.name,func(t *testing.T){
  for _,clips:=range [][]recordingInterval{{tc.a,tc.b},{tc.b,tc.a}} {
   plan,err:=buildExportPlan(clips,window);if err!=nil {t.Fatal(err)}
   var paths []string
   for _,part:=range plan.Parts {paths=append(paths,part.Clip.Path)}
   if strings.Join(paths,",")!=tc.paths || len(plan.Notes)!=1 || plan.Notes[0].Kind!=tc.kind || plan.expectedDuration()!=tc.duration {t.Fatalf("paths=%v notes=%v duration=%v",paths,plan.Notes,plan.expectedDuration())}
  }
 })}
}

func TestExportPlanRejectsBeforePinningOrVideoHeaders(t *testing.T) {
 t.Run("uncovered-end",func(t *testing.T){
  dir:=t.TempDir();base:=time.Date(2026,11,10,0,0,0,0,time.UTC)
  scanFixture(t,dir,base,base.Add(2*time.Second),"a")
  n:=&NVR{cameras:map[string]*Camera{"front":{ID:"front",Name:"Front",RecordDir:dir}}}
  pool:=newExportInputPool(1,2);opened:=false
  pool.open=func(string)(*os.File,error){opened=true;return nil,os.ErrNotExist}
  response:=httptest.NewRecorder();serveDownload(response,httptest.NewRequest("GET","/api/download?camera_id=front&start_time=2026-11-10T00:00:00Z&end_time=2026-11-10T00:00:04Z",nil),n,pool)
  if response.Code!=409 || response.Header().Get("X-Export-Plan-Status")!="gap" || opened || strings.HasPrefix(response.Header().Get("Content-Type"),"video/") || response.Header().Get("Content-Disposition")!="" {t.Fatal("invalid plan reached streaming",response.Code,response.Header())}
 })
}
func TestWholeClipExportDeclaresRangePolicy(t *testing.T) {
 dir:=t.TempDir();clips:=syntheticExportClips(t,dir)
 day:=filepath.Join(dir,"20261110");if err:=os.MkdirAll(day,0755);err!=nil {t.Fatal(err)}
 for index,name:=range []string{"20261110_000000_E20261110_000002_a.mp4","20261110_000002_E20261110_000004_b.mp4"} {if err:=os.Rename(clips[index].Path,filepath.Join(day,name));err!=nil {t.Fatal(err)}}
 n:=&NVR{cameras:map[string]*Camera{"front":{ID:"front",Name:"Front",RecordDir:dir}}}
 pool:=newExportInputPool(1,2);pool.tempDir=t.TempDir()
 ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
 request:=httptest.NewRequest("GET","/api/download?camera_id=front&start_time=2026-11-10T00:00:00Z&end_time=2026-11-10T00:00:04Z",nil).WithContext(ctx)
 response:=httptest.NewRecorder();serveDownload(response,request,n,pool)
 if response.Code!=200 || response.Header().Get("X-Export-Range-Policy")!="whole-clips-untrimmed" || response.Header().Get("X-Export-Trim-Required")!="false" || response.Header().Get("X-Export-Trim-Applied")!="false" || response.Header().Get("X-Export-Media-End")!="2026-11-10T00:00:04Z" || response.Header().Get("X-Recording-Duration-Policy")!="name-end" {t.Fatal("incorrect whole-clip policy",response.Code,response.Header())}
 output:=filepath.Join(dir,"output.mp4");if err:=os.WriteFile(output,response.Body.Bytes(),0600);err!=nil {t.Fatal(err)}
 file,err:=os.Open(output);if err!=nil {t.Fatal(err)};defer file.Close()
 duration,err:=probeVideoDuration(ctx,file)
 if err!=nil || duration<3900*time.Millisecond || duration>4100*time.Millisecond {t.Fatal(duration,err)}
 if len(pool.slots)!=0 {t.Fatal("export slot leaked")}
}
