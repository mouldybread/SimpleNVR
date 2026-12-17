package main

import (
 "context"
 "fmt"
 "time"
)

const (
 defaultCopyRangeExtension = 30 * time.Second
 minCopyRangeExtension     = time.Second
 maxCopyRangeExtension     = 10 * time.Minute
)

type copyExtensionLimitKey struct{}

// withCopyExtensionLimit carries the configured per-end Copy extension limit to the planner.
func withCopyExtensionLimit(ctx context.Context, limit time.Duration) context.Context {
 return context.WithValue(ctx, copyExtensionLimitKey{}, limit)
}

// copyExtensionLimit is the limit on ctx, or the default when none was set.
func copyExtensionLimit(ctx context.Context) time.Duration {
 if limit, ok := ctx.Value(copyExtensionLimitKey{}).(time.Duration); ok && limit > 0 {
  return limit
 }
 return defaultCopyRangeExtension
}

func validateCopyExtension(requested, actual exportPlan) error {
 return validateCopyExtensionWithin(requested, actual, defaultCopyRangeExtension)
}

func copyLimitLabel(limit time.Duration) string {
 if limit%time.Second == 0 {
  return fmt.Sprintf("%d-second", int(limit/time.Second))
 }
 return limit.String()
}

func validateCopyExtensionWithin(requested, actual exportPlan, limit time.Duration) error {
 if !requested.End.After(requested.Start) || !actual.End.After(actual.Start) || actual.Start.After(requested.Start) || actual.End.Before(requested.End) {
  return errExportPlanInvalid
 }
 for _, edge := range []struct {
  name  string
  extra time.Duration
 }{
  {"start", requested.Start.Sub(actual.Start)},
  {"end", actual.End.Sub(requested.End)},
 } {
  if edge.extra > limit {
   return &exportPlanHTTPError{422, fmt.Sprintf("Copy cannot cut this range safely: the nearest safe %s is %s beyond the selected range, past the %s per-end limit. Accurate can export the exact range.", edge.name, edge.extra.Round(time.Second), copyLimitLabel(limit))}
  }
 }
 return nil
}