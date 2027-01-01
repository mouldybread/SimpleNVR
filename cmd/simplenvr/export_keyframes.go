package main

import (
 "bytes"
 "context"
 "errors"
 "fmt"
 "io"
 "log"
 "math"
 "os"
 "os/exec"
 "sort"
 "strconv"
 "strings"
 "time"
)

// Subsection stream copy starts and ends only at IDR frames. An IDR frame
// resets the decoder, so H.264 with B-frames can be cut there without
// re-encoding. Other keyframes (open GOP, recovery points) are ignored. A full
// decode of the output before publication remains as a final safety check.
var errCopyUnsafeCut=errors.New("original-quality copy cannot cut this range safely: no usable IDR keyframe boundary or the video timing could not be verified. Accurate can export this range instead")

const copyProbeLimit=16<<20
const copyKeyPacketLimit=16<<20
// A recording whose media is shorter than its name by more than this is logged when a Copy join is repaired.
const copyShortMediaNote=250*time.Millisecond

// keys are the presentation times of IDR frames and ends are their decode times,
// both relative to origin. A cut that ends on an IDR frame must stop at its decode
// time, which is earlier than its presentation time when the stream has B-frames.
type copyFrameIndex struct {origin float64;keys []time.Duration;ends []time.Duration;audioAllowance time.Duration}

type copyProbeOutput struct{bytes.Buffer}
func (b *copyProbeOutput) Write(data []byte)(int,error){
 if b.Len()+len(data)>copyProbeLimit{return 0,errCopyUnsafeCut}
 return b.Buffer.Write(data)
}

// Four-byte wrapper for existing unit tests. Production inspection uses the
// stream's declared NAL length size, never this default.
func nalHasIDR(sample []byte) bool { return nalHasIDRWithLength(sample,4) }

func copyPacketFields(line string) map[string]string {
 line=strings.TrimSpace(line)
 if line==""{return nil}
 fields:=make(map[string]string,5)
 for _,part:=range strings.Split(line,"|"){
  key,value,ok:=strings.Cut(part,"=")
  if ok{fields[key]=value}
 }
 return fields
}

func copyVideoOrigin(ctx context.Context,file *os.File)(float64,int,error){
 cmd:=exec.CommandContext(ctx,"ffprobe","-v","error","-protocol_whitelist","file,pipe","-format_whitelist","mov","-f","mov","-i","/proc/self/fd/3","-select_streams","v:0","-show_entries","stream=codec_name,start_time,nal_length_size","-of","json")
 cmd.ExtraFiles=[]*os.File{file};cmd.WaitDelay=2*time.Second;var raw limitedProbeOutput;cmd.Stdout=&raw;cmd.Stderr=io.Discard
 if err:=cmd.Run();err!=nil{if ctx.Err()!=nil{return 0,0,ctx.Err()};return 0,0,errCopyUnsafeCut}
 return decodeCopyVideoConfig(raw.Bytes())
}

