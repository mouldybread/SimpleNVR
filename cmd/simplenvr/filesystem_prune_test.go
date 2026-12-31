package main

import (
 "bytes"
 "context"
 "errors"
 "log"
 "net/http"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "sync/atomic"
 "testing"
 "time"

 "golang.org/x/sys/unix"
)

type fakeUsage struct {
 mu sync.Mutex
 used float64
 available uint64
 err error
}

func (f *fakeUsage) read(string) (filesystemUsage,error) {
 f.mu.Lock();defer f.mu.Unlock()
 if f.err!=nil {return filesystemUsage{},f.err}
 return filesystemUsage{UsedPercent:f.used,AvailableBytes:f.available,ObservedAt:time.Now().UTC()},nil
}
func (f *fakeUsage) add(bytes uint64) {f.mu.Lock();f.available+=bytes;f.mu.Unlock()}
func (f *fakeUsage) setAvailable(bytes uint64) {f.mu.Lock();f.available=bytes;f.mu.Unlock()}
func (f *fakeUsage) setUsed(percent float64) {f.mu.Lock();f.used=percent;f.mu.Unlock()}
func (f *fakeUsage) setErr(err error) {f.mu.Lock();f.err=err;f.mu.Unlock()}

type syncBuffer struct {
 mu sync.Mutex
 b bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int,error) {s.mu.Lock();defer s.mu.Unlock();return s.b.Write(p)}
func (s *syncBuffer) String() string {s.mu.Lock();defer s.mu.Unlock();return s.b.String()}

func captureLog(t *testing.T) func() string {
 t.Helper()
 buf:=&syncBuffer{}
 previous:=log.Writer()
 log.SetOutput(buf)
 t.Cleanup(func(){log.SetOutput(previous)})
 return buf.String
}

func waitFor(t *testing.T,cond func() bool,what string) {
 t.Helper()
 deadline:=time.Now().Add(3*time.Second)
 for time.Now().Before(deadline) {
  if cond() {return}
  time.Sleep(5*time.Millisecond)
 }
 t.Fatalf("timed out waiting for %s",what)
}

type pruneFixture struct {
 t *testing.T
 n *NVR
 p *filesystemPruner
 fs *fakeUsage
 ceiling *filesystemCeilingSetting
 base string
 persists atomic.Int32
 freePerUnlink uint64
 fail map[string]error
 hook func(name string)
}

func newPruneFixture(t *testing.T,ids ...string) *pruneFixture {
 t.Helper()
 f:=&pruneFixture{t:t,base:t.TempDir(),fs:&fakeUsage{used:85,available:100<<20},ceiling:&filesystemCeilingSetting{percent:80},fail:map[string]error{}}
 f.n=&NVR{cameras:map[string]*Camera{},cameraOrder:[]string{},events:[]Event{}}
 for _,id:=range ids {
  dir:=filepath.Join(f.base,id)
  if err:=os.MkdirAll(dir,0755);err!=nil {t.Fatal(err)}
  f.n.cameras[id]=&Camera{ID:id,Name:id,RecordDir:dir,RecordingMode:ModeContinuous,RetentionDays:7}
  f.n.cameraOrder=append(f.n.cameraOrder,id)
 }
 f.p=newFilesystemPruner(f.n,f.ceiling,f.fs.read,func() error {f.persists.Add(1);return nil})
 f.p.unlink=func(fd int,name string,flags int) error {
  if f.hook!=nil && flags==0 {f.hook(name)}
  if err,bad:=f.fail[name];bad && flags==0 {return err}
  err:=unix.Unlinkat(fd,name,flags)
  if err==nil && flags==0 && strings.HasSuffix(name,".mp4") {f.fs.add(f.freePerUnlink)}
  return err
 }
 return f
}

func (f *pruneFixture) path(id,rel string) string {return filepath.Join(f.base,id,filepath.FromSlash(rel))}

func (f *pruneFixture) file(id,rel string) {
 f.t.Helper()
 path:=f.path(id,rel)
 if err:=os.MkdirAll(filepath.Dir(path),0755);err!=nil {f.t.Fatal(err)}
 if err:=os.WriteFile(path,[]byte("x"),0600);err!=nil {f.t.Fatal(err)}
}

func (f *pruneFixture) exists(id,rel string) bool {
 _,err:=os.Lstat(f.path(id,rel))
 return err==nil
}

