package main

import (
 "bytes"
 "encoding/json"
 "errors"
 "io"
 "log"
 "math"
 "net/http"
 "strconv"
 "sync"
 "time"
)

// The ceiling is the highest filesystem-used percentage the owner accepts. The prune
// job (filesystem_prune.go) reads it; a successful change asks that job for a pass.
const (
 defaultMaxFilesystemUsedPercent=80
 minMaxFilesystemUsedPercent=10
 maxMaxFilesystemUsedPercent=95
 filesystemPruneMarginPercent=2
 maxFilesystemCeilingRequestBytes=1024
)

var errFilesystemCeiling=errors.New("max_filesystem_used_percent must be a whole number from 10 to 95")

type filesystemCeilingSetting struct {
 mu sync.RWMutex
 percent int
}

func (s *filesystemCeilingSetting) get() int {s.mu.RLock();defer s.mu.RUnlock();return s.percent}
func (s *filesystemCeilingSetting) set(percent int) {s.mu.Lock();s.percent=percent;s.mu.Unlock()}

var recordingFilesystemCeiling=&filesystemCeilingSetting{percent:defaultMaxFilesystemUsedPercent}

// Serialize the comparison with other ceiling updates, not with readers.
var filesystemCeilingUpdateMu sync.Mutex

func validateFilesystemCeiling(percent int) error {
 if percent<minMaxFilesystemUsedPercent || percent>maxMaxFilesystemUsedPercent {return errFilesystemCeiling}
 return nil
}

// filesystemPruneTrigger is derived from the ceiling and never stored.
func filesystemPruneTrigger(ceiling int) int {return ceiling-filesystemPruneMarginPercent}

// parseFilesystemCeilingValue accepts only a JSON integer literal in range. A
// string, fraction, exponent, null or boolean is refused.
func parseFilesystemCeilingValue(raw []byte) (int,error) {
 percent,err:=strconv.Atoi(string(bytes.TrimSpace(raw)))
 if err!=nil {return 0,errFilesystemCeiling}
 if err=validateFilesystemCeiling(percent);err!=nil {return 0,err}
 return percent,nil
}

// storedFilesystemCeiling reads the top-level key from configuration. A missing key
// is the default; a present but invalid value is an error.
func storedFilesystemCeiling(raw []byte) (int,error) {
 var doc struct {Value json.RawMessage `json:"max_filesystem_used_percent"`}
 if err:=json.Unmarshal(raw,&doc);err!=nil {return 0,err}
 if doc.Value==nil {return defaultMaxFilesystemUsedPercent,nil}
 return parseFilesystemCeilingValue(doc.Value)
}

// persistedDocument is what is written to cameras.json. persistedState stays a
// three-field struct so existing positional literals keep compiling; the embedded
// fields are written at the top level beside the ceiling.
type persistedDocument struct {
 persistedState
 MaxFilesystemUsedPercent int `json:"max_filesystem_used_percent"`
}

type filesystemCeilingResponse struct {
 Ceiling int `json:"max_filesystem_used_percent"`
 Trigger int `json:"filesystem_prune_trigger_percent"`
 Used *float64 `json:"filesystem_used_percent"`
 ObservedAt *time.Time `json:"filesystem_observed_at"`
}

type filesystemCeilingDeps struct {
 setting *filesystemCeilingSetting
 read func(string) (filesystemUsage,error)
 // save commits the proposed value to setting only on success.
 save func(int) error
 // onChange, when set, runs after a successful save so a changed ceiling can be
 // acted on without waiting for the next scheduled pass.
 onChange func()
}

func filesystemCeilingSnapshot(deps filesystemCeilingDeps) filesystemCeilingResponse {
 ceiling:=deps.setting.get()
 resp:=filesystemCeilingResponse{Ceiling:ceiling,Trigger:filesystemPruneTrigger(ceiling)}
 usage,err:=deps.read(recordingsRoot)
 if err==nil && !math.IsNaN(usage.UsedPercent) && !math.IsInf(usage.UsedPercent,0) {
  used:=math.Round(usage.UsedPercent*10)/10
  observed:=usage.ObservedAt
  resp.Used=&used;resp.ObservedAt=&observed
 }
 return resp
}

func writeFilesystemCeiling(w http.ResponseWriter,deps filesystemCeilingDeps) {
 w.Header().Set("Content-Type","application/json")
 w.Header().Set("X-Content-Type-Options","nosniff")
 json.NewEncoder(w).Encode(filesystemCeilingSnapshot(deps))
}

func updateFilesystemCeiling(w http.ResponseWriter,r *http.Request,deps filesystemCeilingDeps) {
 r.Body=http.MaxBytesReader(w,r.Body,maxFilesystemCeilingRequestBytes)
 dec:=json.NewDecoder(r.Body)
 dec.DisallowUnknownFields()
 var req struct {Value json.RawMessage `json:"max_filesystem_used_percent"`}
 if err:=dec.Decode(&req);err!=nil || req.Value==nil {http.Error(w,errFilesystemCeiling.Error(),400);return}
 var extra interface{}
 if err:=dec.Decode(&extra);err!=io.EOF {http.Error(w,errFilesystemCeiling.Error(),400);return}
 percent,err:=parseFilesystemCeilingValue(req.Value)
 if err!=nil {http.Error(w,err.Error(),400);return}
 filesystemCeilingUpdateMu.Lock()
 previous:=deps.setting.get()
 err=deps.save(percent)
 filesystemCeilingUpdateMu.Unlock()
 if err!=nil {
  log.Printf("Saving filesystem usage ceiling failed: %v",err)
  http.Error(w,"Failed to save filesystem usage ceiling",500)
  return
 }
 if percent!=previous && deps.onChange!=nil {deps.onChange()}
 writeFilesystemCeiling(w,deps)
}

func serveFilesystemCeiling(w http.ResponseWriter,r *http.Request,deps filesystemCeilingDeps) {
 w.Header().Set("Cache-Control","no-store")
 switch r.Method {
 case http.MethodGet:
  writeFilesystemCeiling(w,deps)
 case http.MethodPost:
  updateFilesystemCeiling(w,r,deps)
 default:
  w.Header().Set("Allow","GET, POST")
  http.Error(w,"Method not allowed",405)
 }
}

func filesystemCeilingHandler(w http.ResponseWriter,r *http.Request) {
 serveFilesystemCeiling(w,r,filesystemCeilingDeps{
  setting:recordingFilesystemCeiling,read:readFilesystemUsage,
  save:func(percent int) error {return nvr.saveAtWithCeiling(configFile,atomicWrite,&percent)},
  onChange:recordingFilesystemPruner.requestPass,
 })
}
