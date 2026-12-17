package main

import (
 "context"
 "errors"
 "io"
 "testing"
 "time"
)

func evictionTestLimits(maxJobs int) exportJobLimits {
 limits:=defaultExportJobLimits();limits.MaxBytes=8;limits.TotalBytes=32;limits.MaxJobs=maxJobs;limits.MaxQueued=maxJobs;limits.Parallel=1;limits.Lifetime=time.Hour
 return limits
}

func writeOneByte(ctx context.Context,w io.Writer) error {_,err:=io.WriteString(w,"v");return err}

func TestExportJobsFullTableEvictsOldestFailedRecord(t *testing.T) {
 s:=testExportJobsWithLimits(t,evictionTestLimits(2))
 fail:=func(context.Context,io.Writer) error {return errors.New("render")}
 first,err:=s.submit("owner",fail);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,first.ID,"failed")
 second,err:=s.submit("owner",fail);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,second.ID,"failed")
 third,err:=s.submit("owner",writeOneByte);if err!=nil {t.Fatalf("failed records still block admission: %v",err)}
 awaitExportJob(t,s,third.ID,"ready")
 if _,err:=s.status("owner",first.ID);!errors.Is(err,errExportJobMissing) {t.Fatal("the oldest failed record was not the one evicted")}
 if view,err:=s.status("owner",second.ID);err!=nil || view.State!="failed" {t.Fatalf("a newer failed record was evicted: %+v %v",view,err)}
}

func TestExportJobsFullTableEvictsCanceledRecord(t *testing.T) {
 s:=testExportJobsWithLimits(t,evictionTestLimits(2))
 blocking:=func(ctx context.Context,w io.Writer) error {<-ctx.Done();return ctx.Err()}
 running,err:=s.submit("owner",blocking);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,running.ID,"preparing")
 queued,err:=s.submit("owner",blocking);if err!=nil {t.Fatal(err)}
 if err:=s.cancelJob("owner",queued.ID);err!=nil {t.Fatal(err)}
 next,err:=s.submit("owner",blocking);if err!=nil {t.Fatalf("a canceled record still blocks admission: %v",err)}
 if _,err:=s.status("owner",queued.ID);!errors.Is(err,errExportJobMissing) {t.Fatal("the canceled record was not evicted")}
 if view,err:=s.status("owner",running.ID);err!=nil || view.State!="preparing" {t.Fatalf("the running job was disturbed: %+v %v",view,err)}
 if view,err:=s.status("owner",next.ID);err!=nil || view.State!="queued" {t.Fatalf("the new job was not queued: %+v %v",view,err)}
}

func TestExportJobsEvictionNeverTakesReadyOrRunningJobs(t *testing.T) {
 s:=testExportJobsWithLimits(t,evictionTestLimits(2))
 blocking:=func(ctx context.Context,w io.Writer) error {<-ctx.Done();return ctx.Err()}
 ready,err:=s.submit("owner",writeOneByte);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,ready.ID,"ready")
 running,err:=s.submit("owner",blocking);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,running.ID,"preparing")
 if _,err:=s.submit("owner",writeOneByte);!errors.Is(err,errExportJobsBusy) {t.Fatalf("a table of ready and running jobs must return busy: %v",err)}
 if view,err:=s.status("owner",ready.ID);err!=nil || view.State!="ready" {t.Fatalf("the ready job was evicted: %+v %v",view,err)}
 if view,err:=s.status("owner",running.ID);err!=nil || view.State!="preparing" {t.Fatalf("the running job was evicted: %+v %v",view,err)}
}

func TestExportJobsEvictionWaitsForDownloadReader(t *testing.T) {
 s:=testExportJobsWithLimits(t,evictionTestLimits(1))
 job,err:=s.submit("owner",writeOneByte);if err!=nil {t.Fatal(err)};awaitExportJob(t,s,job.ID,"ready")
 reader,release,err:=s.acquire("owner",job.ID);if err!=nil {t.Fatal(err)};defer release()
 if err:=s.cancelJob("owner",job.ID);err!=nil {t.Fatal(err)}
 if _,err:=s.submit("owner",writeOneByte);!errors.Is(err,errExportJobsBusy) {t.Fatalf("a canceled record with an open download was evicted: %v",err)}
 data,err:=io.ReadAll(reader);if err!=nil || string(data)!="v" {t.Fatalf("eviction interrupted an active download: %q %v",data,err)}
 release()
 next,err:=s.submit("owner",writeOneByte);if err!=nil {t.Fatalf("the record was not evicted once its download ended: %v",err)}
 awaitExportJob(t,s,next.ID,"ready")
}
