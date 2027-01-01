package main

import (
 "context"
 "encoding/csv"
 "errors"
 "fmt"
 "io"
 "log"
 "math"
 "os"
 "os/exec"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "sync"
 "sync/atomic"
 "time"
)

// One capture is open at a time; the other workers assemble clips or wait for the
// segment that completes them (event_bridge.go).
const (bufferDuration=30*time.Second; segmentSize=5*time.Second; eventWorkers=4; maxEventSeconds=3600)
var (errEventStopped=errors.New("event recorder stopping or unavailable");errEventBusy=errors.New("event recorder at capacity");errEventInvalid=errors.New("invalid event capture request"))

type BufferSegment struct {StartTime time.Time; EndTime time.Time; FilePath string}
type bufferEvent struct {event Event;preFiles []string;preStart time.Time;dir string;keepStaging bool;recovery *eventRecoveryManifest;recoveryFailed bool;recoveryWriter func(string,[]byte) error;inventory *ownedStagingInventory;recoveryBorrow *eventRecoveryBorrow;timing *eventSelectionTiming;openHeld bool;join *eventJoin;clipComplete bool}
type BufferManager struct {
 camera *Camera
 buffer []BufferSegment
 segmentClocks map[string]segmentClockEntry // guarded by bufferMutex; same lifetime as buffer index
 bufferMutex sync.RWMutex
 ctx context.Context
 cancel context.CancelFunc
 queueMu sync.Mutex
 stopping bool
 eventChan chan *bufferEvent
 slots chan struct{}
 followMu sync.Mutex // guards the three fields below; lock order is queueMu then followMu
 openCaptures int
 openDuration int
 pending *followRequest
 segmenting atomic.Bool // a segmenter process is running
 bridgeMutex sync.Mutex // guards bridgeHolds; taken after bufferMutex
 bridgeHolds map[*bufferEvent]time.Time // selection time of jobs that may still need the next segments
}

func newBufferManager(ctx context.Context,cam *Camera) *BufferManager {
 child,cancel:=context.WithCancel(ctx)
 return &BufferManager{camera:cam,ctx:child,cancel:cancel,eventChan:make(chan *bufferEvent,eventWorkers),slots:make(chan struct{},eventWorkers)}
}

func recordCamera(ctx context.Context,cam *Camera) {
 defer cam.recordWG.Done()
 runContinuousRecorder(ctx,cam,recordContinuousSession,waitRecordingRetry)
}

func waitRecordingRetry(ctx context.Context) bool {
 timer:=time.NewTimer(5*time.Second);defer timer.Stop()
 select {case <-ctx.Done():return false;case <-timer.C:return true}
}

func recordCameraEventBased(ctx context.Context,cam *Camera) {
 recordCameraEventBasedWithSetup(ctx,nvr,cam,ensureEventStorageDirectory,waitRecordingRetry,func(bm *BufferManager){
  bm.runWorkers([]func(){bm.segmentBuffer,bm.pruneLoop},bm.handleEvent)
  bm.cleanupBuffer()
 })
}

// All Add calls finish before Wait. Event workers never spawn untracked work.
// Unprocessed jobs retain their recovery checkpoint even without prebuffer pins.
func (bm *BufferManager) runWorkers(tasks []func(),handle func(*bufferEvent)) {
 var children sync.WaitGroup
 children.Add(len(tasks)+eventWorkers)
 for _,task:=range tasks {go func(task func()){defer children.Done();task()}(task)}
 for i:=0;i<eventWorkers;i++ {go func(){
  defer children.Done()
  for {select {
  case <-bm.ctx.Done():return
  case job:=<-bm.eventChan:
   func(){defer bm.releaseJob(job);if bm.ctx.Err()==nil {handle(job)} else {job.keepStaging=true}}()
  }}
 }()}
 <-bm.ctx.Done()
 bm.queueMu.Lock();bm.stopping=true;bm.cancel();bm.queueMu.Unlock()
 children.Wait()
 for {select {case job:=<-bm.eventChan:job.keepStaging=true;bm.releaseJob(job);default:return}}
}

func (bm *BufferManager) TriggerEvent(event Event) error {
 bm.queueMu.Lock();defer bm.queueMu.Unlock()
 if bm.stopping || bm.ctx.Err()!=nil {return errEventStopped}
 if event.ID=="" || event.Duration<1 || event.Duration>maxEventSeconds {return errEventInvalid}
 select {case bm.slots<-struct{}{}:default:return errEventBusy}
 job,err:=bm.pinBuffer(event)
 if err!=nil {<-bm.slots;return fmt.Errorf("pin completed prebuffer: %w",err)}
 select {
 case bm.eventChan<-job:return nil
 case <-bm.ctx.Done():job.keepStaging=true;bm.releaseJob(job);return errEventStopped
 default:job.keepStaging=true;bm.releaseJob(job);return errEventBusy
 }
}

