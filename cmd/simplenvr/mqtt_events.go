package main

import (
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log"
 "net/http"
 "net/http/httptest"
 "net/url"
 "os"
 "strings"
 "sync"
 "time"

 mqtt "github.com/eclipse/paho.mqtt.golang"
)

// MQTT is an additional intake for the existing event system. Messages become
// the request POST /api/events/trigger accepts and run through
// triggerEventHandlerWithState; nothing about capture or metadata is duplicated.
// main.go registers the settings route and runs mqttEvents.Run as a background job.

const (
 mqttConfigFile="/recordings/mqtt.json"
 mqttDefaultLabel="MQTT event"
 mqttMaxPayload=4096
 mqttDisconnectMillis=250
)

var errMQTTIgnored=errors.New("mqtt payload is not a trigger")

type MQTTSettings struct {
 Enabled bool `json:"enabled"`
 Broker string `json:"broker"`
 Username string `json:"username"`
 Password string `json:"password,omitempty"`
 TopicPrefix string `json:"topic_prefix"`
 DefaultDurationSeconds int `json:"default_duration_seconds"`
}

func defaultMQTTSettings() MQTTSettings {return MQTTSettings{TopicPrefix:"camera",DefaultDurationSeconds:30}}

func (s MQTTSettings) validate() error {
 if s.DefaultDurationSeconds<1 || s.DefaultDurationSeconds>maxEventSeconds {return fmt.Errorf("default duration must be 1 to %d seconds",maxEventSeconds)}
 p:=s.TopicPrefix
 if p=="" || len(p)>128 || strings.HasPrefix(p,"/") || strings.HasSuffix(p,"/") || strings.HasPrefix(p,"$") || strings.ContainsAny(p,"+#\x00") {return errors.New("topic prefix must be non-empty, without wildcards, leading/trailing slash or $ prefix")}
 if len(s.Username)>256 || len(s.Password)>256 {return errors.New("username and password must be at most 256 characters")}
 if s.Broker=="" {
  if s.Enabled {return errors.New("broker is required when MQTT is enabled")}
  return nil
 }
 u,err:=url.Parse(s.Broker)
 if err!=nil || u.Hostname()=="" {return errors.New("broker must be a URL such as tcp://host:1883 or ssl://host:8883")}
 switch u.Scheme {case "tcp","ssl","tls","mqtt","mqtts":default:return errors.New("broker scheme must be tcp, ssl, tls, mqtt or mqtts")}
 if u.User!=nil {return errors.New("put credentials in username/password, not in the broker URL")}
 return nil
}

// Topic layout: <prefix>/<camera name>/event
func mqttEventCamera(topic,prefix string) (string,bool) {
 rest,ok:=strings.CutPrefix(topic,prefix+"/")
 if !ok {return "",false}
 name,ok:=strings.CutSuffix(rest,"/event")
 if !ok || name=="" || strings.Contains(name,"/") {return "",false}
 return name,true
}

func mqttOffState(s string) bool {
 switch strings.ToLower(s) {case "off","false","0","clear","idle","none":return true}
 return false
}

func mqttOnState(s string) bool {
 switch strings.ToLower(s) {case "on","true","1","detected","trigger","triggered":return true}
 return false
}

// Accepts a Home Assistant style state, a bare label, or JSON
// {"label":"...","duration_seconds":N,"state":"ON"}. OFF-like states are ignored.
func parseMQTTEventPayload(payload []byte,defaultDuration int) (string,int,error) {
 if len(payload)>mqttMaxPayload {return "",0,errors.New("payload too large")}
 text:=strings.TrimSpace(string(payload))
 if text=="" {return "",0,errMQTTIgnored}
 label,duration:=mqttDefaultLabel,defaultDuration
 if text[0]=='{' {
  var body struct {Label string `json:"label"`;DurationSeconds int `json:"duration_seconds"`;State string `json:"state"`}
  if err:=json.Unmarshal([]byte(text),&body);err!=nil {return "",0,fmt.Errorf("invalid JSON payload: %w",err)}
  if mqttOffState(strings.TrimSpace(body.State)) {return "",0,errMQTTIgnored}
  if l:=strings.TrimSpace(body.Label);l!="" {label=l}
  if body.DurationSeconds!=0 {duration=body.DurationSeconds}
 } else if mqttOffState(text) {
  return "",0,errMQTTIgnored
 } else if !mqttOnState(text) {
  label=text
 }
 if len(label)>128 {return "",0,errors.New("label longer than 128 characters")}
 if duration<1 || duration>maxEventSeconds {return "",0,fmt.Errorf("duration must be 1 to %d seconds",maxEventSeconds)}
 return label,duration,nil
}

