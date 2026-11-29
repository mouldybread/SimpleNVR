package main

import (
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
)

func addCameraHandler(w http.ResponseWriter,r *http.Request) {
 if serveAddCameraAt(w,r,nvr,"/recordings",realCameraRegistrationOps(),nvr.save) {camerasHandler(w,r)}
}

func deleteCameraHandler(w http.ResponseWriter,r *http.Request) {
 req,ok:=decodeRecordingRequest(w,r);if !ok {return}
 if err:=deleteManagedCameras(r.Context(),nvr,[]string{req.ID},cameraDeletionDependencies(nvr));err!=nil {cameraDeletionError(w,err);return}
 camerasHandler(w,r)
}

func deleteAllCamerasHandler(w http.ResponseWriter,r *http.Request) {
 if r.Method!=http.MethodPost {w.Header().Set("Allow","POST");http.Error(w,"Method not allowed",405);return}
 if err:=deleteManagedCameras(r.Context(),nvr,nil,cameraDeletionDependencies(nvr));err!=nil {cameraDeletionError(w,err);return}
 camerasHandler(w,r)
}

var (
 errRetentionRequestInvalid=errors.New("Invalid request")
 errRetentionDaysRequired=errors.New("retention_days is required")
 errRetentionDaysRange=errors.New("Retention days must be between 0 and 365")
)

// decodeRetentionRequest requires retention_days, so a body that omits it cannot be
// read as 0 and silently turn age cleanup off. 0 (no age limit) must be sent explicitly.
func decodeRetentionRequest(r *http.Request) (string,int,error) {
 var data struct {ID string `json:"id"`;RetentionDays *int `json:"retention_days"`}
 if err:=json.NewDecoder(r.Body).Decode(&data);err!=nil {return "",0,errRetentionRequestInvalid}
 if data.RetentionDays==nil {return "",0,errRetentionDaysRequired}
 if *data.RetentionDays<0 || *data.RetentionDays>maxCameraRetentionDays {return "",0,errRetentionDaysRange}
 return data.ID,*data.RetentionDays,nil
}

func updateRetentionHandler(w http.ResponseWriter,r *http.Request) {
 id,days,err:=decodeRetentionRequest(r)
 if err!=nil {http.Error(w,err.Error(),400);return}
 if err:=setCameraRetention(nvr,id,days);err!=nil {
  status:=400;if err==errCameraMissing {status=404}
  http.Error(w,err.Error(),status);return
 }
 finishCameraUpdate(w,r)
}

func updateRetentionAllHandler(w http.ResponseWriter,r *http.Request) {
 _,days,err:=decodeRetentionRequest(r)
 if err!=nil {http.Error(w,err.Error(),400);return}
 if err:=setAllCameraRetention(nvr,days);err!=nil {http.Error(w,err.Error(),400);return}
 finishCameraUpdate(w,r)
}

func updateRecordingModeHandler(w http.ResponseWriter,r *http.Request) {
 req,ok:=decodeRecordingRequest(w,r);if !ok {return}
 if err:=nvr.transitionRecordingAndSave(req.ID,"mode",req.Mode,runRecordingWorker,checkRecordingStorage,nvr.save);err!=nil {recordingError(w,err);return}
 camerasHandler(w,r)
}

func startRecordingHandler(w http.ResponseWriter,r *http.Request) {
 req,ok:=decodeRecordingRequest(w,r);if !ok {return}
 if err:=nvr.transitionRecordingAndSave(req.ID,"start","",runRecordingWorker,checkRecordingStorage,nvr.save);err!=nil {recordingError(w,err);return}
 camerasHandler(w,r)
}

func stopRecordingHandler(w http.ResponseWriter,r *http.Request) {
 req,ok:=decodeRecordingRequest(w,r);if !ok {return}
 if err:=nvr.transitionRecordingAndSave(req.ID,"stop","",runRecordingWorker,checkRecordingStorage,nvr.save);err!=nil {recordingError(w,err);return}
 camerasHandler(w,r)
}

func reorderCamerasHandler(w http.ResponseWriter,r *http.Request) {
 if r.Method!=http.MethodPost {http.Error(w,"Method not allowed",405);return}
 var data struct {Order []string `json:"order"`}
 if err:=json.NewDecoder(r.Body).Decode(&data);err!=nil {http.Error(w,"Invalid request",400);return}
 nvr.mu.Lock()
 seen:=make(map[string]bool)
 for _,id:=range data.Order {
  if _,exists:=nvr.cameras[id];!exists || seen[id] {nvr.mu.Unlock();http.Error(w,"Order must contain each camera exactly once",400);return}
  seen[id]=true
 }
 if len(data.Order)!=len(nvr.cameras) {nvr.mu.Unlock();http.Error(w,"Order must contain each camera exactly once",400);return}
 nvr.cameraOrder=append([]string(nil),data.Order...)
 nvr.mu.Unlock()
 if err:=nvr.save();err!=nil {http.Error(w,"Failed to save camera order",500);return}
 w.Header().Set("Content-Type","application/json")
 json.NewEncoder(w).Encode(map[string]string{"status":"ok"})
}

func camerasHandler(w http.ResponseWriter,r *http.Request) {
 type CameraView struct {
  ID string
  Name string
  RTSPUrl string
  RecordDir string
  IsRecording bool
  RecordingMode RecordingMode
  RetentionDisplay int
  ModeDisplay string
  DiskUsage string
  RecordingHealth continuousRecordingNotice
 }
 nvr.mu.RLock()
 cameras:=make([]CameraView,0,len(nvr.cameraOrder))
 for _,id:=range nvr.cameraOrder {
  cam:=nvr.cameras[id]
  if cam==nil {continue}
  days:=cam.RetentionDays
  mode:="Continuous";if cam.RecordingMode==ModeEventBased {mode="Event Based"} else if cam.RecordingMode==ModeNoRecording {mode="No Recording"}
  health:=continuousRecordingNotice{}
  if cam.IsRecording && cam.RecordingMode==ModeContinuous {health=snapshotContinuousHealth(cam)}
  cameras=append(cameras,CameraView{ID:cam.ID,Name:cam.Name,RTSPUrl:cam.RTSPUrl,RecordDir:cam.RecordDir,IsRecording:cam.IsRecording,RecordingMode:cam.RecordingMode,RetentionDisplay:days,ModeDisplay:mode,RecordingHealth:health})
 }
 nvr.mu.RUnlock()
 // Disk usage is computed outside nvr.mu, bounded by a render deadline and by the
 // request context; a slow camera shows unavailable and keeps warming the cache.
 dirs:=make([]string,len(cameras))
 for i:=range cameras {dirs[i]=cameras[i].RecordDir}
 for i,usage:=range recordingDiskUsage.render(r.Context(),dirs) {cameras[i].DiskUsage=usage}
 if err:=templates.ExecuteTemplate(w,"cameras.html",cameras);err!=nil {http.Error(w,err.Error(),500)}
}

func formatBytes(bytes int64) string {
 const unit=1024
 if bytes<unit {return fmt.Sprintf("%d B",bytes)}
 div,exp:=int64(unit),0
 for n:=bytes/unit;n>=unit;n/=unit {div*=unit;exp++}
 return fmt.Sprintf("%.1f %cB",float64(bytes)/float64(div),"KMGTPE"[exp])
}
