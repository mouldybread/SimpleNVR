package main

import (
 "context"
 "errors"
 "io"
 "log"
 "os"
 "path/filepath"
 "sort"
 "sync"
 "time"

 "golang.org/x/sys/unix"
)

// Filesystem pruning (issue #14, CP4). A separate job, not part of retention cleanup.
// When the recordings filesystem is at or above the ceiling minus 2 points it removes
// the oldest day that still has published MP4 files from each camera, one day per
// camera per pass, never the newest day folder. Unfinished recordings and event
// working files that are not newer go with it. Deletion runs under the shared media
// lease and the published deletion engine, in the lock order media ownership,
// retentionPolicyMu, NVR.mu. Footage deleted here is not recoverable.

// An increase of available bytes smaller than this is treated as no effect.
const pruneMinGainBytes uint64 = 1<<20

// The first pass is one interval after startup, like the usage monitor.
const filesystemPruneInterval = 5*time.Minute

type pruneTarget struct {
 id,name,dir string
 camera *Camera
}

type pruneDayResult struct {
 cameraID,cameraName,day string
 result publishedDeleteResult
 leftovers leftoverResult
 err error
}

type pruneDayKey struct{name,day string}

type filesystemPruner struct {
 n *NVR
 root string
 ceiling *filesystemCeilingSetting
 read func(string) (filesystemUsage,error)
 persist func() error
 unlink func(int,string,int) error
 interval time.Duration
 requests chan struct{}

 passMu sync.Mutex

 mu sync.Mutex
 guardActive bool
 guardBaseline uint64
 guardDeleted uint64
 notMet bool
 notMetCeiling int
}

func newFilesystemPruner(n *NVR,ceiling *filesystemCeilingSetting,read func(string) (filesystemUsage,error),persist func() error) *filesystemPruner {
 return &filesystemPruner{n:n,root:recordingsRoot,ceiling:ceiling,read:read,persist:persist,unlink:unix.Unlinkat,interval:filesystemPruneInterval,requests:make(chan struct{},1)}
}

var recordingFilesystemPruner=newFilesystemPruner(nvr,recordingFilesystemCeiling,readFilesystemUsage,func() error {return nvr.save()})

// requestPass asks the running job for a pass soon, for example after the ceiling
// changed. It never blocks and never deletes by itself. It does not re-arm the
// ceiling-not-met message: that message is logged once per ceiling value.
func (p *filesystemPruner) requestPass() {
 select {case p.requests<-struct{}{}:default:}
}

// Run blocks until ctx is canceled. Start it with shutdownGate.startBackgroundJob so
// shutdown cancels and joins it before final persistence.
func (p *filesystemPruner) Run(ctx context.Context) {
 ticker:=time.NewTicker(p.interval)
 defer ticker.Stop()
 log.Println("Filesystem pruner started")
 p.run(ctx,ticker.C)
}

func (p *filesystemPruner) run(ctx context.Context,ticks <-chan time.Time) {
 for {
  select {
  case <-ctx.Done():
   return
  case _,ok:=<-ticks:
   if !ok || ctx.Err()!=nil {return}
   p.runPass(ctx)
  case <-p.requests:
   if ctx.Err()!=nil {return}
   p.runPass(ctx)
  }
 }
}

func (p *filesystemPruner) snapshot() []pruneTarget {
 p.n.mu.RLock();defer p.n.mu.RUnlock()
 targets:=make([]pruneTarget,0,len(p.n.cameras))
 for id,cam:=range p.n.cameras {
  if cam!=nil {targets=append(targets,pruneTarget{id:id,name:cam.Name,dir:cam.RecordDir,camera:cam})}
 }
 sort.Slice(targets,func(i,j int) bool {return targets[i].id<targets[j].id})
 return targets
}

// The guard borrows no lock: it takes NVR.mu briefly for the registry check only.
func (p *filesystemPruner) guardFor(ctx context.Context,t pruneTarget) func() error {
 return func() error {
  if err:=ctx.Err();err!=nil {return err}
  if p.n.shuttingDown.Load() {return errRecorderShuttingDown}
  p.n.mu.RLock()
  cam:=p.n.cameras[t.id]
  valid:=cam!=nil && cam==t.camera && cam.ID==t.id && cam.RecordDir==t.dir
  p.n.mu.RUnlock()
  if !valid {return errRecordingStateChanged}
  return nil
 }
}

