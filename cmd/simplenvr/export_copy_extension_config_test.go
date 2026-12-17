package main

import (
 "context"
 "errors"
 "testing"
 "time"
)

func TestCopyExtensionLimitSetting(t *testing.T) {
 env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
 got, err := loadExportJobLimits(env(nil))
 if err != nil || got.CopyMaxExtension != 30*time.Second {
  t.Fatalf("default: %v %v", got.CopyMaxExtension, err)
 }
 got, err = loadExportJobLimits(env(map[string]string{"NVR_EXPORT_COPY_MAX_EXTENSION": "2m"}))
 if err != nil || got.CopyMaxExtension != 2*time.Minute {
  t.Fatalf("2m: %v %v", got.CopyMaxExtension, err)
 }
 for _, ok := range []string{"1s", "10m"} {
  if _, err := loadExportJobLimits(env(map[string]string{"NVR_EXPORT_COPY_MAX_EXTENSION": ok})); err != nil {
   t.Fatalf("%s rejected: %v", ok, err)
  }
 }
 for _, bad := range []string{"0s", "500ms", "10m1s", "-5s", "abc", "30"} {
  if _, err := loadExportJobLimits(env(map[string]string{"NVR_EXPORT_COPY_MAX_EXTENSION": bad})); err == nil {
   t.Fatalf("accepted %q", bad)
  }
 }
}

func TestCopyExtensionLimitApplies(t *testing.T) {
 base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
 requested := exportPlan{Start: base, End: base.Add(time.Minute)}
 actual := exportPlan{Start: base.Add(-45 * time.Second), End: base.Add(time.Minute)}
 var httpErr *exportPlanHTTPError
 if err := validateCopyExtensionWithin(requested, actual, 30*time.Second); !errors.As(err, &httpErr) || httpErr.status != 422 {
  t.Fatalf("45 s accepted under a 30 s limit: %v", err)
 }
 if err := validateCopyExtensionWithin(requested, actual, time.Minute); err != nil {
  t.Fatalf("45 s refused under a 60 s limit: %v", err)
 }
 if got := copyExtensionLimit(context.Background()); got != 30*time.Second {
  t.Fatalf("default limit %v", got)
 }
 if got := copyExtensionLimit(withCopyExtensionLimit(context.Background(), 2*time.Minute)); got != 2*time.Minute {
  t.Fatalf("configured limit %v", got)
 }
}