func (bm *BufferManager) pinBuffer(event Event) (*bufferEvent,error) {return bm.pinOwnedBuffer(event)}

// closeOpen first: a job that never finished its capture drops any pending follow-on.
func (bm *BufferManager) releaseJob(job *bufferEvent) {bm.closeOpen(job,false);bm.releaseOwnedJob(job)}

func (bm *BufferManager) segmentBuffer() {
 dir:=filepath.Join(bm.camera.RecordDir,"buffer")
 for bm.ctx.Err()==nil {
  nonce:=generateID("buffer",time.Now())
  pattern:="buffer_%Y%m%d_%H%M%S_"+nonce+".mp4"
  cmd:=ffmpegCommand(bm.ctx,"-hide_banner","-loglevel","error","-nostats","-rtsp_transport","tcp","-timeout",rtspIdleTimeout,"-i",bm.camera.RTSPUrl,"-c","copy","-f","segment","-segment_time","5","-segment_format","mp4","-reset_timestamps","1","-strftime","1","-segment_list","pipe:1","-segment_list_type","csv","-segment_list_size","0",pattern)
  cmd.Dir=dir;cmd.Env=append(os.Environ(),"TZ=UTC")
  stdout,err:=cmd.StdoutPipe()
  if err!=nil {if !waitRecordingRetry(bm.ctx) {return};continue}
  if err=cmd.Start();err!=nil {stdout.Close();if !waitRecordingRetry(bm.ctx) {return};continue}
  bm.segmenting.Store(true)
  clock:=segmentClockSession{id:nonce,startReturned:time.Now()}
  reader:=csv.NewReader(stdout);reader.FieldsPerRecord=-1
  for {
   row,readErr:=reader.Read()
   received:=time.Now() // completed CSV notification, NOT packet arrival
   if readErr==io.EOF {break}
   observation:=clock.notice(received)
   if readErr!=nil {clock.uncertain=true;if bm.ctx.Err()!=nil {break};continue}
   if len(row)<3 {clock.uncertain=true;continue}
   base:=filepath.Base(row[0])
   if !strings.HasPrefix(base,"buffer_") || !strings.HasSuffix(base,"_"+nonce+".mp4") || len(base)<22 {clock.uncertain=true;continue}
   start,parseErr:=time.Parse("20060102_150405",base[7:22]);if parseErr!=nil {clock.uncertain=true;continue}
   begin,e1:=strconv.ParseFloat(row[1],64);end,e2:=strconv.ParseFloat(row[2],64)
   duration:=end-begin
   if e1!=nil || e2!=nil || math.IsNaN(duration) || math.IsInf(duration,0) || duration<=0 || duration>maxEventSeconds {clock.uncertain=true;continue}
   observation.mediaBegin=begin;observation.mediaEnd=end
   if !bm.registerCompletedObserved(filepath.Join(dir,base),start,start.Add(time.Duration(duration*float64(time.Second))),observation) {clock.uncertain=true}
  }
  err=cmd.Wait();stdout.Close()
  bm.segmenting.Store(false)
  bm.discardUnclosed(filepath.Join(dir,"*_"+nonce+".mp4"))
  if bm.ctx.Err()!=nil {return}
  log.Printf("Buffer segmenter exited for camera %s: %v",bm.camera.ID,err)
  if !waitRecordingRetry(bm.ctx) {return}
 }
}

func (bm *BufferManager) registerCompleted(path string,start,end time.Time) {
 bm.registerCompletedObserved(path,start,end,segmentClockObservation{})
}

func (bm *BufferManager) registerCompletedObserved(path string,start,end time.Time,observation segmentClockObservation) bool {
 info,err:=os.Lstat(path);if err!=nil || !info.Mode().IsRegular() || info.Size()<1000 {return false}
 bm.bufferMutex.Lock();defer bm.bufferMutex.Unlock()
 duplicate:=false
 for _,segment:=range bm.buffer {if segment.FilePath==path {duplicate=true;break}}
 if duplicate {delete(bm.segmentClocks,path)} else if observation.observed {
  if bm.segmentClocks==nil {bm.segmentClocks=make(map[string]segmentClockEntry)}
  bm.segmentClocks[path]=newSegmentClockEntry(path,start,end,info,observation)
 }
 bm.buffer=append(bm.buffer,BufferSegment{StartTime:start,EndTime:end,FilePath:path})
 sort.Slice(bm.buffer,func(i,j int) bool {return bm.buffer[i].StartTime.Before(bm.buffer[j].StartTime)})
 return true
}