func (p *filesystemPruner) setNotMet(state bool) {p.mu.Lock();p.notMet=state;p.mu.Unlock()}

// enterNotMet logs the ceiling-not-met state once for a given ceiling value. The same
// ceiling stays silent; a different ceiling logs again; falling below the trigger or
// pruning something clears the state through setNotMet.
func (p *filesystemPruner) enterNotMet(used float64,ceiling int) {
 p.mu.Lock();already:=p.notMet && p.notMetCeiling==ceiling;p.notMet=true;p.notMetCeiling=ceiling;p.mu.Unlock()
 if !already {log.Printf("Filesystem pruning cannot meet the ceiling: no prunable day remains (used %.1f%%, ceiling %d%%)",used,ceiling)}
}

// guardBlocks reports whether an earlier no-effect pass still pauses pruning. The
// pause ends once available bytes are at least 1 MiB above the reading taken after
// that pass, or once as much space has been used again as that pass deleted. Without
// the second rule a disk that keeps filling would never be pruned again.
func (p *filesystemPruner) guardBlocks(usage filesystemUsage) bool {
 p.mu.Lock();defer p.mu.Unlock()
 if !p.guardActive {return false}
 if usage.AvailableBytes>p.guardBaseline && usage.AvailableBytes-p.guardBaseline>=pruneMinGainBytes {
  p.guardActive=false
  log.Println("Filesystem pruning resumed: available space rose by at least 1 MiB")
  return false
 }
 if usage.AvailableBytes<p.guardBaseline && p.guardBaseline-usage.AvailableBytes>=p.guardDeleted {
  p.guardActive=false
  log.Println("Filesystem pruning resumed: as much space was used as the last pass deleted")
  return false
 }
 return true
}

func (p *filesystemPruner) setGuard(baseline,deleted uint64) {
 p.mu.Lock();already:=p.guardActive;p.guardActive=true;p.guardBaseline=baseline;p.guardDeleted=deleted;p.mu.Unlock()
 if !already {log.Println("Filesystem pruning paused: deleting did not raise available space by at least 1 MiB")}
}

// runPass is one prune pass. Passes never overlap each other, and each takes the
// shared media lease, so a pass never overlaps retention cleanup either.
func (p *filesystemPruner) runPass(ctx context.Context) {
 p.passMu.Lock();defer p.passMu.Unlock()
 if ctx.Err()!=nil || p.n.shuttingDown.Load() {return}
 ceiling:=p.ceiling.get()
 trigger:=float64(filesystemPruneTrigger(ceiling))
 usage,err:=p.read(p.root)
 if err!=nil {log.Println("Filesystem pruning skipped: recording filesystem usage is unknown");return}
 if usage.UsedPercent<trigger {p.setNotMet(false);return}
 if p.guardBlocks(usage) {return}

 results,before,inspectFailed,ok:=p.pruneCameras(ctx,ceiling)
 if !ok {return}
 p.removePrunedEvents(results)

 deleted:=0
 var deletedBytes uint64
 for _,r:=range results {deleted+=r.result.Count+r.leftovers.count;deletedBytes+=uint64(r.result.Bytes)+uint64(r.leftovers.bytes);resStatPruned(r.result.Count,int64(r.result.Bytes))}
 if len(results)==0 {
  if !inspectFailed && before.UsedPercent>=float64(ceiling) {p.enterNotMet(before.UsedPercent,ceiling)}
  return
 }
 p.setNotMet(false)
 if deleted==0 {return}
 after,err:=p.read(p.root)
 if err!=nil {
  log.Println("Filesystem pruning could not measure usage after deleting")
  p.setGuard(before.AvailableBytes,deletedBytes)
  return
 }
 if after.AvailableBytes>before.AvailableBytes && after.AvailableBytes-before.AvailableBytes>=pruneMinGainBytes {return}
 p.setGuard(after.AvailableBytes,deletedBytes)
}