func (f *pruneFixture) mustExist(id,rel string) {
 f.t.Helper()
 if !f.exists(id,rel) {f.t.Fatalf("%s/%s was removed",id,rel)}
}

func (f *pruneFixture) mustBeGone(id,rel string) {
 f.t.Helper()
 if f.exists(id,rel) {f.t.Fatalf("%s/%s still exists",id,rel)}
}

func (f *pruneFixture) threeDays(id string) {
 for _,day:=range []string{"20261101","20261102","20261103"} {
  f.file(id,day+"/seg1.mp4")
  f.file(id,day+"/seg2.mp4")
 }
}

func TestPruneBelowTriggerDeletesNothing(t *testing.T) {
 f:=newPruneFixture(t,"a")
 f.threeDays("a")
 f.fs.setUsed(77.9)
 f.p.runPass(context.Background())
 for _,day:=range []string{"20261101","20261102","20261103"} {f.mustExist("a",day+"/seg1.mp4")}
 if f.persists.Load()!=0 {t.Fatal("saved configuration without pruning")}
}

func TestPruneAtOrAboveTriggerRemovesOneOldestDayPerCamera(t *testing.T) {
 for _,used:=range []float64{78.0,79.5,91.5} {
  f:=newPruneFixture(t,"a","b")
  f.threeDays("a")
  f.threeDays("b")
  f.fs.setUsed(used)
  f.p.runPass(context.Background())
  for _,id:=range []string{"a","b"} {
   f.mustBeGone(id,"20261101")
   f.mustExist(id,"20261102/seg1.mp4")
   f.mustExist(id,"20261102/seg2.mp4")
   f.mustExist(id,"20261103/seg1.mp4")
  }
 }
}

func TestPruneUsesTheCeilingMinusTwo(t *testing.T) {
 f:=newPruneFixture(t,"a")
 f.threeDays("a")
 f.ceiling.set(60)
 f.fs.setUsed(57.9)
 f.p.runPass(context.Background())
 f.mustExist("a","20261101/seg1.mp4")
 f.fs.setUsed(58)
 f.p.runPass(context.Background())
 f.mustBeGone("a","20261101")
}

func TestPruneNeverRemovesTheNewestDay(t *testing.T) {
 f:=newPruneFixture(t,"a","single")
 f.threeDays("a")
 f.file("single","20261105/only.mp4")
 f.freePerUnlink=2<<20
 for i:=0;i<6;i++ {f.p.runPass(context.Background())}
 f.mustBeGone("a","20261101")
 f.mustBeGone("a","20261102")
 f.mustExist("a","20261103/seg1.mp4")
 f.mustExist("a","20261103/seg2.mp4")
 f.mustExist("single","20261105/only.mp4")
}

func TestPruneNoEffectGuardPausesAndResumes(t *testing.T) {
 f:=newPruneFixture(t,"a")
 logs:=captureLog(t)
 for _,day:=range []string{"20261101","20261102","20261103","20261104"} {f.file("a",day+"/s.mp4")}
 ctx:=context.Background()
 const mib=uint64(1<<20)
 f.p.runPass(ctx)
 f.mustBeGone("a","20261101")
 f.p.runPass(ctx)
 f.mustExist("a","20261102/s.mp4")
 f.fs.setAvailable(100<<20+mib-1)
 f.p.runPass(ctx)
 f.mustExist("a","20261102/s.mp4")
 f.fs.setAvailable(100<<20+mib)
 f.p.runPass(ctx)
 f.mustBeGone("a","20261102")
 f.mustExist("a","20261103/s.mp4")
 if strings.Count(logs(),"resumed")!=1 {t.Fatalf("expected one resume line: %s",logs())}
}

func TestPruneGuardThresholdIsOneMiB(t *testing.T) {
 for _,tc:=range []struct{name string;freed uint64;prunesNext bool}{
  {"one byte under",1<<20-1,false},
  {"exactly one MiB",1<<20,true},
  {"more than one MiB",3<<20,true},
  {"nothing",0,false},
 } {
  t.Run(tc.name,func(t *testing.T) {
   f:=newPruneFixture(t,"a")
   for _,day:=range []string{"20261101","20261102","20261103"} {f.file("a",day+"/s.mp4")}
   f.freePerUnlink=tc.freed
   f.p.runPass(context.Background())
   f.mustBeGone("a","20261101")
   f.p.runPass(context.Background())
   if tc.prunesNext {f.mustBeGone("a","20261102")} else {f.mustExist("a","20261102/s.mp4")}
  })
 }
}

