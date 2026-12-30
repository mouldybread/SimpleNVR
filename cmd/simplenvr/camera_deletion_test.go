package main

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sync"
 "testing"
 "time"
)

func deletionGuard() error {return nil}
func deletionDeps(_ *NVR,persist func() error,remove func(context.Context,string,func() error) error) cameraDeletionDeps {
 return cameraDeletionDeps{validate:func(string,string) error {return nil},persist:persist,remove:func(ctx context.Context,dir string,guard func() error,_ func()) (cameraRemoval,error) {
  return cameraRemoval{},remove(ctx,dir,guard)
 }}
}
func deleteCameras(ctx context.Context,n *NVR,selection []string,deps cameraDeletionDeps) error {
 _,err:=deleteManagedCameras(ctx,n,selection,deps,nil)
 return err
}
// removeFolder is removeCameraDirectory for tests that expect everything to be gone.
func removeFolder(ctx context.Context,dir string,guard func() error) error {
 removal,err:=removeCameraDirectory(ctx,dir,guard,nil)
 if err==nil && (removal.Missing || removal.Kept+removal.Failures>0) {return fmt.Errorf("folder not fully removed: %+v",removal)}
 return err
}
func deletionSnapshot(n *NVR) persistedState {
 n.mu.RLock();raw,err:=json.Marshal(persistedState{n.cameras,n.cameraOrder,n.events});n.mu.RUnlock()
 if err!=nil {panic(err)}
 var state persistedState;if err:=json.Unmarshal(raw,&state);err!=nil {panic(err)}
 return state
}

func TestCameraDeletionPersistsStoppedIntentBeforeRemovalAndAfterFailure(t *testing.T) {
 n,cam:=lifecycleFixture(ModeContinuous);cam.RecordDir="/recordings/test"
 statePath:=filepath.Join(t.TempDir(),"cameras.json")
 started,joined:=make(chan struct{}),make(chan struct{})
 worker:=func(ctx context.Context,cam *Camera,_ RecordingMode){defer cam.recordWG.Done();close(started);<-ctx.Done();close(joined)}
 if err:=n.transitionRecordingWithAdmission(cam.ID,"start","",worker,func(string) error {return nil});err!=nil {t.Fatal(err)}
 defer n.cancelAndWaitRecorders();waitHTTPJob(t,started,"recorder did not start")
 removes:=0
 deps:=deletionDeps(n,func() error {requireRegistryAvailable(t,n);return n.saveAt(statePath)},func(_ context.Context,_ string,guard func() error) error {
  removes++;select {case <-joined:default:t.Fatal("unlink before worker join")}
  restored:=&NVR{};if err:=restored.loadAt(statePath);err!=nil {t.Fatal(err)}
  if restored.cameras[cam.ID]==nil || restored.cameras[cam.ID].IsRecording {t.Fatal("stopped intent not durable before deletion")}
  if err:=guard();err!=nil {return err};return os.ErrPermission
 })
 err:=deleteCameras(context.Background(),n,[]string{cam.ID},deps)
 if !errors.Is(err,os.ErrPermission) || removes!=1 {t.Fatal(err,removes)}
 if n.cameras[cam.ID]!=cam || cam.IsRecording || cam.recordCancel!=nil || len(n.cameraOrder)!=1 {t.Fatal("failed deletion lost camera or restored recording intent")}
}

func TestCameraDeletionJoinCancellationShutdownAndRegistryAvailability(t *testing.T) {
 for _,shutdown:=range []bool{false,true} {t.Run(map[bool]string{false:"cancel",true:"shutdown"}[shutdown],func(t *testing.T){
  n,cam:=lifecycleFixture(ModeContinuous);started,canceled,release:=make(chan struct{}),make(chan struct{}),make(chan struct{})
  var once sync.Once;defer once.Do(func(){close(release)})
  worker:=func(ctx context.Context,cam *Camera,_ RecordingMode){defer cam.recordWG.Done();close(started);<-ctx.Done();close(canceled);<-release}
  if err:=n.transitionRecordingWithAdmission(cam.ID,"start","",worker,func(string) error {return nil});err!=nil {t.Fatal(err)}
  waitHTTPJob(t,started,"worker did not start")
  ctx,cancel:=context.WithCancel(context.Background());defer cancel();saves,removes:=0,0
  deps:=deletionDeps(n,func() error {requireRegistryAvailable(t,n);saves++;return nil},func(context.Context,string,func() error) error {removes++;return nil})
  done:=make(chan error,1);go func(){done<-deleteCameras(ctx,n,[]string{cam.ID},deps)}()
  waitHTTPJob(t,canceled,"worker did not receive cancellation");requireRegistryAvailable(t,n)
  if shutdown {n.shuttingDown.Store(true)} else {cancel()}
  once.Do(func(){close(release)})
  select {case err:=<-done:
   want:=context.Canceled;if shutdown {want=errRecorderShuttingDown};if !errors.Is(err,want) {t.Fatal("interrupt lost",err)}
  case <-time.After(2*time.Second):t.Fatal("join did not finish")}
  if saves!=1 || removes!=0 || n.cameras[cam.ID]!=cam || cam.IsRecording {t.Fatal("interrupted join bypassed stopped-intent save",saves,removes)}
 })}
}

func TestCameraDeletionRevalidatesIdentityAndStopsAtAdmissionBoundaries(t *testing.T) {
 for _,kind:=range []string{"shutdown","cancel","identity","directory","invalid-path"} {t.Run(kind,func(t *testing.T){
  n,cam:=lifecycleFixture(ModeContinuous);ctx,cancel:=context.WithCancel(context.Background());defer cancel()
  ids:=[]string{cam.ID};saves,removes:=0,0
  deps:=deletionDeps(n,func() error {saves++;return nil},func(context.Context,string,func() error) error {removes++;return nil})
  switch kind {
  case "shutdown":n.shuttingDown.Store(true)
  case "cancel":cancel()
   case "identity":deps.validate=func(string,string) error {n.mu.Lock();n.cameras[cam.ID]=&Camera{ID:cam.ID};n.mu.Unlock();return nil}
  case "directory":deps.validate=func(string,string) error {n.mu.Lock();cam.RecordDir="changed";n.mu.Unlock();return nil}
  case "invalid-path":deps.validate=func(string,string) error {return os.ErrPermission}
  }
  if err:=deleteCameras(ctx,n,ids,deps);err==nil {t.Fatal("admission unexpectedly passed")}
  if saves!=0 || removes!=0 {t.Fatal("mutation after failed admission",saves,removes)}
 })}
}

