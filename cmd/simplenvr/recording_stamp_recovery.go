package main

import (
 "context"
 "errors"
 "os"
 "path/filepath"
 "strings"
 "time"
)

// Recovery owns only direct timestamp-prefixed .mp4.tmp files in this camera.
// Unrecognised names, non-regular files and spans over 24h remain untouched.
func recoverStampedTemporary(ctx context.Context,cameraDir,path string,validate func(context.Context,string) error) (string,error) {
 if !filepath.IsAbs(cameraDir) || filepath.Clean(cameraDir)!=cameraDir || filepath.Dir(path)!=cameraDir || filepath.Clean(path)!=path {return "",errStampedName}
 name:=filepath.Base(path)
 if !strings.HasSuffix(name,".mp4.tmp") || len(name)<25 || name[15]!='_' {return "",errStampedName}
 start,err:=time.ParseInLocation(stampTimeLayout,name[:15],time.UTC);if err!=nil {return "",errStampedName}
 label:=strings.TrimSuffix(name[16:],".mp4.tmp")
 if stamp,err:=parseStampedName(strings.TrimSuffix(name,".tmp"));err==nil {start=stamp.Start;label=strings.TrimSuffix(strings.TrimSuffix(name,".tmp")[33:],".mp4")}
 label=strings.TrimSuffix(label,"_partial")
 if !stampedLabelValid(label) {return "",errStampedName}
 lease,err:=recordingMediaOwnership.acquire(ctx);if err!=nil {return "",err}
 defer lease.release()
 info,err:=os.Lstat(path);if err!=nil {return "",err}
 if !info.Mode().IsRegular() || info.Size()==0 {return "",errRecordingMetadata}
 // A failed no-replace publication can leave the stamped temporary alongside
 // its normal destination. Do not turn that collision into a second clip.
 normal:=strings.TrimSuffix(name,".tmp")
 if _,err:=parseStampedName(normal);err==nil {
  for _,dir:=range []string{cameraDir,filepath.Join(cameraDir,stampedDayName(start))} {
   if _,err:=os.Lstat(filepath.Join(dir,normal));err==nil {return "",os.ErrExist} else if !os.IsNotExist(err) {return "",err}
  }
 }
 end:=info.ModTime().UTC()
 if !end.After(start) {end=start.Add(time.Second)}
 return publishStampedLeasedWith(ctx,lease,path,cameraDir,start,end,label,true,validate)
}

// isStampedTemporaryName reports whether name has the shape recoverStampedTemporary owns: a direct,
// timestamp-prefixed .mp4.tmp file. Camera removal uses it to tell the unrecovered partial of a killed
// recording from an unknown file. It checks the name only; the caller still requires a regular file.
func isStampedTemporaryName(name string) bool {
 if !strings.HasSuffix(name,".mp4.tmp") || len(name)<25 || name[15]!='_' {return false}
 if _,err:=time.ParseInLocation(stampTimeLayout,name[:15],time.UTC);err!=nil {return false}
 label:=strings.TrimSuffix(name[16:],".mp4.tmp")
 if _,err:=parseStampedName(strings.TrimSuffix(name,".tmp"));err==nil {label=strings.TrimSuffix(strings.TrimSuffix(name,".tmp")[33:],".mp4")}
 label=strings.TrimSuffix(label,"_partial")
 return stampedLabelValid(label)
}

func recoverStampedCameraTemps(ctx context.Context,cameraDir string,validate func(context.Context,string) error) error {
 files,err:=filepath.Glob(filepath.Join(cameraDir,"*.tmp"));if err!=nil {return err}
 var failures error
 for _,path:=range files {
  if err:=ctx.Err();err!=nil {return errors.Join(failures,err)}
  fileCtx,cancel:=context.WithTimeout(ctx,recordingFinalizeGrace)
  _,err:=recoverStampedTemporary(fileCtx,cameraDir,path,validate);cancel()
  if err!=nil {failures=errors.Join(failures,err)}
 }
 return failures
}