func TestPruneUnknownMeasurementDeletesNothingAndLogs(t *testing.T) {
 f:=newPruneFixture(t,"a")
 logs:=captureLog(t)
 f.threeDays("a")
 f.fs.setErr(errors.New("statfs failed"))
 f.p.runPass(context.Background())
 f.mustExist("a","20261101/seg1.mp4")
 if !strings.Contains(logs(),"usage is unknown") {t.Fatalf("unknown measurement was not logged: %q",logs())}
}

func TestPrunePartialFailureContinues(t *testing.T) {
 f:=newPruneFixture(t,"a","b")
 logs:=captureLog(t)
 for _,name:=range []string{"f1.mp4","f2.mp4","f3.mp4"} {f.file("a","20261101/"+name)}
 f.file("a","20261102/n.mp4")
 f.file("b","20261101/g1.mp4")
 f.file("b","20261102/n.mp4")
 f.fail["f2.mp4"]=unix.EACCES
 day:=time.Date(2026,11,1,10,0,0,0,time.UTC)
 f.n.events=[]Event{{CameraName:"a",StartTime:day},{CameraName:"b",StartTime:day}}
 f.p.runPass(context.Background())
 f.mustBeGone("a","20261101/f1.mp4")
 f.mustBeGone("a","20261101/f3.mp4")
 f.mustExist("a","20261101/f2.mp4")
 f.mustBeGone("b","20261101")
 f.mustExist("a","20261102/n.mp4")
 f.mustExist("b","20261102/n.mp4")
 if !strings.Contains(logs(),"incomplete for camera a") {t.Fatalf("partial failure was not logged: %q",logs())}
 if len(f.n.events)!=1 || f.n.events[0].CameraName!="a" {t.Fatalf("events after partial failure: %+v",f.n.events)}
}

func TestPruneSkipsLeftoverOnlyDaysSilently(t *testing.T) {
 f:=newPruneFixture(t,"a")
 logs:=captureLog(t)
 f.file("a","20261101/leftover.tmp")
 f.file("a","20261102/s.mp4")
 f.file("a","20261103/n.mp4")
 f.freePerUnlink=2<<20
 for i:=0;i<5;i++ {f.p.runPass(context.Background())}
 f.mustBeGone("a","20261102")
 f.mustExist("a","20261101/leftover.tmp")
 f.mustExist("a","20261103/n.mp4")
 if strings.Contains(logs(),"20261101") {t.Fatalf("leftover-only day was logged: %q",logs())}
 if got:=strings.Count(logs(),"cannot meet the ceiling");got!=1 {t.Fatalf("ceiling-not-met logged %d times: %q",got,logs())}
}

func TestPruneCeilingNotMetStateResets(t *testing.T) {
 f:=newPruneFixture(t,"a")
 logs:=captureLog(t)
 f.file("a","20261103/n.mp4")
 ctx:=context.Background()
 f.p.runPass(ctx)
 f.p.runPass(ctx)
 if got:=strings.Count(logs(),"cannot meet the ceiling");got!=1 {t.Fatalf("logged %d times",got)}
 f.fs.setUsed(50)
 f.p.runPass(ctx)
 f.fs.setUsed(85)
 f.p.runPass(ctx)
 if got:=strings.Count(logs(),"cannot meet the ceiling");got!=2 {t.Fatalf("after recovery logged %d times",got)}
}

func TestPruneLeavesEverythingElseAlone(t *testing.T) {
 f:=newPruneFixture(t,"a")
 f.file("a","20261101/old.mp4")
 f.file("a","20261101/keep.tmp")
 f.file("a","20261103/new.mp4")
 for _,rel:=range []string{"buffer/b.mp4","temp/t.mp4","staging/s.mp4","loose.mp4","loose.tmp","20261101_loose.mp4"} {f.file("a",rel)}
 f.p.runPass(context.Background())
 f.mustBeGone("a","20261101/old.mp4")
 f.mustExist("a","20261101/keep.tmp")
 f.mustExist("a","20261103/new.mp4")
 for _,rel:=range []string{"buffer/b.mp4","temp/t.mp4","staging/s.mp4","loose.mp4","loose.tmp","20261101_loose.mp4"} {f.mustExist("a",rel)}
}