func inspectCopyFrames(parent context.Context,file *os.File)(copyFrameIndex,error){
 ctx,cancel:=context.WithTimeout(parent,15*time.Second);defer cancel()
 release,err:=acquireExportProbe(ctx);if err!=nil{return copyFrameIndex{},err};defer release()
 origin,nalLength,err:=copyVideoOrigin(ctx,file);if err!=nil{return copyFrameIndex{},err}
 cmd:=exec.CommandContext(ctx,"ffprobe","-v","error","-protocol_whitelist","file,pipe","-format_whitelist","mov","-f","mov","-i","/proc/self/fd/3","-select_streams","v:0","-show_entries","packet=pts_time,dts_time,size,pos,flags","-of","compact=p=0")
 cmd.ExtraFiles=[]*os.File{file};cmd.WaitDelay=2*time.Second;var raw copyProbeOutput;cmd.Stdout=&raw;cmd.Stderr=io.Discard
 if err:=cmd.Run();err!=nil{if ctx.Err()!=nil{return copyFrameIndex{},ctx.Err()};return copyFrameIndex{},errCopyUnsafeCut}
 index:=copyFrameIndex{origin:origin}
 for _,line:=range strings.Split(raw.String(),"\n"){
  fields:=copyPacketFields(line)
  if fields==nil || !strings.Contains(fields["flags"],"K"){continue}
  pts,err:=preparedMediaSeconds(fields["pts_time"]);if err!=nil{return index,errCopyUnsafeCut}
  dts,err:=preparedMediaSeconds(fields["dts_time"]);if err!=nil{return index,errCopyUnsafeCut}
  pos,posErr:=strconv.ParseInt(fields["pos"],10,64);size,sizeErr:=strconv.ParseInt(fields["size"],10,64)
  if posErr!=nil || sizeErr!=nil || pos<0 || size<int64(nalLength+1) || size>copyKeyPacketLimit{return index,errCopyUnsafeCut}
  sample:=make([]byte,size)
  if _,err:=file.ReadAt(sample,pos);err!=nil{return index,errCopyUnsafeCut}
  if !nalHasIDRWithLength(sample,nalLength){continue}
  relative:=pts-origin
  if relative<0 || dts>pts{return index,errCopyUnsafeCut}
  value:=time.Duration(math.Round(relative*float64(time.Second)))
  if len(index.keys)>0 && value<=index.keys[len(index.keys)-1]{return index,errCopyUnsafeCut}
  index.keys=append(index.keys,value)
  index.ends=append(index.ends,time.Duration(math.Round((dts-origin)*float64(time.Second))))
 }
 if len(index.keys)==0{return index,errCopyUnsafeCut}
 return index,nil
}
func copyBoundary(keys []time.Duration,target,limit time.Duration,later bool)(time.Duration,error){
 if target<0 || target>limit{return 0,errExportPlanInvalid}
 if target==limit{return limit,nil}
 pos:=sort.Search(len(keys),func(i int)bool{return keys[i]>=target})
 if pos<len(keys) && keys[pos]==target{return target,nil}
 if later{if pos<len(keys) && keys[pos]<=limit{return keys[pos],nil};return limit,nil}
 if pos==0{return 0,errCopyUnsafeCut};return keys[pos-1],nil
}

