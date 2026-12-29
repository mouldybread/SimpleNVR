package main

import (
 "context"
 "encoding/json"
 "errors"
 "net/http/httptest"
 "os"
 "path/filepath"
 "sync"
 "testing"
 "time"
)

type publishedAdmissionWaitContext struct {context.Context;waiting chan struct{};once sync.Once}
func (ctx *publishedAdmissionWaitContext) Done() <-chan struct{} {ctx.once.Do(func(){close(ctx.waiting)});return ctx.Context.Done()}
type publishedAdmissionOutcome struct {result publishedDeleteResult;err error}
func publishedAdmissionResult(t *testing.T,ch <-chan publishedAdmissionOutcome) publishedAdmissionOutcome {
 t.Helper();select {case value:=<-ch:return value;case <-time.After(3*time.Second):t.Fatal("published deletion admission did not join");return publishedAdmissionOutcome{}}
}
func publishedAdmissionFixture(t *testing.T) (*NVR,*Camera,publishedDeletionTarget) {
 t.Helper();n,cam:=lifecycleFixture(ModeContinuous);cam.RecordDir=t.TempDir()
 putCleanupFixture(t,filepath.Join(cam.RecordDir,"a.mp4"),"bytes")
 return n,cam,publishedDeletionTarget{cam.ID,cam.RecordDir,cam}
}

func TestPublishedAdmissionRevalidatesWaitedTargets(t *testing.T) {
 for _,change:=range []string{"replace","id","path","remove","shutdown","cancel"} {t.Run(change,func(t *testing.T){
  n,cam,target:=publishedAdmissionFixture(t)
  owner,err:=recordingMediaOwnership.acquire(context.Background());if err!=nil {t.Fatal(err)};defer owner.release()
  parent,cancel:=context.WithCancel(context.Background());defer cancel()
  ctx:=&publishedAdmissionWaitContext{Context:parent,waiting:make(chan struct{})}
  called:=false;done:=make(chan publishedAdmissionOutcome,1)
  go func(){result,err:=deleteRegisteredPublished(ctx,n,target,func(ctx context.Context,lease *mediaMutationLease,dir string,guard func() error)(publishedDeleteResult,error){called=true;return deleteAllPublishedLeased(ctx,lease,dir,guard)});done<-publishedAdmissionOutcome{result,err}}()
  awaitShutdownStep(t,ctx.waiting,"explicit deletion did not reach media wait")
  requireRegistryAvailable(t,n)
  n.mu.Lock()
  switch change {case "replace":n.cameras[target.id]=&Camera{ID:target.id};case "id":cam.ID="changed";case "path":cam.RecordDir="changed";case "remove":delete(n.cameras,target.id);case "shutdown":n.shuttingDown.Store(true)}
  n.mu.Unlock()
  if change=="cancel" {cancel()} else {owner.release()}
  outcome:=publishedAdmissionResult(t,done)
  want:=errRecordingStateChanged;if change=="shutdown" {want=errRecorderShuttingDown};if change=="cancel" {want=context.Canceled}
  if !errors.Is(outcome.err,want) || called || outcome.result.Count!=0 || outcome.result.Failures!=1 {t.Fatal(outcome,called)}
  if got,err:=os.ReadFile(filepath.Join(target.dir,"a.mp4"));err!=nil || string(got)!="bytes" {t.Fatal("refused target bytes changed",err)}
  if change=="cancel" && !owner.held() {t.Fatal("canceled waiter disturbed owner")}
 })}
}

func TestPublishedAdmissionGuardReachesFilesystemEngine(t *testing.T) {
 n,cam,target:=publishedAdmissionFixture(t)
 result,err:=deleteRegisteredPublished(context.Background(),n,target,func(ctx context.Context,lease *mediaMutationLease,dir string,guard func() error)(publishedDeleteResult,error){
  n.mu.Lock();cam.RecordDir="changed";n.mu.Unlock()
  return deleteAllPublishedLeased(ctx,lease,dir,guard)
 })
 if !errors.Is(err,errRecordingStateChanged) || result.Count!=0 || result.Failures!=1 {t.Fatal(result,err)}
 if _,err:=os.Stat(filepath.Join(target.dir,"a.mp4"));err!=nil {t.Fatal(err)}
 if len(recordingMediaOwnership.token)!=0 {t.Fatal("refusal leaked lease")}
}

