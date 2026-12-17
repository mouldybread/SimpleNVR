package main

import (
 "context"
 "errors"
 "strings"
 "testing"
 "time"
)

func overLimitExtension(t *testing.T) error {
 t.Helper()
 base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
 requested := exportPlan{Start: base, End: base.Add(time.Minute)}
 actual := exportPlan{Start: base.Add(-45 * time.Second), End: base.Add(time.Minute)}
 return validateCopyExtensionWithin(requested, actual, 30*time.Second)
}

func TestCopyExtensionRefusalNamesDistanceLimitAndAccurate(t *testing.T) {
 var httpErr *exportPlanHTTPError
 if err := overLimitExtension(t); !errors.As(err, &httpErr) {
  t.Fatalf("not a typed refusal: %v", err)
 }
 for _, want := range []string{"start", "45s", "30-second", "Accurate"} {
  if !strings.Contains(httpErr.message, want) {
   t.Fatalf("message lacks %q: %s", want, httpErr.message)
  }
 }
 if strings.Contains(httpErr.message, "wider") {
  t.Fatalf("message still advises a wider range: %s", httpErr.message)
 }
}

func TestExportHTTPRefusalAdviceMatchesReason(t *testing.T) {
 _, service, h, cookie := exportHTTPFixture(t)
 for _, tc := range []struct {
  name     string
  err      error
  accurate bool
 }{
  {"extension limit", overLimitExtension(t), true},
  {"unsafe cut", errCopyUnsafeCut, true},
  {"track profile", errPreparedMediaProfile, false},
 } {
  tc := tc
  service.plan = func(context.Context, exportCreateRequest) (exportJobRenderer, error) { return nil, tc.err }
  w := exportHTTPRequest(h, cookie, "POST", exportCreatePath, exportHTTPCreateBody)
  if w.Code != 422 {
   t.Fatalf("%s: status %d", tc.name, w.Code)
  }
  if got := strings.Contains(w.Body.String(), "Accurate"); got != tc.accurate {
   t.Fatalf("%s: mentions Accurate=%v, want %v: %q", tc.name, got, tc.accurate, w.Body.String())
  }
 }
}