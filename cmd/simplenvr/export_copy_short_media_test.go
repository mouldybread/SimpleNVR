package main

import (
 "context"
 "errors"
 "os"
 "os/exec"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "testing"
 "time"
)

func shortMediaSource(t *testing.T,ctx context.Context,name string,seconds int)string {
 t.Helper();path:=filepath.Join(t.TempDir(),name)
 raw,err:=exec.CommandContext(ctx,"ffmpeg","-hide_banner","-loglevel","error","-nostdin","-f","lavfi","-i","testsrc2=size=256x144:rate=10","-t",strconv.Itoa(seconds),"-c:v","libx264","-preset","veryfast","-g","10","-keyint_min","10","-sc_threshold","0","-bf","0","-pix_fmt","yuv420p","-an","-movflags","+faststart","-y",path).CombinedOutput()
 if err!=nil {t.Fatalf("fixture generation: %v %s",err,raw)}
 return path
}

func TestCopyRoundedJoinDuration(t *testing.T) {
 requireFFmpeg(t)
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 base:=time.Date(2026,11,22,0,0,0,0,time.UTC)
 var clips []recordingInterval
 for i:=0;i<4;i++ {
  path:=shortMediaSource(t,ctx,strconv.Itoa(i)+".mp4",10)
  info,err:=os.Stat(path);if err!=nil {t.Fatal(err)}
  start:=base.Add(time.Duration(i)*10*time.Second)
  clips=append(clips,recordingInterval{CameraID:"camera",Path:path,Start:start,End:start.Add(11*time.Second),Size:info.Size(),identity:info})
 }
 omitted:=clips[1];omitted.Path+=".contained";omitted.End=omitted.Start.Add(5*time.Second);omitted.Start=omitted.Start.Add(time.Second)
 requested,err:=buildExportPlan(append(clips,omitted),timelineWindow{Start:base.Add(time.Second),End:base.Add(39*time.Second)})
 if err!=nil {t.Fatal(err)}
 pool:=newExportInputPool(1,128);pool.tempDir=t.TempDir()
 pins,err:=pool.prepare(ctx,requested.clips());if err!=nil {t.Fatal(err)}
 defer pins.Close()
 actual,indices,err:=planKeyframeCopy(ctx,pins,requested);if err!=nil {t.Fatal(err)}
 if len(actual.Parts)!=4 || actual.expectedDuration()!=38*time.Second {t.Fatal(actual)}
 if len(actual.Notes)!=1 || actual.Notes[0].Kind!="contained" {t.Errorf("lost omission: %v",actual.Notes)}
 output:=preparedMediaOutput(t)
 if err:=renderKeyframeCopy(ctx,pins,actual,indices,output,16<<20);err!=nil {t.Errorf("valid rounded join: %v",err)}
 duration,err:=probeVideoDuration(ctx,output)
 if err!=nil || duration!=38*time.Second {t.Fatalf("duration=%v err=%v, want 38s",duration,err)}
 if raw,err:=exec.CommandContext(ctx,"ffmpeg","-v","error","-nostdin","-xerror","-i",output.Name(),"-f","null","-").CombinedOutput();err!=nil {t.Fatalf("decode: %v %s",err,raw)}
 // Simulate a bad decode-time outpoint. A 35s candidate is outside multi-part slack.
 last:=indices[3]
 for i,key:=range last.keys {if key==actual.Parts[3].Out {last.ends[i]-=3*time.Second}}
 short:=preparedMediaOutput(t)
 if err:=renderKeyframeCopy(ctx,pins,actual,indices,short,16<<20);!errors.Is(err,errCopyUnsafeCut) {t.Errorf("bad cut: %v",err)}
 if got,err:=probeVideoDuration(ctx,short);err!=nil || got!=35*time.Second {t.Fatalf("negative fixture=%v err=%v",got,err)}
}

// The first recording is named for 6 s but holds 5 s of media. The join must follow the media, so the
// output has no pause where the second recording starts.
func TestCopyJoinFollowsMediaOfRecordingShorterThanItsName(t *testing.T) {
 requireFFmpeg(t)
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 sources:=[]string{shortMediaSource(t,ctx,"a.mp4",5),shortMediaSource(t,ctx,"b.mp4",6)}
 named:=[]time.Duration{6*time.Second,6*time.Second}
 base:=time.Date(2026,11,22,0,0,0,0,time.UTC)
 var clips []recordingInterval
 for i,path:=range sources {
  file,err:=os.Open(path);if err!=nil {t.Fatal(err)}
  info,statErr:=file.Stat();file.Close();if statErr!=nil {t.Fatal(statErr)}
  start:=base.Add(time.Duration(i)*6*time.Second)
  clips=append(clips,recordingInterval{CameraID:"camera",Path:path,Start:start,End:start.Add(named[i]),Size:info.Size(),identity:info})
 }
 requested,err:=buildExportPlan(clips,timelineWindow{Start:base.Add(3*time.Second),End:base.Add(9*time.Second)})
 if err!=nil {t.Fatal(err)}
 pool:=newExportInputPool(1,128);pool.tempDir=t.TempDir()
 pins,err:=pool.prepare(ctx,requested.clips());if err!=nil {t.Fatal(err)}
 defer pins.Close()
 actual,indices,err:=planKeyframeCopy(ctx,pins,requested);if err!=nil {t.Fatal(err)}
 if len(actual.Parts)!=2 {t.Fatalf("want 2 parts, got %d",len(actual.Parts))}
 output:=preparedMediaOutput(t)
 if err:=renderKeyframeCopy(ctx,pins,actual,indices,output,16<<20);err!=nil {t.Fatal(err)}
 // The fixtures have no audio, so decode the video stream only.
 if decoded,decodeErr:=exec.CommandContext(ctx,"ffmpeg","-hide_banner","-loglevel","error","-nostdin","-xerror","-i",output.Name(),"-map","0:v:0","-f","null","-").CombinedOutput();decodeErr!=nil {t.Fatalf("video decode: %v %s",decodeErr,decoded)}
 raw,err:=exec.CommandContext(ctx,"ffprobe","-v","error","-select_streams","v:0","-show_entries","packet=pts_time","-of","csv=p=0",output.Name()).Output()
 if err!=nil {t.Fatal(err)}
 var pts []float64
 for _,line:=range strings.Fields(string(raw)) {value,parseErr:=strconv.ParseFloat(strings.TrimRight(line,","),64);if parseErr==nil {pts=append(pts,value)}}
 sort.Float64s(pts)
 if len(pts)<2 {t.Fatal("no video packets")}
 for i:=1;i<len(pts);i++ {if step:=pts[i]-pts[i-1];step>0.15 {t.Fatalf("timestamp step %.3f s before packet %d: the join left a pause",step,i)}}
 duration,err:=probeVideoDuration(ctx,output);if err!=nil {t.Fatal(err)}
 if delta:=duration-5*time.Second;delta < -150*time.Millisecond || delta > 150*time.Millisecond {t.Fatalf("duration %v, want 5s of media",duration)}
}
