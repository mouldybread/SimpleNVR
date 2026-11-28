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
  save:func() error {*saves++;return saveErr},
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

func TestFilesystemCeilingRefusesOtherMethods(t *testing.T) {
 for _,method:=range []string{http.MethodPut,http.MethodDelete,http.MethodPatch} {
  saves:=0
  w:=doCeilingRequest(ceilingTestDeps(nil,&saves),method,`{"max_filesystem_used_percent":90}`)
  if w.Code!=405 || w.Header().Get("Allow")!="GET, POST" || saves!=0 {t.Fatalf("%s: status %d allow %q saves %d",method,w.Code,w.Header().Get("Allow"),saves)}
 }
}