func TestManagedPublishedDeletionReportsPartialResultsWithoutRegistryLock(t *testing.T) {
 n,_,_:=publishedAdmissionFixture(t)
 entered,release,finished:=make(chan struct{}),make(chan struct{}),make(chan struct{})
 var once sync.Once;defer once.Do(func(){close(release)})
 w:=httptest.NewRecorder()
 go func(){defer close(finished);serveManagedPublishedDeletion(w,httptest.NewRequest("POST","/api/recordings/delete-all",nil),n,onePublishedStep(func(_ context.Context,lease *mediaMutationLease,_ string,guard func() error)(publishedDeleteResult,error){
  if !lease.held() {t.Error("callback has no lease")};if err:=guard();err!=nil {t.Error(err)}
  close(entered);<-release
  return publishedDeleteResult{Count:1,Bytes:1048576,Failures:2},errors.New("injected partial failure")
 }))}()
 awaitShutdownStep(t,entered,"filesystem callback not entered")
 requireRegistryAvailable(t,n)
 if len(recordingMediaOwnership.token)!=1 {t.Fatal("filesystem phase lost ownership")}
 once.Do(func(){close(release)});awaitShutdownStep(t,finished,"handler did not join")
 var body struct {Success bool `json:"success"`;Deleted int `json:"deleted"`;Size float64 `json:"size_mb"`;Failures int `json:"failures"`}
 if err:=json.Unmarshal(w.Body.Bytes(),&body);err!=nil {t.Fatal(err)}
 if w.Code!=200 || body.Success || body.Deleted!=1 || body.Size!=1 || body.Failures!=2 {t.Fatal(w.Code,body)}
 if len(recordingMediaOwnership.token)!=0 {t.Fatal("partial result leaked lease")}
}

func TestPublishedDeletionProductionEntryUsesLeasedEngine(t *testing.T) {
 n,cam,_:=publishedAdmissionFixture(t)
 for name,data:=range map[string]string{"partial_partial.mp4":"partial","active.mp4.tmp":"tmp","temp/event/input.mp4":"input","buffer/pre.mp4":"pre"} {putCleanupFixture(t,filepath.Join(cam.RecordDir,name),data)}
 old:=nvr;nvr=n;defer func(){nvr=old}()
 w:=httptest.NewRecorder();deleteAllRecordingsHandler(w,httptest.NewRequest("POST","/api/recordings/delete-all",nil))
 var body struct {Success bool `json:"success"`;Deleted int `json:"deleted"`}
 if err:=json.Unmarshal(w.Body.Bytes(),&body);err!=nil {t.Fatal(err)}
 if w.Code!=200 || !body.Success || body.Deleted!=2 {t.Fatal(w.Code,body)}
 for _,name:=range []string{"a.mp4","partial_partial.mp4"} {if _,err:=os.Stat(filepath.Join(cam.RecordDir,name));!os.IsNotExist(err) {t.Fatal("published output not removed",name,err)}}
 for _,name:=range []string{"active.mp4.tmp","temp/event/input.mp4","buffer/pre.mp4"} {if _,err:=os.Stat(filepath.Join(cam.RecordDir,name));err!=nil {t.Fatal("evidence removed",name,err)}}
 if len(recordingMediaOwnership.token)!=0 {t.Fatal("production handler leaked lease")}
}

func TestManagedPublishedDeletionPreservesEarlierBulkSuccess(t *testing.T) {
 dir:=t.TempDir();putCleanupFixture(t,filepath.Join(dir,"a.mp4"),"bytes")
 unusable:=filepath.Join(t.TempDir(),"not-a-folder");putCleanupFixture(t,unusable,"file")
 n:=&NVR{cameras:map[string]*Camera{"a":{ID:"a",RecordDir:dir},"b":{ID:"b",RecordDir:unusable}}}
 w:=httptest.NewRecorder();serveManagedPublishedDeletion(w,httptest.NewRequest("POST","/api/recordings/delete-all",nil),n,deleteAllPublishedSteps)
 var body struct {Success bool `json:"success"`;Deleted int `json:"deleted"`;Failures int `json:"failures"`}
 if err:=json.Unmarshal(w.Body.Bytes(),&body);err!=nil {t.Fatal(err)}
 if body.Success || body.Deleted!=1 || body.Failures!=1 {t.Fatal(body)}
 if len(n.cameras)!=2 {t.Fatal("recording deletion changed registrations")}
 if _,err:=os.Stat(filepath.Join(dir,"a.mp4"));!os.IsNotExist(err) {t.Fatal("pretend rollback",err)}
}

func TestManagedPublishedDeletionMethodShutdownAndNilOperation(t *testing.T) {
 n,_,target:=publishedAdmissionFixture(t)
 n.shuttingDown.Store(true)
 w:=httptest.NewRecorder();serveManagedPublishedDeletion(w,httptest.NewRequest("GET","/",nil),n,nil)
 if w.Code!=405 || w.Header().Get("Allow")!="POST" {t.Fatal(w.Code)}
 w=httptest.NewRecorder();serveManagedPublishedDeletion(w,httptest.NewRequest("POST","/",nil),n,nil)
 if w.Code!=503 {t.Fatal(w.Code)}
 n.shuttingDown.Store(false)
 result,err:=deleteRegisteredPublished(context.Background(),n,target,nil)
 if err==nil || result.Failures!=1 || result.Count!=0 {t.Fatal(result,err)}
 result,err=deleteRegisteredPublished(context.Background(),n,target,func(context.Context,*mediaMutationLease,string,func() error)(publishedDeleteResult,error){return publishedDeleteResult{},errors.New("injected error without count")})
 if err==nil || result.Failures!=1 {t.Fatal(result,err)}
 if len(recordingMediaOwnership.token)!=0 {t.Fatal("callback error leaked lease")}
}

