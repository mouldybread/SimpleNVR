package main

import (
 "context"
 "strings"
 "testing"
)

func TestExportHTTPCopyRefusalsCarryDistinctPlanStatus(t *testing.T) {
 _,service,h,cookie:=exportHTTPFixture(t)
 for _,tc:=range []struct{name string;err error;status string}{
  {"unsafe cut",errCopyUnsafeCut,"unsafe-cut"},
  {"extension limit",&exportPlanHTTPError{422,"Nearest safe end requires 50s of extra footage, exceeding the 30-second per-end limit. Select a wider time range."},"unsafe-cut"},
  {"track profile",errPreparedMediaProfile,"profile"},
 } {
  service.plan=func(context.Context,exportCreateRequest)(exportJobRenderer,error){return nil,tc.err}
  w:=exportHTTPRequest(h,cookie,"POST",exportCreatePath,exportHTTPCreateBody)
  if w.Code!=422 || w.Header().Get("X-Export-Plan-Status")!=tc.status {t.Fatalf("%s: %d status %q",tc.name,w.Code,w.Header().Get("X-Export-Plan-Status"))}
 }
}

func TestExportHTTPTypedNotFoundCarriesNoPlanStatus(t *testing.T) {
 _,service,h,cookie:=exportHTTPFixture(t)
 service.plan=func(context.Context,exportCreateRequest)(exportJobRenderer,error){return nil,&exportPlanHTTPError{404,"Camera not found"}}
 w:=exportHTTPRequest(h,cookie,"POST",exportCreatePath,exportHTTPCreateBody)
 if w.Code!=404 || w.Header().Get("X-Export-Plan-Status")!="" {t.Fatalf("%d status %q",w.Code,w.Header().Get("X-Export-Plan-Status"))}
}

func TestExportHTTPFullTableSaysWhatHoldsTheSlots(t *testing.T) {
 _,_,h,cookie:=exportHTTPFixture(t)
 for i:=0;i<8;i++ {createHTTPExport(t,h,cookie)}
 w:=exportHTTPRequest(h,cookie,"POST",exportCreatePath,exportHTTPCreateBody)
 if w.Code!=429 || w.Header().Get("Retry-After")!="5" || !strings.Contains(w.Body.String(),"ready or still preparing") {t.Fatalf("%d %v %q",w.Code,w.Header(),w.Body.String())}
}