func TestPruneRemovesEventsForThePrunedDay(t *testing.T) {
 f:=newPruneFixture(t,"a","b","c")
 f.n.cameras["a"].Name="Front"
 f.n.cameras["b"].Name="Front"
 f.n.cameras["c"].Name="Back"
 f.file("a","20261101/s.mp4")
 f.file("a","20261102/s.mp4")
 f.file("b","20261101/s.mp4")
 f.file("c","20261101/s.mp4")
 mk:=func(name string,day int,hour int) Event {return Event{CameraName:name,Label:"x",StartTime:time.Date(2026,11,day,hour,0,0,0,time.UTC)}}
 f.n.events=[]Event{mk("Front",1,0),mk("Front",1,23),mk("Front",2,10),mk("Back",1,10),mk("Gone",1,10)}
 f.p.runPass(context.Background())
 f.mustBeGone("a","20261101")
 f.mustExist("b","20261101/s.mp4")
 f.mustExist("c","20261101/s.mp4")
 names:=[]string{}
 for _,event:=range f.n.events {names=append(names,event.CameraName+"@"+event.StartTime.Format("02"))}
 want:="Front@02 Back@01 Gone@01"
 if got:=strings.Join(names," ");got!=want {t.Fatalf("events = %q; want %q",got,want)}
 if f.persists.Load()!=1 {t.Fatalf("saved %d times; want 1",f.persists.Load())}
}

func TestPruneIgnoresPendingFailedCeiling(t *testing.T) {
 resetFilesystemCeiling(t,80)
 f:=newPruneFixture(t,"a")
 f.p.ceiling=recordingFilesystemCeiling
 f.threeDays("a")
 f.fs.setUsed(65)
 unlinks,passes:=0,0
 f.hook=func(string){unlinks++}
 entered,release:=make(chan struct{}),make(chan struct{})
 deps:=filesystemCeilingDeps{setting:f.p.ceiling,read:f.fs.read,onChange:func(){passes++},save:func(int) error {
  close(entered)
  <-release
  return errors.New("disk failure")
 }}
 done:=make(chan int,1)
 go func(){done<-doCeilingRequest(deps,http.MethodPost,`{"max_filesystem_used_percent":60}`).Code}()
 <-entered
 pending:=filesystemCeilingSnapshot(deps).Ceiling
 f.p.runPass(context.Background())
 path:=filepath.Join(t.TempDir(),"cameras.json")
 err:=newCeilingNVR().saveAt(path)
 close(release)
 status:=<-done
 if err!=nil {t.Fatal(err)}
 raw,err:=os.ReadFile(path)
 if err!=nil {t.Fatal(err)}
 stored,err:=storedFilesystemCeiling(raw)
 if err!=nil || stored!=80 || pending!=80 || status!=500 || f.p.ceiling.get()!=80 || passes!=0 || unlinks!=0 {
  t.Fatalf("pending=%d unrelated save=%d (%v) status=%d final=%d passes=%d unlinks=%d",pending,stored,err,status,f.p.ceiling.get(),passes,unlinks)
 }
 f.mustExist("a","20261101/seg1.mp4")
}

func TestPruneRechecksCeilingAfterWaitingForLease(t *testing.T) {
 f:=newPruneFixture(t,"a")
 f.threeDays("a")
 f.fs.setUsed(65)
 f.ceiling.set(60)
 lease,err:=recordingMediaOwnership.acquire(context.Background())
 if err!=nil {t.Fatal(err)}
 sampled,done:=make(chan struct{}),make(chan struct{})
 var once sync.Once
 f.p.read=func(root string)(filesystemUsage,error){
  usage,err:=f.fs.read(root)
  once.Do(func(){close(sampled)})
  return usage,err
 }
 go func(){defer close(done);f.p.runPass(context.Background())}()
 <-sampled
 f.ceiling.set(80)
 lease.release()
 <-done
 f.mustExist("a","20261101/seg1.mp4")
}

