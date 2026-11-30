package main

import (
 "net/http/httptest"
 "os"
 "path/filepath"
 "testing"
)

// mqtt.json holds the broker password. It sits beside cameras.json in the
// recordings root and must never be reachable through the media route.
func TestMQTTSettingsFileIsNotServedAsMedia(t *testing.T) {
 root:=t.TempDir()
 for _,name:=range []string{"mqtt.json","mqtt.json.tmp"} {
  if err:=os.WriteFile(filepath.Join(root,name),[]byte(`{"password":"secret"}`),0600);err!=nil {t.Fatal(err)}
 }
 n:=&NVR{cameras:map[string]*Camera{}}
 for _,path:=range []string{"/recordings/mqtt.json","/recordings/mqtt.json.tmp","/recordings/a/mqtt.json"} {
  w:=httptest.NewRecorder()
  servePrivateRecordingAt(w,httptest.NewRequest("GET",path,nil),n,root)
  if w.Code!=404 || w.Body.Len()>0 && w.Body.String()!="404 page not found\n" {t.Fatalf("%s exposed: %d %q",path,w.Code,w.Body.String())}
 }
}

// Orphan cleanup only considers directories, so root-level files are untouched.
func TestOrphanCleanupLeavesMQTTSettingsFile(t *testing.T) {
 root:=t.TempDir()
 path:=filepath.Join(root,"mqtt.json")
 if err:=os.WriteFile(path,[]byte("{}"),0600);err!=nil {t.Fatal(err)}
 if _,err:=cleanupOrphanedAt(root,map[string]bool{});err!=nil {t.Fatal(err)}
 if _,err:=os.Stat(path);err!=nil {t.Fatalf("settings file removed by orphan cleanup: %v",err)}
}
