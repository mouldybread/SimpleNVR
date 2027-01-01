package main

import (
 "context"
 "log"
 "time"
)

func cleanupEvents() { cleanupEventsFor(context.Background(),nvr) }

func cleanupEventsFor(ctx context.Context,n *NVR) {
 cleanupEventsForWithSave(ctx,n,n.save)
}

// Persistence injection keeps expiry tests isolated from the real config path.
func cleanupEventsForWithSave(ctx context.Context,n *NVR,persist func() error) {
 if ctx.Err()!=nil {return}
 bounds:=ageOffEventBounds(n)
 n.mu.Lock()
 if ctx.Err()!=nil {n.mu.Unlock();return}
 retentionMap:=make(map[string]time.Duration)
 invalidRetention:=make(map[string]bool)
 ageOff:=make(map[string]bool)
 for _,cam:=range n.cameras {
  retention,err:=cameraRetentionDuration(cam.RetentionDays)
  if err!=nil {invalidRetention[cam.Name]=true;log.Printf("Skipping invalid retention policy for camera %s",cam.ID);continue}
  // Retention 0 means no age limit. Events lack camera IDs, so any camera with that
  // name and no age limit keeps the name's events from expiring by age. They go
  // with the footage instead, see ageOffEventBounds.
  if cam.RetentionDays==0 {ageOff[cam.Name]=true;continue}
  // Events lack camera IDs. Do not choose a shorter policy based on map
  // iteration order when several registered cameras share the same name.
  if retention>retentionMap[cam.Name] {retentionMap[cam.Name]=retention}
 }
 now:=time.Now().UTC()
 var validEvents []Event
 deletedCount:=0
 excess:=make(map[string]int)
 for name:=range ageOff {if bounds[name].noFootage {excess[name]=-maxEventsWithoutFootage}}
 for _,event:=range n.events {if _,counted:=excess[event.CameraName];counted {excess[event.CameraName]++}}
 for _,event:=range n.events {
  if ctx.Err()!=nil {n.mu.Unlock();return}
  // An invalid policy is not equivalent to a missing camera. Preserve its
  // events, including ambiguous names shared with another camera.
  if invalidRetention[event.CameraName] {validEvents=append(validEvents,event);continue}
  if ageOff[event.CameraName] {
   // n.events is in the order of arrival, so the first ones are the oldest.
   if excess[event.CameraName]>0 {excess[event.CameraName]--;deletedCount++;continue}
   if event.StartTime.Before(bounds[event.CameraName].oldestDay) {deletedCount++;continue}
   validEvents=append(validEvents,event);continue
  }
  retention,exists:=retentionMap[event.CameraName]
  if !exists || event.StartTime.Before(now.Add(-retention)) {deletedCount++;continue}
  validEvents=append(validEvents,event)
 }
 eventsChanged:=len(validEvents)!=len(n.events)
 n.events=validEvents
 if eventsChanged {n.eventRevision++}
 n.mu.Unlock()
 if eventsChanged {
  log.Printf("Cleaned up %d old/orphaned events from memory",deletedCount)
  if err:=persist();err!=nil {log.Printf("Failed to save events after cleanup: %v",err)}
 }
}

// A camera without an age limit can still lose its oldest days to the disk limit.
// Its events are kept for as long as there is footage from their day. A name whose
// cameras have no footage at all keeps its newest events up to this number.
const maxEventsWithoutFootage=10000

type eventBound struct {oldestDay time.Time;noFootage bool}

// The result has an entry for every name that has a camera without an age limit. A
// zero entry keeps every event: it means that a folder could not be read. The
// folders are read without holding NVR.mu.
func ageOffEventBounds(n *NVR) map[string]eventBound {
 bounds:=make(map[string]eventBound)
 dirs:=make(map[string][]string)
 n.mu.RLock()
 for _,cam:=range n.cameras {if cam.RetentionDays==0 {bounds[cam.Name]=eventBound{}}}
 for _,cam:=range n.cameras {if _,wanted:=bounds[cam.Name];wanted {dirs[cam.Name]=append(dirs[cam.Name],cam.RecordDir)}}
 n.mu.RUnlock()
 for name,list:=range dirs {
  oldest,readable:="",true
  for _,dir:=range list {
   days,err:=stampedDayNames(dir)
   if err!=nil {readable=false;break}
   if len(days)>0 && (oldest=="" || days[0]<oldest) {oldest=days[0]}
  }
  if !readable {continue}
  if oldest=="" {bounds[name]=eventBound{noFootage:true};continue}
  if day,err:=time.Parse(stampDayLayout,oldest);err==nil {bounds[name]=eventBound{oldestDay:day}}
 }
 return bounds
}

func cleanupRoutine(ctx context.Context,n *NVR) {
 ticker:=time.NewTicker(5*time.Minute);defer ticker.Stop()
 log.Println("Cleanup routine started")
 runCleanupTicks(ctx,n,ticker.C)
}

func runCleanupTicks(ctx context.Context,n *NVR,ticks <-chan time.Time) {
 for {
  select {
  case <-ctx.Done():return
  case _,ok:=<-ticks:
   if !ok || ctx.Err()!=nil {return}
   cleanupEventsFor(ctx,n)
   if ctx.Err()!=nil {return}
   for _,target:=range snapshotRetentionCleanup(n) {
    if ctx.Err()!=nil {return}
    cleanupRetentionSnapshot(ctx,n,target)
   }
  }
 }
}