// pruneCameras removes one day per camera. Every camera takes the media lease on its
// own, because recorders publish their finished files under the same lease. The
// before-reading is taken under the first lease, so it belongs to the same moment as
// the deletion.
func (p *filesystemPruner) pruneCameras(ctx context.Context,ceiling int) (results []pruneDayResult,before filesystemUsage,inspectFailed bool,ok bool) {
 for i,t:=range p.snapshot() {
  proceed:=func() bool {
   lease,err:=recordingMediaOwnership.acquire(ctx)
   if err!=nil {return false}
   defer lease.release()
   retentionPolicyMu.RLock()
   defer retentionPolicyMu.RUnlock()
   if i==0 {
    before,err=p.read(p.root)
    if err!=nil {log.Println("Filesystem pruning skipped: recording filesystem usage is unknown");return false}
    if before.UsedPercent<float64(filesystemPruneTrigger(ceiling)) {return false}
   }
   // Each lease can queue behind other work. Leave a changed policy to its own pass.
   if p.ceiling.get()!=ceiling {return false}
   if ctx.Err()!=nil || p.n.shuttingDown.Load() {return false}
   ok=true
   day,newest,err:=oldestPrunableDay(t.dir)
   if err!=nil {inspectFailed=true;log.Printf("Filesystem pruning could not inspect camera %s; inspect media",t.id);return true}
   if day=="" {
    // Only the newest day has footage. Older leftovers can still make room.
    if left:=p.pruneLeftovers(ctx,lease,t,newest,0);left.count>0 {results=append(results,pruneDayResult{cameraID:t.id,cameraName:t.name,leftovers:left})}
    return true
   }
   work:=newPublishedDeletionWork()
   work.onlyDay=day
   work.continueOnEntryError=true
   res,err:=deletePublishedLeasedWithWork(ctx,lease,t.dir,func(string,time.Time) bool {return true},p.guardFor(ctx,t),p.unlink,work)
   left:=p.pruneLeftovers(ctx,lease,t,day,1)
   results=append(results,pruneDayResult{cameraID:t.id,cameraName:t.name,day:day,result:res,leftovers:left,err:err})
   switch {
   case err!=nil:
    log.Printf("Filesystem pruning ended early for camera %s day %s after removing %d recording(s); inspect media",t.id,day,res.Count)
   case res.Failures>0:
    log.Printf("Filesystem pruning incomplete for camera %s day %s: removed %d recording(s), %d could not be removed; inspect media",t.id,day,res.Count,res.Failures)
   default:
    log.Printf("Filesystem pruning removed %d recording(s), %d bytes, from camera %s day %s",res.Count,res.Bytes,t.id,day)
   }
   return true
  }()
  if !proceed {break}
 }
 return
}

// pruneLeftovers deletes the camera's unfinished recordings and event working files
// that were last written before day plus the given number of days. Without a day the
// camera has no footage, and only leftoverMinAge applies. The caller holds the lease.
func (p *filesystemPruner) pruneLeftovers(ctx context.Context,lease *mediaMutationLease,t pruneTarget,day string,days int) leftoverResult {
 cutoff:=time.Now()
 if day!="" {
  start,err:=time.Parse(stampDayLayout,day);if err!=nil {return leftoverResult{}}
  cutoff=start.AddDate(0,0,days)
 }
 deleted,err:=deleteLeftoversBefore(ctx,lease,t.dir,cutoff,p.guardFor(ctx,t))
 if err!=nil {log.Printf("Filesystem pruning could not delete all leftover files for camera %s; inspect media",t.id)}
 return deleted
}

// Event records for a pruned day are removed by camera name and UTC start day, so
// cameras that share a name share the match. A day that was only partly removed keeps
// its event records, because footage for them may remain.
func (p *filesystemPruner) removePrunedEvents(results []pruneDayResult) {
 pruned:=map[pruneDayKey]bool{}
 blocked:=map[pruneDayKey]bool{}
 for _,r:=range results {
  key:=pruneDayKey{name:r.cameraName,day:r.day}
  if r.err!=nil || r.result.Failures>0 || r.result.Count==0 {blocked[key]=true;continue}
  pruned[key]=true
 }
 for key:=range blocked {delete(pruned,key)}
 if len(pruned)==0 {return}
 p.n.mu.Lock()
 kept:=make([]Event,0,len(p.n.events))
 for _,event:=range p.n.events {
  if pruned[pruneDayKey{name:event.CameraName,day:event.StartTime.UTC().Format(stampDayLayout)}] {continue}
  kept=append(kept,event)
 }
 removed:=len(p.n.events)-len(kept)
 if removed>0 {p.n.events=kept;p.n.eventRevision++}
 p.n.mu.Unlock()
 if removed==0 {return}
 log.Printf("Filesystem pruning removed %d event record(s) for pruned days",removed)
 if err:=p.persist();err!=nil {log.Printf("Failed to save events after pruning: %v",err)}
}

