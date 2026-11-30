package main

import (
 "net/http"
 "path/filepath"
 "testing"
 "time"
)

func TestMQTTHandleMessageIgnoresRetainedAndForeignTopics(t *testing.T) {
 m:=&mqttManager{path:filepath.Join(t.TempDir(),"mqtt.json"),settings:defaultMQTTSettings()}
 n:=&NVR{cameras:map[string]*Camera{"front":{ID:"front",Name:"Front Door"}}}
 saved:=0
 persist:=func() error {saved++;return nil}
 s:=defaultMQTTSettings()
 for name,c:=range map[string]struct {topic string;retained bool}{
  "retained":{"camera/Front Door/event",true},
  "foreign prefix":{"other/Front Door/event",false},
  "wrong suffix":{"camera/Front Door/state",false},
  "nested name":{"camera/a/b/event",false},
 } {
  if status,err:=m.handleMessage(n,persist,s,c.topic,c.retained,[]byte("ON"),time.Now());status!=0 || err!=nil {t.Fatalf("%s: %d %v",name,status,err)}
 }
 if saved!=0 || len(n.events)!=0 {t.Fatalf("ignored messages changed state: saved=%d events=%d",saved,len(n.events))}
}

// A camera that is not recording in event mode gets metadata-only logging from
// the existing handler; this proves the MQTT path reaches that handler and that
// the event carries the receive time as its trigger timestamp.
func TestMQTTHandleMessageLogsEventAtReceiveTime(t *testing.T) {
 m:=&mqttManager{path:filepath.Join(t.TempDir(),"mqtt.json"),settings:defaultMQTTSettings()}
 n:=&NVR{cameras:map[string]*Camera{"front":{ID:"front",Name:"Front Door"}}}
 saved:=0
 persist:=func() error {saved++;return nil}
 s:=defaultMQTTSettings()
 now:=time.Date(2026,11,30,23,59,58,123456789,time.UTC)
 status,err:=m.handleMessage(n,persist,s,"camera/Front Door/event",false,[]byte(`{"label":"Person Detected","duration_seconds":45}`),now)
 if status!=http.StatusOK || err!=nil || saved!=1 || len(n.events)!=1 {t.Fatalf("event not logged: %d %v saved=%d events=%d",status,err,saved,len(n.events))}
 e:=n.events[0]
 if e.CameraName!="Front Door" || e.Label!="Person Detected" || e.Duration!=45 || !e.StartTime.Equal(now) {t.Fatalf("unexpected event: %+v",e)}
}
