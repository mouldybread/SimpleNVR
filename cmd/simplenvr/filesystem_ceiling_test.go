package main

import (
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func resetFilesystemCeiling(t *testing.T,value int) {
 t.Helper()
 previous:=recordingFilesystemCeiling.get()
 recordingFilesystemCeiling.set(value)
 t.Cleanup(func(){recordingFilesystemCeiling.set(previous)})
}

func newCeilingNVR() *NVR {
 return &NVR{cameras:map[string]*Camera{},cameraOrder:[]string{},events:[]Event{}}
}

func TestValidateFilesystemCeilingRange(t *testing.T) {
 for _,value:=range []int{10,11,80,94,95} {
  if err:=validateFilesystemCeiling(value);err!=nil {t.Fatalf("%d refused: %v",value,err)}
 }
 for _,value:=range []int{-1,0,9,96,100,1000000} {
  if err:=validateFilesystemCeiling(value);err==nil {t.Fatalf("%d accepted",value)}
 }
 if got:=filesystemPruneTrigger(80);got!=78 {t.Fatalf("trigger for 80 = %d",got)}
 if got:=filesystemPruneTrigger(10);got!=8 {t.Fatalf("trigger for 10 = %d",got)}
}

func TestStoredFilesystemCeiling(t *testing.T) {
 valid:=map[string]int{`{}`:80,`{"max_filesystem_used_percent":10}`:10,`{"max_filesystem_used_percent":80}`:80,`{"max_filesystem_used_percent":95}`:95}
 for raw,want:=range valid {
  got,err:=storedFilesystemCeiling([]byte(raw))
  if err!=nil || got!=want {t.Fatalf("%s = %d, %v; want %d",raw,got,err,want)}
 }
 for _,value:=range []string{`9`,`96`,`-5`,`0`,`80.5`,`"80"`,`null`,`1e1`,`true`,`[]`,`{}`} {
  raw:=`{"max_filesystem_used_percent":`+value+`}`
  if got,err:=storedFilesystemCeiling([]byte(raw));err==nil {t.Fatalf("%s accepted as %d",raw,got)}
 }
}

func TestDecodeStateChecksFilesystemCeiling(t *testing.T) {
 for _,raw:=range []string{`{"cameras":{}}`,`{"cameras":{},"max_filesystem_used_percent":55}`} {
  if _,err:=decodeState([]byte(raw));err!=nil {t.Fatalf("%s refused: %v",raw,err)}
 }
 for _,raw:=range []string{`{"cameras":{},"max_filesystem_used_percent":96}`,`{"cameras":{},"max_filesystem_used_percent":"80"}`,`{"cameras":{},"max_filesystem_used_percent":null}`} {
  if _,err:=decodeState([]byte(raw));err==nil {t.Fatalf("%s accepted",raw)}
 }
}

func TestSaveWritesFilesystemCeilingExplicitly(t *testing.T) {
 for _,value:=range []int{80,55} {
  resetFilesystemCeiling(t,value)
  path:=filepath.Join(t.TempDir(),"cameras.json")
  var written []byte
  err:=newCeilingNVR().saveAtWithWriter(path,func(target string,raw []byte) error {if target==path {written=raw};return nil})
  if err!=nil {t.Fatal(err)}
  var doc map[string]json.RawMessage
  if err=json.Unmarshal(written,&doc);err!=nil {t.Fatal(err)}
  if string(doc["max_filesystem_used_percent"])!=fmt.Sprint(value) {t.Fatalf("saved ceiling = %s; want %d",doc["max_filesystem_used_percent"],value)}
  for _,key:=range []string{"cameras","camera_order","events"} {
   if _,ok:=doc[key];!ok {t.Fatalf("top-level key %q missing",key)}
  }
 }
}

func TestFilesystemCeilingSurvivesSaveAndLoad(t *testing.T) {
 resetFilesystemCeiling(t,55)
 path:=filepath.Join(t.TempDir(),"cameras.json")
 var written []byte
 if err:=newCeilingNVR().saveAtWithWriter(path,func(target string,raw []byte) error {if target==path {written=raw};return nil});err!=nil {t.Fatal(err)}
 if err:=os.WriteFile(path,written,0600);err!=nil {t.Fatal(err)}
 recordingFilesystemCeiling.set(80)
 if err:=newCeilingNVR().loadAt(path);err!=nil {t.Fatal(err)}
 if got:=recordingFilesystemCeiling.get();got!=55 {t.Fatalf("loaded ceiling = %d; want 55",got)}
}

func TestLoadRefusesInvalidFilesystemCeiling(t *testing.T) {
 resetFilesystemCeiling(t,70)
 path:=filepath.Join(t.TempDir(),"cameras.json")
 if err:=os.WriteFile(path,[]byte(`{"cameras":{},"max_filesystem_used_percent":96}`),0600);err!=nil {t.Fatal(err)}
 if err:=newCeilingNVR().loadAt(path);err==nil {t.Fatal("invalid ceiling loaded")}
 if got:=recordingFilesystemCeiling.get();got!=70 {t.Fatalf("ceiling changed to %d after refused load",got)}
}

func ceilingTestDeps(saveErr error,saves *int) filesystemCeilingDeps {
 return filesystemCeilingDeps{
  setting:recordingFilesystemCeiling,
  read:func(string) (filesystemUsage,error) {return filesystemUsage{UsedPercent:61.26,ObservedAt:time.Date(2026,11,29,12,0,0,0,time.UTC)},nil},
  save:func(percent int) error {*saves++;if saveErr==nil {recordingFilesystemCeiling.set(percent)};return saveErr},
 }
}

func doCeilingRequest(deps filesystemCeilingDeps,method,body string) *httptest.ResponseRecorder {
 req:=httptest.NewRequest(method,"/api/storage/ceiling",strings.NewReader(body))
 w:=httptest.NewRecorder()
 serveFilesystemCeiling(w,req,deps)
 return w
}

func TestFilesystemCeilingGet(t *testing.T) {
 resetFilesystemCeiling(t,80)
 saves:=0
 w:=doCeilingRequest(ceilingTestDeps(nil,&saves),http.MethodGet,"")
 if w.Code!=200 || saves!=0 {t.Fatalf("status %d saves %d",w.Code,saves)}
 if w.Header().Get("Cache-Control")!="no-store" {t.Fatal("response is cacheable")}
 var got filesystemCeilingResponse
 if err:=json.Unmarshal(w.Body.Bytes(),&got);err!=nil {t.Fatal(err)}
 if got.Ceiling!=80 || got.Trigger!=78 || got.Used==nil || *got.Used!=61.3 || got.ObservedAt==nil {t.Fatalf("unexpected response %s",w.Body.String())}
}

func TestFilesystemCeilingGetUnknownUsage(t *testing.T) {
 resetFilesystemCeiling(t,80)
 saves:=0
 deps:=ceilingTestDeps(nil,&saves)
 deps.read=func(string) (filesystemUsage,error) {return filesystemUsage{},errFilesystemUsage}
 w:=doCeilingRequest(deps,http.MethodGet,"")
 if w.Code!=200 {t.Fatalf("status %d; unknown usage must not hide the ceiling",w.Code)}
 var raw map[string]interface{}
 if err:=json.Unmarshal(w.Body.Bytes(),&raw);err!=nil {t.Fatal(err)}
 for _,key:=range []string{"filesystem_used_percent","filesystem_observed_at"} {
  if value,ok:=raw[key];!ok || value!=nil {t.Fatalf("%s = %v; want null",key,value)}
 }
 if raw["max_filesystem_used_percent"]!=float64(80) {t.Fatalf("ceiling missing: %s",w.Body.String())}
}

func TestFilesystemCeilingPostSavesAndReturnsStoredValue(t *testing.T) {
 for _,value:=range []int{10,80,90,95} {
  resetFilesystemCeiling(t,50)
  saves:=0
  w:=doCeilingRequest(ceilingTestDeps(nil,&saves),http.MethodPost,fmt.Sprintf(`{"max_filesystem_used_percent":%d}`,value))
  if w.Code!=200 || saves!=1 {t.Fatalf("%d: status %d saves %d",value,w.Code,saves)}
  if got:=recordingFilesystemCeiling.get();got!=value {t.Fatalf("stored %d; want %d",got,value)}
  var got filesystemCeilingResponse
  if err:=json.Unmarshal(w.Body.Bytes(),&got);err!=nil {t.Fatal(err)}
  if got.Ceiling!=value || got.Trigger!=value-2 {t.Fatalf("response %s",w.Body.String())}
 }
}

func TestFilesystemCeilingPostRefusesInvalidRequests(t *testing.T) {
 bodies:=[]string{
  `{"max_filesystem_used_percent":9}`,`{"max_filesystem_used_percent":96}`,`{"max_filesystem_used_percent":80.5}`,
  `{"max_filesystem_used_percent":"80"}`,`{"max_filesystem_used_percent":null}`,`{"max_filesystem_used_percent":1e1}`,
  `{}`,`{"max_filesystem_used_percent":80,"extra":1}`,`{"max_filesystem_used_percent":80} {}`,`not json`,``,
  `{"max_filesystem_used_percent":80,"pad":"`+strings.Repeat("x",2000)+`"}`,
 }
 for _,body:=range bodies {
  resetFilesystemCeiling(t,70)
  saves:=0
  w:=doCeilingRequest(ceilingTestDeps(nil,&saves),http.MethodPost,body)
  if w.Code!=400 {t.Fatalf("%.60q: status %d",body,w.Code)}
  if saves!=0 || recordingFilesystemCeiling.get()!=70 {t.Fatalf("%.60q changed state: saves %d ceiling %d",body,saves,recordingFilesystemCeiling.get())}
 }
}

func TestFilesystemCeilingPostRestoresValueWhenSaveFails(t *testing.T) {
 resetFilesystemCeiling(t,80)
 saves:=0
 w:=doCeilingRequest(ceilingTestDeps(errors.New("disk failure"),&saves),http.MethodPost,`{"max_filesystem_used_percent":90}`)
 if w.Code!=500 || saves!=1 {t.Fatalf("status %d saves %d",w.Code,saves)}
 if got:=recordingFilesystemCeiling.get();got!=80 {t.Fatalf("ceiling = %d after failed save; want 80",got)}
 if strings.Contains(w.Body.String(),"disk failure") {t.Fatal("internal error text returned to client")}
}

func TestFilesystemCeilingPassOnlyOnChange(t *testing.T) {
 resetFilesystemCeiling(t,80)
 saves,passes:=0,0
 deps:=ceilingTestDeps(nil,&saves)
 deps.onChange=func(){passes++}
 for i,value:=range []int{80,60,60} {
  w:=doCeilingRequest(deps,http.MethodPost,fmt.Sprintf(`{"max_filesystem_used_percent":%d}`,value))
  if w.Code!=200 || saves!=i+1 || passes!=[]int{0,1,1}[i] {t.Fatalf("value=%d status=%d saves=%d passes=%d",value,w.Code,saves,passes)}
 }
}

func TestFilesystemCeilingWriteFailures(t *testing.T) {
 for _,suffix:=range []string{".bak",""} {
  resetFilesystemCeiling(t,80)
  path:=filepath.Join(t.TempDir(),"cameras.json")
  n:=newCeilingNVR()
  if err:=n.saveAt(path);err!=nil {t.Fatal(err)}
  original,err:=os.ReadFile(path)
  if err!=nil {t.Fatal(err)}
  failure:=errors.New("write failed")
  passes:=0
  deps:=filesystemCeilingDeps{setting:recordingFilesystemCeiling,onChange:func(){passes++},save:func(percent int) error {
   return n.saveAtWithCeiling(path,func(target string,raw []byte) error {
    if target==path+suffix {return failure}
    return atomicWrite(target,raw)
   },&percent)
  }}
  w:=doCeilingRequest(deps,http.MethodPost,`{"max_filesystem_used_percent":60}`)
  if w.Code!=500 || passes!=0 || recordingFilesystemCeiling.get()!=80 {t.Fatalf("failed write %q: status=%d passes=%d",suffix,w.Code,passes)}
  for _,target:=range []string{path,path+".bak"} {
   raw,err:=os.ReadFile(target)
   if suffix==".bak" && target!=path && os.IsNotExist(err) {continue}
   if err!=nil || string(raw)!=string(original) {t.Fatalf("unexpected contents of %s: %v",target,err)}
  }
 }
}

func TestFilesystemCeilingSerializedPublication(t *testing.T) {
 for _,failSync:=range []bool{false,true} {
  resetFilesystemCeiling(t,80)
  path:=filepath.Join(t.TempDir(),"cameras.json")
  n:=newCeilingNVR()
  if err:=n.saveAt(path);err!=nil {t.Fatal(err)}
  entered,release:=make(chan struct{}),make(chan struct{})
  write:=func(target string,raw []byte) error {
   if target!=path {return atomicWrite(target,raw)}
   ops:=realPersistenceWriteOps()
   ops.dirSync=func(dir *os.File) error {
    close(entered)
    <-release
    if failSync {return errors.New("directory sync failed")}
    return dir.Sync()
   }
   return atomicWriteWithOps(target,raw,ops)
  }
  proposed:=60
  result,other:=make(chan error,1),make(chan error,1)
  go func(){result<-n.saveAtWithCeiling(path,write,&proposed)}()
  select {
  case err:=<-result:t.Fatalf("save ended before directory sync: %v",err)
  case <-entered:
  }
  pending:=recordingFilesystemCeiling.get()
  go func(){other<-n.saveAt(path)}()
  close(release)
  err,otherErr:=<-result,<-other
  want:=60
  if failSync {want=80}
  if pending!=80 || (err!=nil)!=failSync || otherErr!=nil || recordingFilesystemCeiling.get()!=want {
   t.Fatalf("pending=%d save=%v other=%v final=%d",pending,err,otherErr,recordingFilesystemCeiling.get())
  }
  for target,expected:=range map[string]int{path:want,path+".bak":60} {
   raw,err:=os.ReadFile(target)
   if err!=nil {t.Fatal(err)}
   if got,err:=storedFilesystemCeiling(raw);err!=nil || got!=expected {t.Fatalf("%s: ceiling=%d err=%v want=%d",target,got,err,expected)}
  }
 }
}

func TestFilesystemComposeShutdownGrace(t *testing.T) {
 raw,err:=os.ReadFile("docs/compose/compose.yaml")
 if err!=nil {t.Fatal(err)}
 for _,line:=range strings.Split(string(raw),"\n") {
  if value,ok:=strings.CutPrefix(strings.TrimSpace(line),"stop_grace_period:");ok {
   grace,err:=time.ParseDuration(strings.TrimSpace(value))
   if err!=nil || grace<applicationShutdownGrace+15*time.Second {t.Fatalf("Compose grace %q must cover shutdown and 15s cleanup",value)}
   return
  }
 }
 t.Fatal("missing stop_grace_period")
}

func TestFilesystemCeilingRefusesOtherMethods(t *testing.T) {
 for _,method:=range []string{http.MethodPut,http.MethodDelete,http.MethodPatch} {
  saves:=0
  w:=doCeilingRequest(ceilingTestDeps(nil,&saves),method,`{"max_filesystem_used_percent":90}`)
  if w.Code!=405 || w.Header().Get("Allow")!="GET, POST" || saves!=0 {t.Fatalf("%s: status %d allow %q saves %d",method,w.Code,w.Header().Get("Allow"),saves)}
 }
}