// oldestPrunableDay returns the oldest stamped day folder, other than the newest one,
// that contains at least one regular .mp4 file, or "" when there is none. Folders
// with only other files are skipped without a log. The newest day folder is the floor
// and is returned separately. Directories are opened without following symlinks.
func oldestPrunableDay(dir string) (day,newest string,err error) {
 root,err:=openCameraDirectoryNoFollow(dir)
 if err!=nil {return "","",err}
 defer root.Close()
 days,err:=stampedDayNamesIn(root)
 if err!=nil {return "","",err}
 if len(days)>0 {newest=days[len(days)-1]}
 var firstErr error
 for i:=0;i+1<len(days);i++ {
  has,err:=dayHasPublishedMP4(root,days[i])
  if err!=nil {if firstErr==nil {firstErr=err};continue}
  if has {return days[i],newest,nil}
 }
 return "",newest,firstErr
}

func openCameraDirectoryNoFollow(dir string) (*os.File,error) {
 dir=filepath.Clean(dir)
 if !filepath.IsAbs(dir) || dir==string(filepath.Separator) {return nil,errPublishedDeletionRefused}
 parent,err:=openCameraDeleteDirectory(unix.AT_FDCWD,filepath.Dir(dir))
 if err!=nil {return nil,err}
 defer parent.Close()
 return openCameraDeleteDirectory(int(parent.Fd()),filepath.Base(dir))
}

// stampedDayNames lists a camera's day folders, oldest first.
func stampedDayNames(dir string) ([]string,error) {
 root,err:=openCameraDirectoryNoFollow(dir)
 if err!=nil {return nil,err}
 defer root.Close()
 return stampedDayNamesIn(root)
}
func stampedDayNamesIn(root *os.File) ([]string,error) {
 names,err:=readDirNamesLimited(root)
 if err!=nil {return nil,err}
 var days []string
 for _,name:=range names {
  if !isStampedDayName(name) {continue}
  var st unix.Stat_t
  if err:=unix.Fstatat(int(root.Fd()),name,&st,unix.AT_SYMLINK_NOFOLLOW);err!=nil {return nil,err}
  if st.Mode&unix.S_IFMT!=unix.S_IFDIR {continue}
  days=append(days,name)
 }
 if len(days)>maxCameraDayFolders {return nil,errPublishedDeletionRefused}
 sort.Strings(days)
 return days,nil
}

func dayHasPublishedMP4(root *os.File,name string) (bool,error) {
 day,err:=openCameraDeleteDirectory(int(root.Fd()),name)
 if err!=nil {return false,err}
 defer day.Close()
 names,err:=readDirNamesLimited(day)
 if err!=nil {return false,err}
 for _,entry:=range names {
  if filepath.Ext(entry)!=".mp4" {continue}
  var st unix.Stat_t
  if err:=unix.Fstatat(int(day.Fd()),entry,&st,unix.AT_SYMLINK_NOFOLLOW);err!=nil {
   if errors.Is(err,unix.ENOENT) {continue}
   return false,err
  }
  if st.Mode&unix.S_IFMT==unix.S_IFREG {return true,nil}
 }
 return false,nil
}

func readDirNamesLimited(dir *os.File) ([]string,error) {
 var all []string
 for {
  names,err:=dir.Readdirnames(64)
  all=append(all,names...)
  if len(all)>publishedDeletionEntryLimit {return nil,errPublishedDeletionRefused}
  if err==io.EOF {return all,nil}
  if err!=nil {return nil,err}
 }
}
