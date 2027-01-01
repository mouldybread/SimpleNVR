package main

import (
 "context"
 "errors"
 "os"
 "path/filepath"
)

// Acquisition ownership may transfer to terminal release, never to a child or
// goroutine. Checkpoint writers only borrow. The job owner must call releaseJob
// after finalization returns, including on a published-checkpoint failure.
type eventRecoveryBorrow struct {ctx context.Context;lease *mediaMutationLease;terminal bool;output *eventPublishedOutput}

func (bm *BufferManager) publishEventRecording(ctx,captureCtx context.Context,job *bufferEvent,temporary,final string,incomplete bool) error {
 return bm.publishEventRecordingWith(ctx,captureCtx,job,temporary,final,incomplete,func(ctx context.Context,lease *mediaMutationLease,from,to string)error{
  if !eventPublishedPathInCamera(bm.camera.RecordDir,to) {return errPublicationOwnership}
  if stamp,err:=parseStampedName(filepath.Base(to));err==nil {
   if filepath.Dir(from)==job.dir {
    // Startup uses mtime as the end. Expose only the measured, rounded end,
    // after publication intent is durable and under the publication lease.
    if err:=os.Chtimes(from,stamp.End,stamp.End);err!=nil {return err}
    info,err:=os.Lstat(from)
    if err!=nil || !info.Mode().IsRegular() || !info.ModTime().Equal(stamp.End) {return errRecordingMetadata}
    temp:=filepath.Join(bm.camera.RecordDir,job.recovery.OutputTemporary)
    if err:=renameRecordingNoReplace(from,temp);err!=nil {return err}
    from=temp
   }
   if err:=ensureStampedDayDirLeased(ctx,lease,bm.camera.RecordDir,stampedDayName(stamp.Start));err!=nil {return err}
  }
  return publishRecordingObservedLeased(ctx,lease,from,to,func(file,directory *os.File)error{
   borrowed:=job.recoveryBorrow
   if borrowed==nil || borrowed.lease!=lease || borrowed.output!=nil {return errPublicationOwnership}
   output,err:=retainEventPublishedOutput(ctx,lease,to,file,directory);if err!=nil {return err}
   borrowed.output=output
   return nil
  })
 })
}

// This joins publication, checkpoint and terminal release. Working files are
// deleted there only when checkEventClipComplete accepted the assembled clip.
func (bm *BufferManager) publishEventRecordingWith(ctx,captureCtx context.Context,job *bufferEvent,temporary,final string,incomplete bool,publish func(context.Context,*mediaMutationLease,string,string)error) (resultErr error) {
 if job==nil || publish==nil || job.recoveryBorrow!=nil {return errPublicationOwnership}
 job.keepStaging=true
 lease,err:=recordingMediaOwnership.acquire(ctx);if err!=nil {return err}
 transferred:=false
 defer func(){
  if !transferred {
   // Join only a real close failure so the publisher's error keeps its identity.
   if closeErr:=job.closePublishedOutput();closeErr!=nil {resultErr=errors.Join(resultErr,closeErr)}
   job.recoveryBorrow=nil
   lease.release()
  }
 }()
 if job.inventory!=nil {
  if job.inventory.path!=job.dir {return errStagingInventory}
  if err:=job.inventory.check(ctx,lease);err!=nil {return err}
 }
 job.recoveryBorrow=&eventRecoveryBorrow{ctx:ctx,lease:lease}
 if err:=publish(ctx,lease,temporary,final);err!=nil {return err}
 // A readable partial remains distinct from a complete capture. Preserve the
 // existing successful-publication return even if its checkpoint fails.
 checkpointErr:=job.recoveryCheckpoint("published","")
 job.keepStaging=incomplete || captureCtx.Err()!=nil || bm.ctx.Err()!=nil || checkpointErr!=nil || job.recoveryFailed
 // Transfer the SAME acquisition lease to terminal release, also after a failed
 // published checkpoint.
 job.recoveryBorrow.terminal=true
 transferred=true
 return nil
}