func TestPruneRunsOnCeilingChange(t *testing.T) {
 f:=newPruneFixture(t,"a")
 f.fs.setUsed(60)
 f.freePerUnlink=2<<20
 f.file("a","20261101/s.mp4")
 f.file("a","20261102/s.mp4")
 ctx,cancel:=context.WithCancel(context.Background())
 done:=make(chan struct{})
 go func(){defer close(done);f.p.run(ctx,nil)}()
 t.Cleanup(func(){cancel();<-done})
 f.mustExist("a","20261101/s.mp4")
 deps:=filesystemCeilingDeps{setting:f.ceiling,read:f.fs.read,save:func(percent int) error {f.ceiling.set(percent);return nil},onChange:f.p.requestPass}
 if w:=doCeilingRequest(deps,http.MethodPost,`{"max_filesystem_used_percent":50}`);w.Code!=200 {t.Fatalf("status %d",w.Code)}
 waitFor(t,func() bool {return !f.exists("a","20261101")},"oldest day pruned after the ceiling change")
 f.mustExist("a","20261102/s.mp4")
}

func TestPruneNeverStopsRecording(t *testing.T) {
 f:=newPruneFixture(t,"a")
 stopped:=atomic.Bool{}
 cam:=f.n.cameras["a"]
 cam.IsRecording=true
 cam.recordCancel=func(){stopped.Store(true)}
 f.threeDays("a")
 f.freePerUnlink=2<<20
 for i:=0;i<4;i++ {f.p.runPass(context.Background())}
 if !cam.IsRecording || stopped.Load() {t.Fatal("pruning stopped or changed a recorder")}
 if f.n.cameras["a"]!=cam {t.Fatal("camera registry changed")}
}

func TestPruneAndRetentionNeverDeleteConcurrently(t *testing.T) {
 t.Run("retention holds the lease first",func(t *testing.T) {
  f:=newPruneFixture(t,"a")
  f.file("a","20261101/s.mp4")
  f.file("a","20261102/s.mp4")
  target:=snapshotRetentionCleanup(f.n)[0]
  entered:=make(chan struct{})
  release:=make(chan struct{})
  retentionDone:=make(chan struct{})
  go func(){
   defer close(retentionDone)
   admitRetentionDeletion(context.Background(),f.n,target,recordingMediaOwnership,func(context.Context,*mediaMutationLease,string,time.Duration,func() error) error {close(entered);<-release;return nil})
  }()
  <-entered
  passDone:=make(chan struct{})
  go func(){defer close(passDone);f.p.runPass(context.Background())}()
  waitFor(t,func() bool {return recordingMediaOwnership.waiting.Load()==1},"the prune pass to wait for the lease")
  f.mustExist("a","20261101/s.mp4")
  close(release)
  <-retentionDone
  <-passDone
  f.mustBeGone("a","20261101")
 })
 t.Run("prune holds the lease first",func(t *testing.T) {
  f:=newPruneFixture(t,"a")
  f.file("a","20261101/s.mp4")
  f.file("a","20261102/s.mp4")
  target:=snapshotRetentionCleanup(f.n)[0]
  inUnlink:=make(chan struct{})
  proceed:=make(chan struct{})
  var once sync.Once
  f.hook=func(string){once.Do(func(){close(inUnlink);<-proceed})}
  passDone:=make(chan struct{})
  go func(){defer close(passDone);f.p.runPass(context.Background())}()
  <-inUnlink
  var entered atomic.Bool
  retentionDone:=make(chan struct{})
  go func(){
   defer close(retentionDone)
   admitRetentionDeletion(context.Background(),f.n,target,recordingMediaOwnership,func(context.Context,*mediaMutationLease,string,time.Duration,func() error) error {entered.Store(true);return nil})
  }()
  waitFor(t,func() bool {return recordingMediaOwnership.waiting.Load()==1},"retention cleanup to wait for the lease")
  if entered.Load() {t.Fatal("retention cleanup ran while pruning held the lease")}
  close(proceed)
  <-passDone
  <-retentionDone
  if !entered.Load() {t.Fatal("retention cleanup never ran after pruning finished")}
 })
}

func TestPruneJobTiming(t *testing.T) {
 if filesystemPruneInterval!=5*time.Minute {t.Fatalf("interval = %v",filesystemPruneInterval)}
 p:=newFilesystemPruner(&NVR{cameras:map[string]*Camera{}},&filesystemCeilingSetting{percent:80},(&fakeUsage{}).read,func() error {return nil})
 if p.interval!=filesystemPruneInterval {t.Fatalf("job interval = %v",p.interval)}
}
