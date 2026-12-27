package main

import (
 "fmt"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func leadSec(f float64) time.Duration {return time.Duration(f*float64(time.Second))}

func TestComputeLeadIn(t *testing.T) {
 trigger:=time.Date(2026,11,30,12,0,0,0,time.UTC)
 r:=func(a,b float64) leadInRange {return leadInRange{trigger.Add(leadSec(a)),trigger.Add(leadSec(b))}}
 five:=[]leadInRange{}
 for s:=-35.0;s<0;s+=5 {five=append(five,r(s,s+5))}
 cases:=map[string]struct {ranges []leadInRange;declared float64;status string}{
  "empty ring":{nil,0,"none"},
  "full":{[]leadInRange{r(-30,0)},30,"full"},
  "six 5s segments straddling window start":{five,30,"full"},
  "partial one segment":{[]leadInRange{r(-5,0)},5,"partial"},
  "gap in the middle":{[]leadInRange{r(-30,-20),r(-10,0)},20,"partial"},
  "overlapping ranges":{[]leadInRange{r(-30,-10),r(-20,0)},30,"full"},
  "within tolerance":{[]leadInRange{r(-29.5,0)},29.5,"full"},
  "outside tolerance":{[]leadInRange{r(-28,0)},28,"partial"},
  "after trigger only":{[]leadInRange{r(1,6)},0,"none"},
  "before window only":{[]leadInRange{r(-60,-40)},0,"none"},
  "straddles trigger":{[]leadInRange{r(-10,10)},10,"partial"},
  "invalid range ignored":{[]leadInRange{r(-5,-10),{}},0,"none"},
 }
 for name,c:=range cases {
  got:=computeLeadIn(trigger,c.ranges)
  if got.Status!=c.status || got.DeclaredSeconds!=c.declared || got.RequestedSeconds!=30 || got.Basis!="declared_segment_times" {t.Fatalf("%s: %+v",name,got)}
 }
}

func leadInFixtureFile(t *testing.T,bm *BufferManager,name string) string {
 t.Helper()
 dir:=filepath.Join(bm.camera.RecordDir,"buffer")
 if err:=os.MkdirAll(dir,0700);err!=nil {t.Fatal(err)}
 path:=filepath.Join(dir,name)
 if err:=os.WriteFile(path,[]byte(strings.Repeat("x",2048)),0600);err!=nil {t.Fatal(err)}
 return path
}

func TestTriggerEventWithLeadInThroughPrebuffer(t *testing.T) {
 type seg struct {a,b float64}
 cases:=map[string]struct {segments []seg;declared float64;status string;pinned int}{
  "zero lead-in, empty ring after start or interruption":{nil,0,"none",0},
  "nonzero partial, insufficient prebuffer":{[]seg{{-5,0}},5,"partial",1},
  "nonzero full":{[]seg{{-30,-25},{-25,-20},{-20,-15},{-15,-10},{-10,-5},{-5,0}},30,"full",6},
  "gap after interruption":{[]seg{{-30,-20},{-10,0}},20,"partial",2},
 }
 for name,c:=range cases {
  t.Run(name,func(t *testing.T){
   bm:=bufferFixture(t)
   event:=bufferTestEvent("lead")
   for i,s:=range c.segments {
    path:=leadInFixtureFile(t,bm,strings.Repeat("s",i+1)+".mp4")
    bm.registerCompleted(path,event.StartTime.Add(leadSec(s.a)),event.StartTime.Add(leadSec(s.b)))
   }
   leadIn,err:=bm.TriggerEventWithLeadIn(event)
   if err!=nil {t.Fatal(err)}
   job:=<-bm.eventChan;defer bm.releaseJob(job)
   if leadIn==nil || leadIn.Status!=c.status || leadIn.DeclaredSeconds!=c.declared || leadIn.RequestedSeconds!=30 || len(job.preFiles)!=c.pinned {t.Fatalf("%+v pinned=%d",leadIn,len(job.preFiles))}
  })
 }
}

func TestTriggerEventWithLeadInKeepsAdmissionRules(t *testing.T) {
 bm:=bufferFixture(t)
 for _,duration:=range []int{0,-1,maxEventSeconds+1} {
  event:=bufferTestEvent("bad");event.Duration=duration
  if _,err:=bm.TriggerEventWithLeadIn(event);err!=errEventInvalid {t.Fatalf("duration %d: %v",duration,err)}
 }
 if _,err:=bm.TriggerEventWithLeadIn(Event{Duration:5});err!=errEventInvalid {t.Fatalf("missing id accepted: %v",err)}
 if len(bm.slots)!=0 {t.Fatal("invalid event reserved a slot")}
 for i:=0;i<eventWorkers;i++ {if _,err:=bm.TriggerEventWithLeadIn(bufferTestEvent(fmt.Sprintf("event-%d",i)));err!=nil {t.Fatal(err)}}
 if _,err:=bm.TriggerEventWithLeadIn(bufferTestEvent("one too many"));err!=errEventBusy {t.Fatalf("capacity not enforced: %v",err)}
 bm.cancel()
 for len(bm.eventChan)>0 {bm.releaseJob(<-bm.eventChan)}
 if _,err:=bm.TriggerEventWithLeadIn(bufferTestEvent("late"));err!=errEventStopped {t.Fatalf("stopped recorder accepted event: %v",err)}
}

func TestEventLeadInPersistence(t *testing.T) {
 path:=filepath.Join(t.TempDir(),"cameras.json")
 at:=time.Date(2026,11,30,0,0,0,0,time.UTC)
 n:=&NVR{cameras:map[string]*Camera{},cameraOrder:[]string{},events:[]Event{
  {ID:"with",CameraName:"A",Label:"x",StartTime:at,Duration:5,CreatedAt:at,LeadIn:&EventLeadIn{RequestedSeconds:30,DeclaredSeconds:25,Status:"partial",Basis:"declared_segment_times"}},
  {ID:"without",CameraName:"A",Label:"x",StartTime:at,Duration:5,CreatedAt:at},
 }}
 if err:=n.saveAt(path);err!=nil {t.Fatal(err)}
 raw,err:=os.ReadFile(path);if err!=nil {t.Fatal(err)}
 if strings.Count(string(raw),"lead_in")!=1 {t.Fatalf("events without lead-in must keep the old shape:\n%s",raw)}
 restored:=&NVR{};if err:=restored.loadAt(path);err!=nil {t.Fatal(err)}
 if len(restored.events)!=2 || restored.events[0].LeadIn==nil || *restored.events[0].LeadIn!=*n.events[0].LeadIn || restored.events[1].LeadIn!=nil {t.Fatalf("round trip changed events: %+v",restored.events)}
 legacy:=filepath.Join(t.TempDir(),"cameras.json")
 old:=`{"cameras":{},"camera_order":[],"events":[{"id":"e","camera_name":"A","label":"x","start_time":"2026-11-30T00:00:00Z","duration_seconds":5,"created_at":"2026-11-30T00:00:00Z"}]}`
 if err:=os.WriteFile(legacy,[]byte(old),0600);err!=nil {t.Fatal(err)}
 loaded:=&NVR{};if err:=loaded.loadAt(legacy);err!=nil || len(loaded.events)!=1 || loaded.events[0].LeadIn!=nil {t.Fatalf("legacy configuration changed: %v %+v",err,loaded.events)}
}

func TestMetadataOnlyEventHasNoLeadIn(t *testing.T) {
 m:=&mqttManager{path:filepath.Join(t.TempDir(),"mqtt.json"),settings:defaultMQTTSettings()}
 n:=&NVR{cameras:map[string]*Camera{"front":{ID:"front",Name:"Front Door"}}}
 if status,err:=m.trigger(n,func() error {return nil},"Front Door",[]byte("ON"),30,time.Now());status!=200 || err!=nil || len(n.events)!=1 || n.events[0].LeadIn!=nil {t.Fatalf("metadata-only event claimed lead-in: %d %v %+v",status,err,n.events)}
}
