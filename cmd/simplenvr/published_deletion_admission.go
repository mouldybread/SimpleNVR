package main

import (
 "context"
 "encoding/json"
 "net/http"
 "sort"
 "time"

 "golang.org/x/sys/unix"
)

type publishedDeletionTarget struct {id,dir string;camera *Camera}
type publishedDeletionOperation func(context.Context,*mediaMutationLease,string,func() error) (publishedDeleteResult,error)

// publishedDeletionSteps splits one camera's deletion into operations that each take
// the media lease on their own.
type publishedDeletionSteps func(dir string) ([]publishedDeletionOperation,error)

// deleteAllPublishedSteps is one step per day folder, oldest first, then the files
// directly in the camera directory. Deleting thousands of files can take minutes on
// slow storage. A recorder waits at most recordingFinalizeGrace for the lease to
// publish a finished file, so the lease must become free between days.
func deleteAllPublishedSteps(dir string) ([]publishedDeletionOperation,error) {
 days,err:=stampedDayNames(dir)
 if err!=nil {return nil,err}
 steps:=make([]publishedDeletionOperation,0,len(days)+1)
 for _,day:=range days {steps=append(steps,deleteAllPublishedStep(day,false))}
 return append(steps,deleteAllPublishedStep("",true)),nil
}
func deleteAllPublishedStep(day string,rootOnly bool) publishedDeletionOperation {
 return func(ctx context.Context,lease *mediaMutationLease,dir string,guard func() error) (publishedDeleteResult,error) {
  work:=newPublishedDeletionWork();work.onlyDay=day;work.rootOnly=rootOnly
  return deletePublishedLeasedWithWork(ctx,lease,dir,func(string,time.Time) bool{return true},guard,unix.Unlinkat,work)
 }
}

// Sole media-admission layer for this explicit deletion path. The operation
// borrows the lease and guard; it must not acquire media or recordingControlMu.
func deleteRegisteredPublished(ctx context.Context,n *NVR,target publishedDeletionTarget,operation publishedDeletionOperation) (publishedDeleteResult,error) {
 refused:=publishedDeleteResult{Failures:1}
 if operation==nil {return refused,errPublishedDeletionRefused}
 if err:=ctx.Err();err!=nil {return refused,err}
 if n.shuttingDown.Load() {return refused,errRecorderShuttingDown}
 lease,err:=recordingMediaOwnership.acquire(ctx);if err!=nil {return refused,err}
 defer lease.release()
 guard:=func() error {
  if err:=ctx.Err();err!=nil {return err}
  if n.shuttingDown.Load() {return errRecorderShuttingDown}
  n.mu.RLock()
  same:=n.cameras[target.id]==target.camera && target.camera!=nil && target.camera.ID==target.id && target.camera.RecordDir==target.dir
  n.mu.RUnlock()
  if !same {return errRecordingStateChanged}
  return nil
 }
 if err:=guard();err!=nil {return refused,err}
 result,err:=operation(ctx,lease,target.dir,guard)
 if err!=nil && result.Failures==0 {result.Failures=1}
 return result,err
}

// recordingControlMu is deliberately not held: it would block Stop, Start and event
// triggers until the last file is gone. Every step and every file rechecks through the
// guard that its camera is still registered, as retention cleanup does.
func serveManagedPublishedDeletion(w http.ResponseWriter,r *http.Request,n *NVR,plan publishedDeletionSteps) {
 if r.Method!=http.MethodPost {w.Header().Set("Allow","POST");http.Error(w,"Method not allowed",405);return}
 if n.shuttingDown.Load() {recordingError(w,errRecorderShuttingDown);return}
 n.mu.RLock()
 targets:=make([]publishedDeletionTarget,0,len(n.cameras))
 for id,cam:=range n.cameras {if cam!=nil {targets=append(targets,publishedDeletionTarget{id,cam.RecordDir,cam})}}
 n.mu.RUnlock()
 sort.Slice(targets,func(i,j int) bool{return targets[i].id<targets[j].id})
 var result publishedDeleteResult
 if plan==nil {result.Failures=1} else {
  for _,target:=range targets {
   if r.Context().Err()!=nil || n.shuttingDown.Load() {result.Failures++;break}
   steps,err:=plan(target.dir)
   if err!=nil {result.Failures++;continue}
   for _,step:=range steps {
    next,err:=deleteRegisteredPublished(r.Context(),n,target,step)
    result.Count+=next.Count;result.Bytes+=next.Bytes;result.Failures+=next.Failures
    if err!=nil {break}
   }
   if r.Context().Err()!=nil || n.shuttingDown.Load() {break}
  }
 }
 w.Header().Set("Content-Type","application/json")
 json.NewEncoder(w).Encode(map[string]interface{}{"success":result.Failures==0,"deleted":result.Count,"size_mb":float64(result.Bytes)/(1024*1024),"failures":result.Failures})
}
