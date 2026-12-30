package main

import (
 "crypto/sha256"
 "encoding/base64"
 "io"
 "log"
 "net/http"
 "os"
 "strings"
)

const themedLoginCSS = `
* { box-sizing: border-box; }
html { color-scheme: dark light; }
body { margin: 0; min-height: 100vh; background: #1a1a1a; color: #fff; font-family: sans-serif; display: flex; flex-direction: column; padding: 48px 20px; }
main { width: 100%; max-width: 400px; margin: auto; }
h1 { margin: 0 0 28px; text-align: center; font-size: 32px; }
.icon { width: 1em; height: 1em; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; vertical-align: -0.125em; margin-right: 0.2em; }
.login-card { background: #2a2a2a; border: 1px solid #444; border-radius: 12px; padding: 32px; box-shadow: 0 4px 20px rgba(0,0,0,.3); }
h2 { margin: 0 0 24px; text-align: center; font-size: 20px; }
label { display: block; text-align: center; color: #ccc; margin-bottom: 8px; font-size: 14px; }
input { display: block; width: 100%; min-width: 0; margin: 0 0 20px; padding: 12px; background: #333; color: #fff; border: 1px solid #555; border-radius: 6px; font: inherit; text-align: center; }
button { width: 100%; padding: 12px; background: #4CAF50; color: #fff; border: 0; border-radius: 6px; font: inherit; font-weight: 600; cursor: pointer; }
button:hover { background: #45a049; }
input:focus-visible, button:focus-visible { outline: 2px solid #4CAF50; outline-offset: 3px; }
@media (prefers-color-scheme: light) {
  body { background: #f3f4f6; color: #14181c; }
  .login-card { background: #ffffff; border-color: #b8bec6; box-shadow: 0 4px 20px rgba(0,0,0,.18); }
  label { color: #30363d; }
  input { background: #ffffff; color: #14181c; border-color: #7a818a; }
  button { background: #256b29; color: #ffffff; }
  button:hover { background: #1b5e20; }
  input:focus-visible, button:focus-visible { outline-color: #256b29; }
}
@media (max-width: 420px) { body { padding: 24px 16px; } .login-card { padding: 24px; } }
`

// The variables of logo.css, with the values of style.css.
const loginLogoCSS = `
:root { --text: #fff; --neon-1: #22d3ee; --neon-2: #c06bff; --neon-3: #ff4fd8; --neon-4: #39ff9c; }
@media (prefers-color-scheme: light) { :root { --text: #14181c; --neon-1: #0797b8; --neon-2: #8b3dff; --neon-3: #e0249f; --neon-4: #0ea968; } }
h1 .logo { display: block; margin: 0 auto .22em; font-size: clamp(90px, 18vh, 150px); }
`

const themedLoginHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SimpleNVR login</title>
<style>STYLE</style>
</head>
<body>
<main>
<h1><span class="logo" aria-hidden="true"><i></i><i></i><i></i><i></i><b></b></span>SimpleNVR</h1>
<section class="login-card" aria-labelledby="login-title">
<h2 id="login-title">Sign in</h2>
<form method="post" action="/auth/login">
<label for="username">Username</label>
<input id="username" name="username" type="text" autocomplete="username" maxlength="128" autocapitalize="none" spellcheck="false" required>
<label for="password">Password</label>
<input id="password" name="password" type="password" autocomplete="current-password" required>
<button type="submit">Sign in</button>
</form>
</section>
</main>
<script>SCRIPT</script>
</body>
</html>`

// loginPage puts the logo's files into the page, because nothing else is served before the sign-in, and returns the page
// with its policy. The policy allows exactly this style sheet and this script, by their hashes.
func loginPage(logoCSS, logoJS string) (page, policy string) {
 css := themedLoginCSS + loginLogoCSS + logoCSS
 hash := func(text string) string {
  digest := sha256.Sum256([]byte(text))
  return "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
 }
 page = strings.NewReplacer("STYLE",css,"SCRIPT",logoJS).Replace(themedLoginHTML)
 return page, "default-src 'none'; style-src " + hash(css) + "; script-src " + hash(logoJS) + "; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
}

// Only replace the public login document. Credential submission and every
// other request continue through the existing authentication middleware.
func themedLoginPage(next http.Handler) http.Handler {
 files := make([]string,2)
 for i, name := range []string{"web/static/logo.css","web/static/js/logo.js"} {
  raw, err := os.ReadFile(name)
  if err != nil { log.Printf("Sign-in page without the logo: %v",err) } // signing in still works
  files[i] = string(raw)
 }
 page, policy := loginPage(files[0],files[1])
 return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  if r.Method != http.MethodGet || r.URL.Path != "/auth/login" { next.ServeHTTP(w,r); return }
  w.Header().Set("Content-Type","text/html; charset=utf-8")
  w.Header().Set("Content-Security-Policy",policy)
  w.Header().Set("Cache-Control","no-store")
  w.Header().Set("X-Content-Type-Options","nosniff")
  w.Header().Set("Referrer-Policy","same-origin")
  io.WriteString(w,page)
 })
}