func (bm *BufferManager) discardUnclosed(pattern string) {
 bm.bufferMutex.Lock();defer bm.bufferMutex.Unlock()
 closed:=make(map[string]bool)
 for _,seg:=range bm.buffer {closed[seg.FilePath]=true}
 files,err:=filepath.Glob(pattern)
 if err!=nil {log.Printf("Unable to list unfinished prebuffer segments for camera %s",bm.camera.ID);return}
 for _,file:=range files {
  if closed[file] {continue}
  info,err:=os.Lstat(file)
  if os.IsNotExist(err) {continue}
  if err==nil && !info.Mode().IsRegular() {continue}
  // The segmenter has joined. The segment it was still writing is not in the
  // index, so no event can use it and nothing else would ever delete it.
  if err==nil {err=os.Remove(file)}
  if err!=nil && !os.IsNotExist(err) {log.Printf("Unable to delete an unfinished prebuffer segment for camera %s: %v",bm.camera.ID,err)}
 }
}

func (bm *BufferManager) pruneLoop() {
 ticker:=time.NewTicker(segmentSize);defer ticker.Stop()
 for {select {case <-bm.ctx.Done():return;case now:=<-ticker.C:bm.pruneBefore(now.UTC().Add(-bufferDuration))}}
}

func (bm *BufferManager) pruneBefore(cutoff time.Time) {
 bm.bufferMutex.Lock();defer bm.bufferMutex.Unlock()
 kept:=make([]BufferSegment,0,len(bm.buffer))
 for _,seg:=range bm.buffer {
  if seg.EndTime.Before(cutoff) && !bm.bridgeHeld(seg.FilePath) {if err:=os.Remove(seg.FilePath);err!=nil && !os.IsNotExist(err) {kept=append(kept,seg)} else {delete(bm.segmentClocks,seg.FilePath)}} else {kept=append(kept,seg)}
 }
 bm.buffer=kept
}

func (bm *BufferManager) cleanupBuffer() {
 bm.bufferMutex.Lock();defer bm.bufferMutex.Unlock()
 bm.buffer=nil
 bm.segmentClocks=nil
 clearPrebuffer(bm.camera)
}

func (bm *BufferManager) handleEvent(job *bufferEvent) {
 file:=bm.recordEventDuration(job)
 if file!="" && bm.ctx.Err()==nil {
  // The capture finished: a pending follow-on pins its own prebuffer now, before assembly.
  bm.promoteFollowOn(job)
  bm.bridgeEventGap(job,file)
 }
 if file=="" || bm.ctx.Err()!=nil {
  job.keepStaging=true
  if final:=bm.publishInterruptedEvent(job);final!="" {log.Printf("Interrupted event published for camera %s event %s: %s",bm.camera.ID,job.event.ID,filepath.Base(final))}
  return
 }
 if final:=bm.concatenateEventRecording(job,file);final!="" {log.Printf("Event output published for camera %s event %s; publication does not certify complete capture",bm.camera.ID,job.event.ID)}
}

func (bm *BufferManager) recordEventDuration(job *bufferEvent) string {
 logEventSegmentClock(job.timing)
 file:=filepath.Join(job.dir,"event.mp4")
 job.keepStaging=true
 if err:=job.recoveryCheckpoint("capturing","");err!=nil {return ""}
 ctx,cancel:=context.WithTimeout(bm.ctx,time.Duration(job.event.Duration)*time.Second+15*time.Second);defer cancel()
 err:=bm.captureEventFile(ctx,job,file)
 if err!=nil || ctx.Err()!=nil {
  // Failure, including inability to inspect output, never authorizes deletion.
  job.keepStaging=true
  _=job.recoveryCheckpoint("capture_failed","process_failed_or_canceled")
  log.Printf("Event capture interrupted/failed for camera %s event %s",bm.camera.ID,job.event.ID)
  return ""
 }
 if err:=job.recoveryCheckpoint("captured","");err!=nil {return ""}
 return file
}

func (bm *BufferManager) concatenateEventRecording(job *bufferEvent,eventFile string) string {
 return bm.assembleEventRecording(bm.ctx,job,eventFile,false)
}

