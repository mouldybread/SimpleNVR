package main

import (
 "crypto/sha256"
 "encoding/base64"
 "math"
 "net/http"
 "net/http/httptest"
 "os"
 "regexp"
 "strconv"
 "strings"
 "testing"
)

func TestThemedLoginDocumentAndPolicy(t *testing.T) {
 handler := themedLoginPage(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) { t.Fatal("login GET reached downstream") }))
 w := httptest.NewRecorder()
 handler.ServeHTTP(w,httptest.NewRequest("GET","https://nvr.test/auth/login",nil))
 if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" { t.Fatalf("unexpected response: %d %v",w.Code,w.Header()) }
 body := w.Body.String()
 for _, fragment := range []string{"SimpleNVR", `class="login-card"`, `method="post" action="/auth/login"`, `for="username"`, `for="password"`, `name="username"`, `name="password"`, `autocomplete="username"`, `autocomplete="current-password"`, `type="password"`, `type="submit"`, "#1a1a1a", "#2a2a2a", "#4CAF50", `<span class="logo" aria-hidden="true">`, ".logo i::before", "pullLogoGlow"} {
  if !strings.Contains(body,fragment) { t.Errorf("missing %q",fragment) }
 }
 // Nothing is loaded, and the only style sheet and the only script are the ones the policy names by their hashes.
 if strings.Count(body,"<style") != 1 || strings.Count(body,"<script") != 1 || strings.Contains(body,"/static/") || strings.Contains(body," src=") || strings.Contains(body,"style=") { t.Fatal("login needs something its policy does not allow") }
 hash := func(tag string) string {
  _, rest, _ := strings.Cut(body,"<"+tag+">")
  text, _, ok := strings.Cut(rest,"</"+tag+">")
  if !ok || text == "" { t.Fatalf("no %s in the page",tag) }
  digest := sha256.Sum256([]byte(text))
  return "'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'"
 }
 policy := w.Header().Get("Content-Security-Policy")
 want := "default-src 'none'; style-src "+hash("style")+"; script-src "+hash("script")+"; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
 if policy != want { t.Errorf("policy %q, want %q",policy,want) }
 if strings.Contains(policy,"unsafe-inline") { t.Fatal("inline content must use a hash") }
}

// The sign-in page has its own copy of the logo's colours, because style.css is not served before the sign-in.
func TestLoginLogoColoursMatchTheInterface(t *testing.T) {
 raw, err := os.ReadFile("web/static/style.css")
 if err != nil { t.Fatal(err) }
 found := regexp.MustCompile(`--neon-\d: #[0-9a-f]{6};`).FindAllString(loginLogoCSS,-1)
 if len(found) != 8 { t.Fatalf("%d colours, want 4 dark and 4 light",len(found)) }
 for _, rule := range found { if !strings.Contains(string(raw),rule) { t.Errorf("style.css has no %q",rule) } }
}

func TestThemedLoginFollowsSystemSetting(t *testing.T) {
 css := themedLoginCSS
 page, _ := loginPage("","")
 if !strings.Contains(css,"html { color-scheme: dark light; }") { t.Error("the login page must declare both colour schemes") }
 marker := "@media (prefers-color-scheme: light) {"
 start := strings.Index(css,marker)
 if start < 0 { t.Fatal("missing light colour scheme block") }
 dark, light := css[:start], css[start:]
 for _, rule := range []string{"background: #1a1a1a; color: #fff;", "background: #2a2a2a; border: 1px solid #444;", "background: #333; color: #fff; border: 1px solid #555;", "background: #4CAF50; color: #fff;", "button:hover { background: #45a049; }", "outline: 2px solid #4CAF50;"} {
  if !strings.Contains(dark,rule) { t.Errorf("dark rule changed or moved: %q",rule) }
 }
 for name, page := range map[string]string{"login": page, "setup": firstRunHTML} {
  if !strings.Contains(page,marker) { t.Errorf("%s page has no light colour scheme block",name) }
 }
 for _, pair := range []struct{name, foreground, background string; need float64}{
  {"text on page", "#14181c", "#f3f4f6", 4.5},
  {"label on card", "#30363d", "#ffffff", 4.5},
  {"input text", "#14181c", "#ffffff", 4.5},
  {"button text", "#ffffff", "#256b29", 4.5},
  {"button text on hover", "#ffffff", "#1b5e20", 4.5},
  {"input border", "#7a818a", "#ffffff", 3},
  {"focus ring on page", "#256b29", "#f3f4f6", 3},
  {"focus ring on card", "#256b29", "#ffffff", 3},
 } {
  if !strings.Contains(light,pair.foreground) || !strings.Contains(light,pair.background) { t.Errorf("%s: %s or %s is not in the light block",pair.name,pair.foreground,pair.background) }
  if ratio := contrastRatio(t,pair.foreground,pair.background); ratio < pair.need { t.Errorf("%s: contrast %.2f is below %.1f",pair.name,ratio,pair.need) }
 }
}

func relativeLuminance(t *testing.T, hex string) float64 {
 t.Helper()
 value, err := strconv.ParseUint(strings.TrimPrefix(hex,"#"),16,32)
 if err != nil || len(hex) != 7 { t.Fatalf("bad colour %q",hex) }
 channel := func(shift uint) float64 {
  c := float64((value>>shift)&0xff) / 255
  if c <= 0.03928 { return c / 12.92 }
  return math.Pow((c+0.055)/1.055,2.4)
 }
 return 0.2126*channel(16) + 0.7152*channel(8) + 0.0722*channel(0)
}

func contrastRatio(t *testing.T, a, b string) float64 {
 t.Helper()
 la, lb := relativeLuminance(t,a), relativeLuminance(t,b)
 if la < lb { la, lb = lb, la }
 return (la+0.05)/(lb+0.05)
}

func TestThemedLoginPassesOtherRequestsThrough(t *testing.T) {
 for _, tc := range []struct{method,path string}{{"POST","/auth/login"},{"PUT","/auth/login"},{"GET","/auth/logout"},{"GET","/"},{"GET","/api/cameras"},{"GET","/auth/session"}} {
  t.Run(tc.method+tc.path,func(t *testing.T) {
   called := false
   handler := themedLoginPage(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) { called=true; w.WriteHeader(418) }))
   w := httptest.NewRecorder()
   handler.ServeHTTP(w,httptest.NewRequest(tc.method,"https://nvr.test"+tc.path,nil))
   if !called || w.Code != 418 { t.Fatal("request did not reach authentication middleware") }
  })
 }
}
