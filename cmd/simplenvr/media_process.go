package main

import (
 "context"
 "errors"
 "os"
 "os/exec"
 "strings"
 "time"
)

const ffmpegStopGrace=8*time.Second
const recordingFinalizeGrace=15*time.Second

// recordingPublicationPatience is how long a finished file may wait for the media
// lease while its recorder runs. Many cameras can finish a file at the same moment.
const recordingPublicationPatience=10*time.Minute

// publicationContext outlives the recorder that finished a file: it lasts for the
// patience above, and for at most recordingFinalizeGrace once ctx is cancelled.
func publicationContext(ctx context.Context) (context.Context,context.CancelFunc) {
 out,cancel:=context.WithTimeout(context.WithoutCancel(ctx),recordingPublicationPatience)
 stop:=context.AfterFunc(ctx,func(){
  timer:=time.NewTimer(recordingFinalizeGrace);defer timer.Stop()
  select {case <-timer.C:cancel();case <-out.Done():}
 })
 return out,func(){stop();cancel()}
}

// rtspIdleTimeout is FFmpeg's RTSP socket timeout in microseconds (30 seconds). A camera that
// loses power or its network leaves the connection open, and FFmpeg reads from it forever
// without this. It must stay well above the time a stream server needs to start a source on
// demand, because it also covers the wait for the first answer. When it expires FFmpeg closes
// its open file normally, which an interrupt cannot do while a read is blocked.
const rtspIdleTimeout="30000000"

func interruptibleCommand(ctx context.Context,name string,grace time.Duration,args ...string) *exec.Cmd {
 cmd:=exec.CommandContext(ctx,name,args...)
 cmd.Cancel=func() error {
  if cmd.Process==nil {return os.ErrProcessDone}
  return cmd.Process.Signal(os.Interrupt)
 }
 cmd.WaitDelay=grace
 return cmd
}

func ffmpegCommand(ctx context.Context,args ...string) *exec.Cmd {
 return interruptibleCommand(ctx,"ffmpeg",ffmpegStopGrace,append([]string{"-nostdin"},args...)...)
}

func partialRecordingName(path string) string {
 if strings.HasSuffix(path,"_partial.mp4") {return path}
 return strings.TrimSuffix(path,".mp4")+"_partial.mp4"
}

// This confirms a video stream and at least one readable video packet, not
// completeness, duration accuracy, or the decodability of every frame.
func validateRecording(parent context.Context,path string) error {
 if err:=probeRecording(parent,path);err!=nil {return err}
 ctx,cancel:=context.WithTimeout(parent,10*time.Second);defer cancel()
 cmd:=exec.CommandContext(ctx,"ffprobe","-v","error","-read_intervals","%+#1","-select_streams","v:0","-show_entries","packet=size","-of","csv=p=0",path)
 cmd.WaitDelay=2*time.Second
 output,err:=cmd.Output()
 if err!=nil {return err}
 if strings.TrimSpace(string(output))=="" {return errors.New("recording has no readable video packet")}
 return nil
}

func publishRecording(ctx context.Context,temporary,final string) error {
 return publishRecordingWithOps(ctx,temporary,final,validateRecording,renameRecordingNoReplace)
}

func removeEmptyRecording(path string) {
 if info,err:=os.Lstat(path);err==nil && info.Mode().IsRegular() && info.Size()==0 {os.Remove(path)}
}
