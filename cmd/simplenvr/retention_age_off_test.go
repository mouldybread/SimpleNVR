package main

import (
 "context"
 "encoding/json"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func retentionBody(body string) *httptest.ResponseRecorder {return httptest.NewRecorder()}

func TestRetentionRequestDecoding(t *testing.T) {
 for _,tc:=range []struct{body string;days int}{
  {`{"id":"a","retention_days":0}`,0},
  {`{"id":"a","retention_days":1}`,1},
  {`{"id":"a","retention_days":365}`,365},
  {`{"retention_days":0}`,0},
 } {
  _,days,err:=decodeRetentionRequest(httptest.NewRequest("POST","/retention",strings.NewReader(tc.body)))
  if err!=nil || days!=tc.days {t.Fatalf("%s = %d, %v; want %d",tc.body,days,err,tc.days)}
 }
 for _,body:=range []string{
  `{"id":"a"}`,`{}`,`{"id":"a","retention_days":null}`,`{"id":"a","retention_days":"7"}`,
  `{"id":"a","retention_days":1.5}`,`{"id":"a","retention_days":-1}`,`{"id":"a","retention_days":366}`,
  `not json`,``,
 } {
  if _,days,err:=decodeRetentionRequest(httptest.NewRequest("POST","/retention",strings.NewReader(body)));err==nil {t.Fatalf("%q accepted as %d",body,days)}
 }
}

func TestRetentionHandlersRequireRetentionDays(t *testing.T) {
 old:=nvr
 nvr=&NVR{cameras:map[string]*Camera{"a":{ID:"a",RetentionDays:7},"b":{ID:"b",RetentionDays:14}}}
 t.Cleanup(func(){nvr=old})
 for _,body:=range []string{`{"id":"a"}`,`{}`,`{"id":"a","retention_days":null}`,`{"id":"a","retention_days":"0"}`,`{"id":"a","retention_days":0.5}`} {
  for name,handler:=range map[string]func(*httptest.ResponseRecorder){
   "single":func(w *httptest.ResponseRecorder){updateRetentionHandler(w,httptest.NewRequest("POST","/retention",strings.NewReader(body)))},
   "all":func(w *httptest.ResponseRecorder){updateRetentionAllHandler(w,httptest.NewRequest("POST","/retention",strings.NewReader(body)))},
  } {
   w:=httptest.NewRecorder();handler(w)
   if w.Code!=400 {t.Fatalf("%s %s: status %d",name,body,w.Code)}
   if nvr.cameras["a"].RetentionDays!=7 || nvr.cameras["b"].RetentionDays!=14 {t.Fatalf("%s %s: rejected request changed retention",name,body)}
  }
 }
}

func TestRetentionSettersAcceptZeroAndRejectOutOfRange(t *testing.T) {
 n:=&NVR{cameras:map[string]*Camera{"a":{ID:"a",RetentionDays:7},"b":{ID:"b",RetentionDays:14}}}
 for _,days:=range []int{0,1,365} {
  if err:=setCameraRetention(n,"a",days);err!=nil || n.cameras["a"].RetentionDays!=days {t.Fatalf("single %d: %v",days,err)}
  if err:=setAllCameraRetention(n,days);err!=nil || n.cameras["a"].RetentionDays!=days || n.cameras["b"].RetentionDays!=days {t.Fatalf("all %d: %v",days,err)}
 }
 n.cameras["a"].RetentionDays,n.cameras["b"].RetentionDays=7,14
 for _,days:=range []int{-1,366,106752} {
  if err:=setCameraRetention(n,"a",days);err==nil {t.Fatalf("single %d accepted",days)}
  if err:=setAllCameraRetention(n,days);err==nil {t.Fatalf("all %d accepted",days)}
 }
 if n.cameras["a"].RetentionDays!=7 || n.cameras["b"].RetentionDays!=14 {t.Fatal("rejected setter changed retention")}
}

func TestAgeOffCameraIsNotACleanupTarget(t *testing.T) {
 n:=&NVR{cameras:map[string]*Camera{"off":{ID:"off",RetentionDays:0},"on":{ID:"on",RetentionDays:7}}}
 targets:=snapshotRetentionCleanup(n)
 if len(targets)!=1 || targets[0].id!="on" {t.Fatalf("targets = %+v",targets)}
}

func TestAgeOffNeverDeletesPublishedMedia(t *testing.T) {
 offDir,onDir:=t.TempDir(),t.TempDir()
 offMedia:=filepath.Join(offDir,"20000101_000000_old.mp4")
 onMedia:=filepath.Join(onDir,"20000101_000000_old.mp4")
 putCleanupFixture(t,offMedia,"published")
 putCleanupFixture(t,onMedia,"published")
 n:=&NVR{cameras:map[string]*Camera{
  "off":{ID:"off",Name:"Off",RecordDir:offDir,RetentionDays:0},
  "on":{ID:"on",Name:"On",RecordDir:onDir,RetentionDays:1},
 }}
 ticks:=make(chan time.Time,1);ticks<-time.Now();close(ticks)
 runCleanupTicks(context.Background(),n,ticks)
 if _,err:=os.Stat(offMedia);err!=nil {t.Fatalf("age-off camera lost media: %v",err)}
 if _,err:=os.Stat(onMedia);err==nil {t.Fatal("control camera with a one-day limit kept expired media")}
}

func TestAgeOffKeepsEventsForEverySharedName(t *testing.T) {
 old:=time.Now().Add(-400*24*time.Hour)
 for _,days:=range [][]int{{0,1},{1,0},{0,0},{0,365}} {
  n:=&NVR{cameras:map[string]*Camera{
   "a":{ID:"a",Name:"Shared",RetentionDays:days[0]},
   "b":{ID:"b",Name:"Shared",RetentionDays:days[1]},
   "c":{ID:"c",Name:"Aged",RetentionDays:1},
  },events:[]Event{
   {ID:"shared",CameraName:"Shared",StartTime:old},
   {ID:"aged",CameraName:"Aged",StartTime:old},
   {ID:"orphan",CameraName:"Missing",StartTime:time.Now()},
  }}
  saved:=0
  cleanupEventsForWithSave(context.Background(),n,func() error {saved++;return nil})
  if len(n.events)!=1 || n.events[0].ID!="shared" || saved!=1 {t.Fatalf("%v: events = %+v, saves = %d",days,n.events,saved)}
 }
}

func TestAgeOffInvalidNeighborStillPreservesEvents(t *testing.T) {
 n:=&NVR{cameras:map[string]*Camera{"a":{ID:"a",Name:"Shared",RetentionDays:0},"b":{ID:"b",Name:"Shared",RetentionDays:-1}},events:[]Event{{ID:"keep",CameraName:"Shared",StartTime:time.Date(2000,1,1,0,0,0,0,time.UTC)}}}
 saved:=0
 cleanupEventsForWithSave(context.Background(),n,func() error {saved++;return nil})
 if len(n.events)!=1 || saved!=0 {t.Fatal("invalid policy did not fail closed")}
}

func TestZeroRetentionRoundTripsThroughSaveAndLoad(t *testing.T) {
 for _,days:=range []int{0,1,365} {
  raw,cam:=retentionStateFixture(t,days)
  path:=filepath.Join(t.TempDir(),"cameras.json")
  if err:=os.WriteFile(path,raw,0600);err!=nil {t.Fatal(err)}
  n:=&NVR{cameras:map[string]*Camera{},cameraOrder:[]string{}}
  if err:=n.loadAt(path);err!=nil {t.Fatalf("load %d: %v",days,err)}
  if got:=n.cameras[cam.ID];got==nil || got.RetentionDays!=days {t.Fatalf("loaded retention for %d = %+v",days,got)}
  var written []byte
  if err:=n.saveAtWithWriter(path,func(target string,data []byte) error {if target==path {written=data};return nil});err!=nil {t.Fatalf("save %d: %v",days,err)}
  var saved struct {Cameras map[string]struct {Days *int `json:"retention_days"`} `json:"cameras"`}
  if err:=json.Unmarshal(written,&saved);err!=nil {t.Fatal(err)}
  if got:=saved.Cameras[cam.ID].Days;got==nil || *got!=days {t.Fatalf("saved file lost retention %d: %s",days,written)}
 }
}

func itoa(value int) string {
 if value==0 {return "0"}
 digits:=""
 for value>0 {digits=string(rune('0'+value%10))+digits;value/=10}
 return digits
}

func TestAgeOffAndCeilingEachActOnlyUnderTheirOwnRule(t *testing.T) {
 // Age cleanup acts on a camera with a limit and never on one without, whatever the
 // filesystem ceiling says; ceiling pruning acts on usage alone, whatever the age limit.
 // Retention keeps names shorter than 15 characters, so the old recording needs a
 // full stamped name to be due for age cleanup.
 const oldFile="20000101_000000_old.mp4"
 f:=newPruneFixture(t,"limited","unlimited")
 f.n.cameras["limited"].RetentionDays=1
 f.n.cameras["unlimited"].RetentionDays=0
 f.fs.setUsed(10)
 oldDay:="20000101"
 for _,id:=range []string{"limited","unlimited"} {
  f.file(id,oldDay+"/"+oldFile)
  f.file(id,"20300101/new.mp4")
 }
 // Below the trigger, ceiling pruning does nothing.
 f.p.runPass(context.Background())
 for _,id:=range []string{"limited","unlimited"} {f.mustExist(id,oldDay+"/"+oldFile)}
 // Age cleanup removes only the limited camera's expired day.
 ticks:=make(chan time.Time,1);ticks<-time.Now();close(ticks)
 runCleanupTicks(context.Background(),f.n,ticks)
 f.mustBeGone("limited",oldDay)
 f.mustExist("unlimited",oldDay+"/"+oldFile)
 f.mustExist("limited","20300101/new.mp4")
 // At the trigger, ceiling pruning removes the unlimited camera's oldest day.
 f.fs.setUsed(85)
 f.p.runPass(context.Background())
 f.mustBeGone("unlimited",oldDay)
 f.mustExist("unlimited","20300101/new.mp4")
}