// copyOutpoint is the media time where the concat demuxer stops reading a part.
// When the cut ends on an IDR frame, that is the frame's decode time, so the IDR
// frame and the frames after it are not included. Otherwise the end of the part.
func copyOutpoint(index copyFrameIndex,part exportPlanPart)float64{
 if part.Out<part.Clip.End.Sub(part.Clip.Start){
  pos:=sort.Search(len(index.keys),func(i int)bool{return index.keys[i]>=part.Out})
  if pos<len(index.keys) && index.keys[pos]==part.Out && pos<len(index.ends){return index.origin+index.ends[pos].Seconds()}
 }
 return index.origin+part.Out.Seconds()
}
// The planner owns these pins exclusively. Keep the profiles with their original
// descriptors; only the resulting plan and frame indices may escape to rendering.
type inspectedPlanningInputs struct {
 pins *pinnedExport
 files []*os.File
 profiles []preparedMediaProfile
}
func inspectPlanningInputs(ctx context.Context,pins *pinnedExport)(*inspectedPlanningInputs,error){
 if len(pins.files)==0 || len(pins.files)!=len(pins.identities){return nil,errExportPlanInvalid}
 if err:=pins.validate(ctx);err!=nil{return nil,err}
 inputs:=&inspectedPlanningInputs{pins:pins,files:append([]*os.File(nil),pins.files...),profiles:make([]preparedMediaProfile,len(pins.files))}
 for i,file:=range inputs.files{
  profile,err:=inspectPreparedMediaProfile(ctx,file);if err!=nil{return nil,err}
  inputs.profiles[i]=profile
 }
 if err:=pins.validate(ctx);err!=nil{return nil,err}
 return inputs,nil
}
func (inputs *inspectedPlanningInputs) planKeyframeCopy(ctx context.Context,requested exportPlan)(exportPlan,[]copyFrameIndex,error){
 pins:=inputs.pins
 n:=len(requested.Parts)
 if n==0 || n!=len(inputs.profiles) || n!=len(inputs.files) || n!=len(pins.files) || n!=len(pins.identities){return exportPlan{},nil,errExportPlanInvalid}
 if err:=pins.validate(ctx);err!=nil{return exportPlan{},nil,err}
 for i,part:=range requested.Parts{
  if inputs.files[i]!=pins.files[i] || part.Clip.identity==nil || !sameMediaFile(part.Clip.identity,pins.identities[i]){return exportPlan{},nil,errRecordingChanged}
  if len(inputs.profiles[i].Streams)==0{return exportPlan{},nil,errPreparedMediaProfile}
 }
 indices:=make([]copyFrameIndex,len(requested.Parts));parts:=requested.clips()
 start,end:=requested.Start,requested.End
 for i,part:=range requested.Parts{
  index,err:=inspectCopyFrames(ctx,pins.files[i]);if err!=nil{return exportPlan{},nil,err}
  profile:=inputs.profiles[i]
  if len(profile.Streams)==2{rate,err:=preparedMediaSeconds(profile.Streams[1].SampleRate);if err!=nil || rate<=0{return exportPlan{},nil,errPreparedMediaProfile};index.audioAllowance=time.Duration(math.Ceil(1024/rate*float64(time.Second)))}
  duration:=part.Clip.End.Sub(part.Clip.Start)
  in,err:=copyBoundary(index.keys,part.In,duration,false);if err!=nil{return exportPlan{},nil,err}
  out,err:=copyBoundary(index.keys,part.Out,duration,true);if err!=nil{return exportPlan{},nil,err}
  if i==0{start=part.Clip.Start.Add(in)}else if in!=0{return exportPlan{},nil,errCopyUnsafeCut}
  if i==len(indices)-1{end=part.Clip.Start.Add(out)}else if out!=duration{return exportPlan{},nil,errCopyUnsafeCut}
  indices[i]=index
 }
 plan,err:=buildExportPlan(parts,timelineWindow{Start:start,End:end});if err!=nil{return plan,nil,err}
 plan.inheritOmissions(requested)
 if err:=validateCopyExtensionWithin(requested,plan,copyExtensionLimit(ctx));err!=nil{return plan,nil,err}
 return plan,indices,pins.validate(ctx)
}
// copyShortfalls returns, per part, how much shorter the recording's media is than its name when the
// part reaches the end of the recording. The concat demuxer places the next part at the sum of the
// duration directives, so a directive that counts time the media does not hold leaves a pause at the
// join. A recording that holds all of its named time, or a part that stops short of the recording's
// end, has no shortfall.
func copyShortfalls(ctx context.Context,pins *pinnedExport,plan exportPlan)([]time.Duration,error){
 shortfall:=make([]time.Duration,len(plan.Parts))
 for i,part:=range plan.Parts{
  named:=part.Clip.End.Sub(part.Clip.Start)
  if part.Out<named{continue}
  actual,err:=probeVideoDuration(ctx,pins.files[i]);if err!=nil{return nil,err}
  if actual<=0 || actual>=named{continue}
  short:=named-actual
  if short>=part.End.Sub(part.Start){return nil,errCopyUnsafeCut}
  shortfall[i]=short
  if short>copyShortMediaNote{log.Printf("export copy: a recording for camera %s holds %s of media but is named for %s; the join follows the media",part.Clip.CameraID,actual.Round(time.Millisecond),named)}
 }
 return shortfall,nil
}
func renderKeyframeCopy(ctx context.Context,pins *pinnedExport,plan exportPlan,indices []copyFrameIndex,output *os.File,limit int64)error{
 if len(indices)!=len(plan.Parts) || len(pins.files)!=len(indices){return errExportPlanInvalid}
 plan.logNotes()
 if err:=pins.validate(ctx);err!=nil{return err}
 info,err:=output.Stat();if err!=nil || info.Size()!=0 || !info.Mode().IsRegular(){return errExportPlanInvalid}
 profiles:=make([]preparedMediaProfile,len(indices))
 for i:=range profiles{profiles[i],err=inspectPreparedMediaProfile(ctx,pins.files[i]);if err!=nil{return err};if i>0 && !compatiblePreparedCopy(profiles[0],profiles[i]){return errPreparedMediaProfile}}
 shortfall,err:=copyShortfalls(ctx,pins,plan);if err!=nil{return err}
 manifest,err:=os.CreateTemp("","simplenvr-keycopy-*.ffconcat");if err!=nil{return err};defer manifest.Close();defer os.Remove(manifest.Name())
 if err:=os.Remove(manifest.Name());err!=nil{return err}
 if _,err:=io.WriteString(manifest,"ffconcat version 1.0\n");err!=nil{return err}
 // Sum the exact durations sent to concat. The name-based estimate already
 // deducts rounding overlaps, which can represent the same measured shortfall.
 var expected time.Duration
 for i,part:=range plan.Parts{
  portion:=part.End.Sub(part.Start)-shortfall[i]
  expected+=portion
  if _,err:=fmt.Fprintf(manifest,"file '/proc/self/fd/%d'\ninpoint %.9f\noutpoint %.9f\nduration %s\n",i+4,indices[i].origin+part.In.Seconds(),copyOutpoint(indices[i],part),trimSeconds(portion));err!=nil{return err}
 }
 if _,err:=manifest.Seek(0,io.SeekStart);err!=nil{return err}
 // Keep concat's presentation origin at zero rather than rebasing to an
 // earlier seek-preroll packet. Negative video DTS is required for B-frames.
 args:=[]string{"-hide_banner","-loglevel","error","-nostdin","-copyts","-protocol_whitelist","file,pipe","-format_whitelist","concat,mov","-f","concat","-safe","0","-auto_convert","0","-i","/proc/self/fd/3","-map","0:v:0"}
 if len(profiles[0].Streams)==2{
  // Drop only audio packets presented before the selected interval. The
  // noise bitstream filter is used solely as a packet selector: amount=0
  // preserves every retained AAC payload, with no decoding or re-encoding.
  args=append(args,"-map","0:a:0","-bsf:a","noise=amount=0:drop='lt(pts,0)'")
 }
 // The concat inpoints/outpoints select the packet range. Do not apply a
 // second output-duration cutoff to the reordered, concatenated timestamps.
 args=append(args,"-c","copy","-avoid_negative_ts","disabled","-use_editlist","1","-f","mp4","-movflags","frag_keyframe+delay_moov","pipe:1")
 writer:=&boundedExportJobWriter{ctx:ctx,file:output,limit:limit}
 cmd:=ffmpegCommand(ctx,args...);cmd.ExtraFiles=append([]*os.File{manifest},pins.files...);cmd.Stdout=writer;cmd.Stderr=io.Discard
 err=cmd.Run();if writer.exceeded{return errExportJobSize};if ctx.Err()!=nil{return ctx.Err()};if err!=nil{return err}
 produced,err:=inspectPreparedMediaProfile(ctx,output);if err!=nil{return err};if len(produced.Streams)!=len(profiles[0].Streams){return errPreparedMediaProfile}
 // One trimmed clip is cut at exact offsets, so it keeps the tight limit. Several clips are joined by names that
 // round at each end, so they get the name rounding allowance. The reference is the joined footage, which a
 // joined gap or a recording shorter than its name makes shorter than the window.
 tolerance:=100*time.Millisecond;if len(plan.Parts)>1{tolerance=exportDurationSlack}
 duration,err:=probeVideoDuration(ctx,output);if err!=nil{return err};delta:=duration-expected;if delta<0{delta=-delta};if delta>tolerance{return errCopyUnsafeCut}
 // Decode the candidate without changing it. No undecodable random-access
 // start is advertised as a ready download. Time/resource limits still apply.
 validate:=ffmpegCommand(ctx,"-hide_banner","-loglevel","error","-nostdin","-xerror","-protocol_whitelist","file,pipe","-format_whitelist","mov","-f","mov","-i","/proc/self/fd/3","-map","0:v:0","-map","0:a:0?","-f","null","-")
 validate.ExtraFiles=[]*os.File{output};validate.Stdout=io.Discard;validate.Stderr=io.Discard
 if err:=validate.Run();err!=nil{if ctx.Err()!=nil{return ctx.Err()};return errCopyUnsafeCut}
 return pins.validate(ctx)
}