func onePublishedStep(operation publishedDeletionOperation) publishedDeletionSteps {
 return func(string) ([]publishedDeletionOperation,error) {return []publishedDeletionOperation{operation},nil}
}

// Deleting everything can take minutes. Stop must work and a finished recording must
// be able to get the lease while it runs.
func TestDeleteAllLeavesRecordingControlsAndPublicationAvailable(t *testing.T) {
 n,cam,_:=publishedAdmissionFixture(t)
 n.cameraOrder=[]string{cam.ID}
 entered,release,finished:=make(chan struct{}),make(chan struct{}),make(chan struct{})
 published:=make(chan struct{})
 var once sync.Once;defer once.Do(func(){close(release)})
 plan:=func(string) ([]publishedDeletionOperation,error) {return []publishedDeletionOperation{
  func(context.Context,*mediaMutationLease,string,func() error)(publishedDeleteResult,error){close(entered);<-release;return publishedDeleteResult{Count:1},nil},
  func(context.Context,*mediaMutationLease,string,func() error)(publishedDeleteResult,error){
   select {case <-published:default:t.Error("a waiting publisher did not get the lease between two steps")}
   return publishedDeleteResult{Count:1},nil
  },
 },nil}
 go func(){defer close(finished);serveManagedPublishedDeletion(httptest.NewRecorder(),httptest.NewRequest("POST","/api/recordings/delete-all",nil),n,plan)}()
 awaitShutdownStep(t,entered,"deletion not started")
 stopped:=make(chan struct{})
 go func(){
  defer close(stopped)
  if err:=n.transitionRecordingAndSave(cam.ID,"stop","",runRecordingWorker,checkRecordingStorage,func() error {return nil});err!=nil {t.Error(err)}
 }()
 awaitShutdownStep(t,stopped,"Stop waited for the deletion")
 go func(){
  lease,err:=recordingMediaOwnership.acquire(context.Background());if err!=nil {t.Error(err);return}
  close(published);lease.release()
 }()
 for deadline:=time.Now().Add(5*time.Second);recordingMediaOwnership.waiting.Load()==0; {
  if time.Now().After(deadline) {t.Fatal("publisher did not queue")}
  time.Sleep(time.Millisecond)
 }
 time.Sleep(20*time.Millisecond)
 once.Do(func(){close(release)});awaitShutdownStep(t,finished,"deletion did not finish")
}

func TestDeleteAllStepsCoverEveryDayAndTheCameraDirectory(t *testing.T) {
 n,cam,_:=publishedAdmissionFixture(t)
 days:=[]string{"20261224","20261225","20261226"}
 for _,day:=range days {for _,name:=range []string{"one.mp4","two.mp4"} {putCleanupFixture(t,filepath.Join(cam.RecordDir,day,name),"bytes")}}
 putCleanupFixture(t,filepath.Join(cam.RecordDir,"20261226","keep.txt"),"other")
 steps,err:=deleteAllPublishedSteps(cam.RecordDir);if err!=nil || len(steps)!=4 {t.Fatal(len(steps),err)}
 w:=httptest.NewRecorder();serveManagedPublishedDeletion(w,httptest.NewRequest("POST","/api/recordings/delete-all",nil),n,deleteAllPublishedSteps)
 var body struct {Success bool `json:"success"`;Deleted int `json:"deleted"`}
 if err:=json.Unmarshal(w.Body.Bytes(),&body);err!=nil {t.Fatal(err)}
 if !body.Success || body.Deleted!=7 {t.Fatal(body)}
 for _,day:=range days[:2] {if _,err:=os.Stat(filepath.Join(cam.RecordDir,day));!os.IsNotExist(err) {t.Fatal("empty day folder kept",day,err)}}
 if _,err:=os.Stat(filepath.Join(cam.RecordDir,"20261226","keep.txt"));err!=nil {t.Fatal("unrelated file removed",err)}
}

// One pass over the whole camera, for tests of the engine and its admission.
func deleteAllPublishedLeased(ctx context.Context,lease *mediaMutationLease,dir string,guard func() error) (publishedDeleteResult,error) {
 return deletePublishedLeased(ctx,lease,dir,func(string,time.Time) bool{return true},guard)
}
