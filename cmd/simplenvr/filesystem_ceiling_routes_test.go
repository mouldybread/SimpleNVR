package main

import (
 "net/http"
 "net/http/httptest"
 "net/url"
 "strings"
 "testing"
)

func httpHandlerRecording(reached *[]string) http.Handler {
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
  *reached=append(*reached,r.Method+" "+r.URL.Path)
  w.WriteHeader(204)
 })
}

func TestMethodPolicy(t *testing.T) {
 for _,c:=range []struct{path,method,allow string;ok bool}{
  {"/api/storage/ceiling","GET","GET, HEAD, POST",true},
  {"/api/storage/ceiling","HEAD","GET, HEAD, POST",true},
  {"/api/storage/ceiling","POST","GET, HEAD, POST",true},
  {"/api/storage/ceiling","PUT","GET, HEAD, POST",false},
  {"/api/storage/ceiling","DELETE","GET, HEAD, POST",false},
  {"/api/cameras/delete-all","POST","POST",true},
  {"/api/cameras/delete-all","GET","POST",false},
  {"/api/cameras/update-retention","GET","POST",false},
  {"/api/cameras","GET","GET, HEAD",true},
  {"/api/cameras","POST","GET, HEAD",false},
  {"/api/storage/status","POST","GET, HEAD",false},
 } {
  allow,ok:=methodPolicy(c.path,c.method)
  if allow!=c.allow || ok!=c.ok {t.Fatalf("%s %s = %q, %v; want %q, %v",c.method,c.path,allow,ok,c.allow,c.ok)}
 }
}

func TestFilesystemCeilingPathIsATrackedMutation(t *testing.T) {
 if !mutationPaths[filesystemCeilingPath] {t.Fatal("the shutdown gate would not wait for an in-flight ceiling save")}
 if !readWriteMutationPaths[filesystemCeilingPath] {t.Fatal("the auth layer would reject the ceiling read")}
 for path:=range readWriteMutationPaths {
  if !mutationPaths[path] {t.Fatalf("%s is read-write but not a tracked mutation",path)}
 }
}

// The CP3 handler tests called the handler directly and never saw the auth layer, which
// rejected every POST with 405. This sends the route through the real auth handler.
func TestFilesystemCeilingRouteThroughRealAuth(t *testing.T) {
 a,_:=authFixture(t)
 var reached []string
 handler:=a.Handler(httpHandlerRecording(&reached))
 form:=url.Values{"username":{"admin"},"password":{"correct horse battery staple"}}
 login:=httptest.NewRequest("POST","https://nvr.test/auth/login",strings.NewReader(form.Encode()))
 login.Header.Set("Content-Type","application/x-www-form-urlencoded")
 loginResponse:=httptest.NewRecorder();handler.ServeHTTP(loginResponse,login)
 if loginResponse.Code!=303 {t.Fatalf("login: %d",loginResponse.Code)}
 cookies:=loginResponse.Result().Cookies()
 if len(cookies)==0 {t.Fatal("no session cookie")}
 request:=func(method,origin string,withCookie bool) *httptest.ResponseRecorder {
  r:=httptest.NewRequest(method,"https://nvr.test"+filesystemCeilingPath,strings.NewReader(`{"max_filesystem_used_percent":90}`))
  if withCookie {r.AddCookie(cookies[0])}
  if origin!="" {r.Header.Set("Origin",origin)}
  w:=httptest.NewRecorder();handler.ServeHTTP(w,r);return w
 }
 for _,method:=range []string{"GET","HEAD"} {
  if w:=request(method,"",true);w.Code!=204 {t.Fatalf("%s with a session: %d",method,w.Code)}
 }
 if w:=request("POST","https://nvr.test",true);w.Code!=204 {t.Fatalf("POST with a session: %d",w.Code)}
 for _,method:=range []string{"PUT","DELETE","PATCH"} {
  w:=request(method,"https://nvr.test",true)
  if w.Code!=405 || w.Header().Get("Allow")!="GET, HEAD, POST" {t.Fatalf("%s: %d allow %q",method,w.Code,w.Header().Get("Allow"))}
 }
 if w:=request("POST","https://evil.invalid",true);w.Code!=403 {t.Fatalf("cross-origin POST: %d",w.Code)}
 if w:=request("GET","",false);w.Code!=401 {t.Fatalf("unauthenticated GET: %d",w.Code)}
 if w:=request("POST","https://nvr.test",false);w.Code!=401 {t.Fatalf("unauthenticated POST: %d",w.Code)}
 want:="GET /api/storage/ceiling,HEAD /api/storage/ceiling,POST /api/storage/ceiling"
 if got:=strings.Join(reached,",");got!=want {t.Fatalf("requests that reached the handler = %q; want %q",got,want)}
}