// An interrupted event is always published as a partial clip, and parent then also
// limits the publication.
func (bm *BufferManager) assembleEventRecording(parent context.Context,job *bufferEvent,eventFile string,interrupted bool) string {
 job.keepStaging=true
 // An earlier attempt can have left its outcome in the manifest.
 if m:=job.recovery;m!=nil {m.FailureCode,m.OutputTemporary,m.OutputPublished,m.Partial="","","",false}
 if err:=job.recoveryCheckpoint("assembling","");err!=nil {return ""}
 if err:=job.writeEventConcat(parent,eventFile);err!=nil {return ""}
 // Root .mp4.tmp files are startup recovery candidates. Keep unmeasured
 // bytes private, with a bounded, exclusive retry slot after a crash.
 list,output:="concat.txt","assembly.part"
 if job.inventory==nil {
  output="recovery.part"
  if prior,err:=readEventPlan(filepath.Join(job.dir,list));err!=nil || prior!=job.recovery.JoinPlan {list="recovery-concat.txt"}
  if prior,err:=readEventPlan(filepath.Join(job.dir,list));err!=nil || prior!=job.recovery.JoinPlan {return ""}
 }
 assembled:=filepath.Join(job.dir,output)
 f,err:=os.OpenFile(assembled,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if job.inventory==nil && os.IsExist(err) {
  assembled=filepath.Join(job.dir,"recovery-retry.part")
  f,err=os.OpenFile(assembled,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 }
 if err!=nil || f.Close()!=nil {return ""}
 ctx,cancel:=context.WithTimeout(parent,2*time.Minute);defer cancel()
 cmd:=ffmpegCommand(ctx,"-hide_banner","-loglevel","error","-nostats","-f","concat","-safe","1","-i",list,"-c","copy","-f","mp4","-movflags","faststart","-y",assembled)
 cmd.Dir=job.dir
 runErr:=cmd.Run()
 finalizeCtx:=parent
 if !interrupted {var finalizeCancel context.CancelFunc;finalizeCtx,finalizeCancel=publicationContext(parent);defer finalizeCancel()}
 length:=recordingFileDuration(finalizeCtx,assembled)
 if length<=0 {
  // Keep the assembling state and exact join. If storage is full, latch
  // the failed retention write before release can attempt another checkpoint.
  _=job.recoveryCheckpoint("retained","")
  return ""
 }
 end:=job.preStart.Add(length)
 label:=sanitizeFilename(job.event.Label)
 if len(label)>79 {label=label[:79]}
 final,err:=stampedFinalPath(bm.camera.RecordDir,job.preStart,end,label+"_"+sanitizeFilename(job.event.ID),false)
 if err!=nil {log.Printf("Event output name unavailable for camera %s; staging retained",bm.camera.ID);return ""}
 temp:=filepath.Join(bm.camera.RecordDir,filepath.Base(final)+".tmp")
 incomplete:=interrupted || runErr!=nil || ctx.Err()!=nil
 if incomplete {final=partialRecordingName(final)} else if job.inventory!=nil {
  // The assembled file is renamed, not rewritten, when it is published.
  err:=checkEventClipComplete(parent,job.preFiles,job.join,eventFile,assembled)
  job.clipComplete=err==nil
  if err!=nil {log.Printf("Working files are kept for camera %s event %s: %v",bm.camera.ID,job.event.ID,err)}
 }
 job.recovery.OutputTemporary=filepath.Base(temp)
 job.recovery.OutputPublished=filepath.Base(final)
 job.recovery.Partial=incomplete
 if err:=job.recoveryCheckpoint("publishing","");err!=nil {return ""}
 if err:=bm.publishEventRecording(finalizeCtx,ctx,job,assembled,final,incomplete);err!=nil {_=job.recoveryCheckpoint("publication_failed","validation_or_publication_failed");log.Printf("Event assembly for camera %s event %s retained for inspection",bm.camera.ID,job.event.ID);return ""}
 return final
}

func probeRecording(parent context.Context,path string) error {
 ctx,cancel:=context.WithTimeout(parent,10*time.Second);defer cancel()
 cmd:=exec.CommandContext(ctx,"ffprobe","-v","error","-select_streams","v:0","-show_entries","stream=codec_name","-of","default=noprint_wrappers=1:nokey=1",path)
 cmd.WaitDelay=5*time.Second
 output,err:=cmd.Output()
 if err!=nil {return err}
 if strings.TrimSpace(string(output))=="" {return errors.New("recording has no video stream")}
 return nil
}

func sanitizeFilename(name string) string {
 var out strings.Builder
 for _,r:=range name {
  if out.Len()>=80 {break}
  if (r>='a' && r<='z') || (r>='A' && r<='Z') || (r>='0' && r<='9') {out.WriteRune(r)} else {out.WriteByte('_')}
 }
 return out.String()
}

func recoverPartialRecordings() {recoverBeforeStartup(context.Background(),nvr)}