type mqttManager struct {
 path string
 updateMu sync.Mutex
 mu sync.Mutex
 settings MQTTSettings
 client mqtt.Client
 stopped bool
}

var mqttEvents=&mqttManager{path:mqttConfigFile,settings:defaultMQTTSettings()}

func (m *mqttManager) load() error {
 raw,err:=os.ReadFile(m.path)
 if os.IsNotExist(err) {return nil}
 if err!=nil {return err}
 s:=defaultMQTTSettings()
 if err=json.Unmarshal(raw,&s);err!=nil {return err}
 if err=s.validate();err!=nil {return err}
 m.mu.Lock();m.settings=s;m.mu.Unlock()
 return nil
}

// The file holds the broker password, so it is created owner-only.
func (m *mqttManager) save(s MQTTSettings) error {
 raw,err:=json.MarshalIndent(s,"","  ")
 if err!=nil {return err}
 tmp:=m.path+".tmp"
 f,err:=os.OpenFile(tmp,os.O_WRONLY|os.O_CREATE|os.O_TRUNC,0600)
 if err!=nil {return err}
 if _,err=f.Write(append(raw,'\n'));err==nil {err=f.Sync()}
 if cerr:=f.Close();err==nil {err=cerr}
 if err!=nil {os.Remove(tmp);return err}
 return os.Rename(tmp,m.path)
}

// Run is a gate background job: it connects with the saved settings and
// disconnects when ctx ends (server shutdown).
func (m *mqttManager) Run(ctx context.Context) {
 if err:=m.load();err!=nil {
  log.Printf("MQTT settings unavailable; MQTT events disabled: %v",err)
 } else {
  m.mu.Lock();s:=m.settings;m.mu.Unlock()
  m.apply(s)
 }
 <-ctx.Done()
 m.mu.Lock()
 m.stopped=true
 if m.client!=nil {m.client.Disconnect(mqttDisconnectMillis);m.client=nil}
 m.mu.Unlock()
}

func (m *mqttManager) apply(s MQTTSettings) {
 m.mu.Lock();defer m.mu.Unlock()
 if m.client!=nil {m.client.Disconnect(mqttDisconnectMillis);m.client=nil}
 m.settings=s
 if m.stopped || !s.Enabled || s.Broker=="" {return}
 filter:=s.TopicPrefix+"/+/event"
 opts:=mqtt.NewClientOptions().AddBroker(s.Broker).
  SetClientID("simplenvr-"+generateID("mqtt",time.Now())[3:15]).
  SetUsername(s.Username).SetPassword(s.Password).
  SetCleanSession(true).SetAutoReconnect(true).
  SetConnectRetry(true).SetConnectRetryInterval(10*time.Second)
 opts.SetOnConnectHandler(func(c mqtt.Client){
  token:=c.Subscribe(filter,1,func(_ mqtt.Client,msg mqtt.Message){
   status,err:=m.handleMessage(nvr,nvr.save,s,msg.Topic(),msg.Retained(),msg.Payload(),time.Now())
   if err!=nil {log.Printf("MQTT event on %q rejected (status %d): %v",msg.Topic(),status,err)}
  })
  go func(){
   if token.Wait() && token.Error()!=nil {log.Printf("MQTT subscribe to %s failed: %v",filter,token.Error())} else {log.Printf("MQTT subscribed to %s",filter)}
  }()
 })
 opts.SetConnectionLostHandler(func(_ mqtt.Client,err error){log.Printf("MQTT connection lost: %v",err)})
 client:=mqtt.NewClient(opts)
 client.Connect() // retries in the background; state is reported by GET
 m.client=client
 go m.watchConnect(client,s.Broker)
}

