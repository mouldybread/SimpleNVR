package main

import (
 "strings"
 "testing"
 "time"
)

func audioSpanFixture(videoDuration string) ([]preparedMediaProfile,exportPlan) {
 base:=time.Date(2026,11,10,0,0,0,0,time.UTC)
 profile:=preparedMediaProfile{Streams:[]preparedMediaStream{
  {Type:"video",Codec:"h264",Width:640,Height:360,Pixel:"yuv420p",Start:"0.000000",Duration:videoDuration},
  {Type:"audio",Codec:"aac",SampleRate:"48000",Channels:2,Layout:"stereo",Start:"0.000000"},
 }}
 clip:=recordingInterval{CameraID:"front",Path:"a",Start:base,End:base.Add(10*time.Second),Size:1}
 plan:=exportPlan{Start:base,End:base.Add(10*time.Second),Parts:[]exportPlanPart{{Clip:clip,Start:base,End:base.Add(10*time.Second),In:0,Out:10*time.Second}}}
 return []preparedMediaProfile{profile},plan
}

// A recording whose media stops before its stamped end must not get audio padded out to the stamped end: the
// audio would outlast the video and the joined tracks would drift apart.
func TestAccurateAudioFollowsTheVideoThatExists(t *testing.T) {
 for _,tc:=range []struct{name,videoDuration string;want time.Duration}{
  {"media-ends-a-second-early","9.000000",9*time.Second},
  {"within-name-rounding","9.900000",10*time.Second},
  {"full-length","10.000000",10*time.Second},
  {"unknown-duration","N/A",10*time.Second},
 } {t.Run(tc.name,func(t *testing.T){
  profiles,plan:=audioSpanFixture(tc.videoDuration)
  args,err:=preparedAccurateArguments(profiles,plan);if err!=nil {t.Fatal(err)}
  joined:=strings.Join(args," ")
  if !strings.Contains(joined,"apad=whole_dur="+trimSeconds(tc.want)+",atrim=duration="+trimSeconds(tc.want)) {t.Fatalf("audio span is not %s: %s",tc.want,joined)}
 })}
}
