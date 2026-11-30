package main

import (
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func TestMQTTEventCamera(t *testing.T) {
 cases:=[]struct {topic,name string;ok bool}{
  {"camera/Front Door/event","Front Door",true},
  {"camera/a/b/event","",false},
  {"camera//event","",false},
  {"other/a/event","",false},
  {"camera/a/state","",false},
 }
 for _,c:=range cases {
  name,ok:=mqttEventCamera(c.topic,"camera")
  if name!=c.name || ok!=c.ok {t.Fatalf("%q: got %q %v",c.topic,name,ok)}
 }
}

func TestParseMQTTEventPayload(t *testing.T) {
 cases:=[]struct {payload,label string;duration int;err,ignored bool}{
  {"ON",mqttDefaultLabel,30,false,false},
  {"OFF","",0,true,true},
  {"","",0,true,true},
  {"Person Detected","Person Detected",30,false,false},
  {`{"label":"Motion Detected","duration_seconds":45}`,"Motion Detected",45,false,false},
  {`{"state":"OFF"}`,"",0,true,true},
  {`{"duration_seconds":3601}`,"",0,true,false},
  {`{"duration_seconds":-1}`,"",0,true,false},
  {`{bad`,"",0,true,false},
  {`{}`,mqttDefaultLabel,30,false,false},
 }
 for _,c:=range cases {
  label,duration,err:=parseMQTTEventPayload([]byte(c.payload),30)
  if (err!=nil)!=c.err || (err==errMQTTIgnored)!=c.ignored || label!=c.label || duration!=c.duration {t.Fatalf("%q: got %q %d %v",c.payload,label,duration,err)}
 }
 if _,_,err:=parseMQTTEventPayload([]byte(strings.Repeat("x",mqttMaxPayload+1)),30);err==nil {t.Fatal("oversized payload accepted")}
}

func TestMQTTSettingsValidate(t *testing.T) {
 good:=defaultMQTTSettings()
 good.Enabled,good.Broker=true,"tcp://broker.local:1883"
 if err:=good.validate();err!=nil {t.Fatal(err)}
 for name,mutate:=range map[string]func(*MQTTSettings){
  "no broker":func(s *MQTTSettings){s.Broker=""},
  "bad scheme":func(s *MQTTSettings){s.Broker="http://broker"},
  "url creds":func(s *MQTTSettings){s.Broker="tcp://u:p@broker:1883"},
  "wildcard":func(s *MQTTSettings){s.TopicPrefix="camera/#"},
  "system topic":func(s *MQTTSettings){s.TopicPrefix="$SYS"},
  "trailing slash":func(s *MQTTSettings){s.TopicPrefix="camera/"},
  "zero duration":func(s *MQTTSettings){s.DefaultDurationSeconds=0},
  "long duration":func(s *MQTTSettings){s.DefaultDurationSeconds=maxEventSeconds+1},
 } {
  s:=good;mutate(&s)
  if s.validate()==nil {t.Fatalf("%s accepted",name)}
 }
}

func TestMQTTTriggerUnknownCameraAndIgnored(t *testing.T) {
 m:=&mqttManager{path:filepath.Join(t.TempDir(),"mqtt.json"),settings:defaultMQTTSettings()}
 n:=&NVR{cameras:map[string]*Camera{}}
 saved:=0
 persist:=func() error {saved++;return nil}
 status,err:=m.trigger(n,persist,"missing",[]byte("ON"),30,time.Now())
 if status!=http.StatusNotFound || err==nil || saved!=0 || len(n.events)!=0 {t.Fatalf("unknown camera: %d %v saved=%d",status,err,saved)}
 if status,err=m.trigger(n,persist,"missing",[]byte("OFF"),30,time.Now());status!=0 || err!=nil {t.Fatalf("OFF not ignored: %d %v",status,err)}
 if status,_=m.trigger(n,persist,"missing",[]byte(`{"label":"x"}`),3601,time.Now());status!=http.StatusBadRequest {t.Fatalf("invalid default duration accepted: %d",status)}
}

func TestMQTTSettingsAPIMasksAndKeepsPassword(t *testing.T) {
 m:=&mqttManager{path:filepath.Join(t.TempDir(),"mqtt.json"),settings:defaultMQTTSettings()}
 post:=func(body string) *httptest.ResponseRecorder {
  w:=httptest.NewRecorder()
  m.serveSettings(w,httptest.NewRequest(http.MethodPost,"/api/mqtt/settings",strings.NewReader(body)))
  return w
 }
 // Disabled settings are saved without opening a network connection.
 w:=post(`{"enabled":false,"broker":"tcp://broker:1883","username":"u","password":"secret","topic_prefix":"camera","default_duration_seconds":30}`)
 if w.Code!=200 || strings.Contains(w.Body.String(),"secret") {t.Fatalf("%d %s",w.Code,w.Body.String())}
 var view map[string]interface{}
 if err:=json.Unmarshal(w.Body.Bytes(),&view);err!=nil || view["password_set"]!=true || view["subscription"]!="camera/+/event" {t.Fatalf("%v %v",view,err)}
 info,err:=os.Stat(m.path)
 if err!=nil || info.Mode().Perm()!=0600 {t.Fatalf("config permissions: %v %v",info,err)}
 if w=post(`{"enabled":false,"broker":"tcp://broker:1883","username":"u","topic_prefix":"camera","default_duration_seconds":60}`);w.Code!=200 || m.settings.Password!="secret" {t.Fatalf("empty password did not keep existing: %d",w.Code)}
 if w=post(`{"enabled":false,"broker":"tcp://broker:1883","username":"u","topic_prefix":"camera","default_duration_seconds":60,"clear_password":true}`);w.Code!=200 || m.settings.Password!="" {t.Fatalf("clear_password ignored: %d",w.Code)}
 if w=post(`{"enabled":true,"broker":"","topic_prefix":"camera","default_duration_seconds":30}`);w.Code!=400 {t.Fatalf("invalid settings accepted: %d",w.Code)}
 if w=post(`{"bogus":1}`);w.Code!=400 {t.Fatalf("unknown field accepted: %d",w.Code)}
 g:=httptest.NewRecorder()
 m.serveSettings(g,httptest.NewRequest(http.MethodPut,"/api/mqtt/settings",nil))
 if g.Code!=405 {t.Fatalf("method not rejected: %d",g.Code)}
}