// handleMessage is the broker-independent part of the subscription callback.
// Status 0 with a nil error means the message was intentionally ignored:
// retained state must not replay old triggers, and other topics are not ours.
func (m *mqttManager) handleMessage(n *NVR,persist func() error,s MQTTSettings,topic string,retained bool,payload []byte,now time.Time) (int,error) {
 if retained {return 0,nil}
 name,ok:=mqttEventCamera(topic,s.TopicPrefix)
 if !ok {return 0,nil}
 return m.trigger(n,persist,name,payload,s.DefaultDurationSeconds,now)
}

// trigger reuses the existing handler in-process. Status 0 means the payload was
// intentionally ignored.
func (m *mqttManager) trigger(n *NVR,persist func() error,camera string,payload []byte,defaultDuration int,now time.Time) (int,error) {
 if n.shuttingDown.Load() {return http.StatusServiceUnavailable,errors.New("server shutting down")}
 label,duration,err:=parseMQTTEventPayload(payload,defaultDuration)
 if errors.Is(err,errMQTTIgnored) {return 0,nil}
 if err!=nil {return http.StatusBadRequest,err}
 body,err:=json.Marshal(map[string]interface{}{"camera_name":camera,"label":label,"start_time":now.UTC().Format(time.RFC3339Nano),"duration_seconds":duration})
 if err!=nil {return http.StatusInternalServerError,err}
 w:=httptest.NewRecorder()
 r:=httptest.NewRequest(http.MethodPost,"/api/events/trigger",bytes.NewReader(body))
 triggerEventHandlerWithState(w,r,n,persist)
 if w.Code!=http.StatusOK {return w.Code,errors.New(strings.TrimSpace(w.Body.String()))}
 return w.Code,nil
}

type mqttSettingsRequest struct {
 MQTTSettings
 ClearPassword bool `json:"clear_password"`
}

func (m *mqttManager) serveSettings(w http.ResponseWriter,r *http.Request) {
 switch r.Method {
 case http.MethodGet:
  m.writeSettings(w)
 case http.MethodPost:
  m.updateMu.Lock();defer m.updateMu.Unlock()
  var req mqttSettingsRequest
  dec:=json.NewDecoder(http.MaxBytesReader(w,r.Body,65536));dec.DisallowUnknownFields()
  if err:=dec.Decode(&req);err!=nil {http.Error(w,"Invalid MQTT settings JSON",400);return}
  var extra interface{}
  if err:=dec.Decode(&extra);err!=io.EOF {http.Error(w,"One MQTT settings JSON object is required",400);return}
  s:=req.MQTTSettings
  if s.Password=="" && !req.ClearPassword {m.mu.Lock();s.Password=m.settings.Password;m.mu.Unlock()}
  if err:=s.validate();err!=nil {http.Error(w,err.Error(),400);return}
  if err:=m.save(s);err!=nil {log.Printf("MQTT settings could not be saved: %v",err);http.Error(w,"MQTT settings could not be saved",500);return}
  m.apply(s)
  m.writeSettings(w)
 default:
  w.Header().Set("Allow","GET, POST");http.Error(w,"Method not allowed",405)
 }
}

func (m *mqttManager) writeSettings(w http.ResponseWriter) {
 m.mu.Lock()
 s:=m.settings
 connected:=m.client!=nil && m.client.IsConnectionOpen()
 m.mu.Unlock()
 w.Header().Set("Content-Type","application/json")
 json.NewEncoder(w).Encode(map[string]interface{}{"enabled":s.Enabled,"broker":s.Broker,"username":s.Username,"password_set":s.Password!="","topic_prefix":s.TopicPrefix,"default_duration_seconds":s.DefaultDurationSeconds,"subscription":s.TopicPrefix+"/+/event","connected":connected})
}
