package main

import (
 "encoding/json"
 "errors"
 "net/http/httptest"
 "testing"
 "testing/synctest"

 mqtt "github.com/eclipse/paho.mqtt.golang"
)

func TestMQTTBrokerAddress(t *testing.T) {
 m:=&mqttManager{}
 s:=defaultMQTTSettings();s.Enabled=true
 for broker,want:=range map[string]string{
  "mqtt://broker":"broker:1883","tcp://broker":"broker:1883","tls://broker":"broker:8883",
  "mqtts://[::1]":"[::1]:8883","ssl://broker":"broker:8883","tcp://[::1]:9000":"[::1]:9000","tls://broker:1234":"broker:1234",
 } {
  s.Broker=broker
  if err:=s.validate();err!=nil {t.Fatal(err)}
  opts,err:=m.clientOptions(s)
  if err!=nil || len(opts.Servers)!=1 || opts.Servers[0].Host!=want {t.Errorf("%s: servers=%v err=%v want %s",broker,opts.Servers,err,want)}
 }
 for _,broker:=range []string{"tcp://broker:0","mqtts://broker:65536","tcp://broker:","tcp://::1","ssl://[::1","tcp://broker/path","tcp://broker?x=y","http://broker","tcp://:1883"} {
  s.Broker=broker
  if s.validate()==nil {t.Errorf("accepted %s",broker)}
 }
}

type fixtureMQTTToken struct {
 mqtt.Token
 done chan struct{}
 grant map[string]byte
 err error
}
func (t *fixtureMQTTToken) Wait() bool {<-t.done;return true}
func (t *fixtureMQTTToken) Done() <-chan struct{} {return t.done}
func (t *fixtureMQTTToken) Error() error {return t.err}
func (t *fixtureMQTTToken) Result() map[string]byte {return t.grant}

type fixtureMQTTClient struct {
 mqtt.Client
 open bool
 token *fixtureMQTTToken
}
func (c *fixtureMQTTClient) IsConnectionOpen() bool {return c.open}
func (c *fixtureMQTTClient) Disconnect(uint) {c.open=false}
func (c *fixtureMQTTClient) Subscribe(filter string,qos byte,_ mqtt.MessageHandler) mqtt.Token {
 if filter!="camera/+/event" || qos!=1 {panic("wrong subscription")}
 return c.token
}

func TestMQTTSubscriptionLifecycle(t *testing.T) {
 synctest.Test(t,func(t *testing.T){
  s:=defaultMQTTSettings();s.Broker="tcp://broker";s.Enabled=true
  c:=&fixtureMQTTClient{open:true}
  m:=&mqttManager{settings:s,client:c}
  opts,err:=m.clientOptions(s);if err!=nil {t.Fatal(err)}
  check:=func(connected bool,state string){
   t.Helper();synctest.Wait()
   w:=httptest.NewRecorder();m.writeSettings(w)
   var got map[string]any
   if err:=json.Unmarshal(w.Body.Bytes(),&got);err!=nil {t.Fatal(err)}
   if got["connected"]!=connected || got["subscription_status"]!=state || got["subscribed"]!=(state=="subscribed") {t.Errorf("want connected=%t state=%s, got %v",connected,state,got)}
  }
  connect:=func(grant map[string]byte,err error) chan struct{} {
   c.open=true
   c.token=&fixtureMQTTToken{done:make(chan struct{}),grant:grant,err:err}
   opts.OnConnect(c)
   check(true,"pending")
   return c.token.done
  }
  disconnect:=func(){
   c.open=false;opts.OnConnectionLost(c,errors.New("offline"));check(false,"disconnected")
  }
  const filter="camera/+/event"
  for _,tc:=range []struct{grant map[string]byte;err error;state string}{
   {map[string]byte{filter:0},nil,"subscribed"},{map[string]byte{filter:1},nil,"subscribed"},
   {map[string]byte{filter:0x80},nil,"refused"},{map[string]byte{"other":1},nil,"failed"},
   {nil,nil,"failed"},{map[string]byte{filter:2},nil,"failed"},{map[string]byte{filter:1},errors.New("token error"),"failed"},
  } {
   close(connect(tc.grant,tc.err));check(true,tc.state);disconnect()
  }
  stale:=connect(map[string]byte{filter:1},nil);disconnect()
  close(connect(map[string]byte{filter:0x80},nil));check(true,"refused")
  close(stale);check(true,"refused")
  c.open=false;opts.OnReconnecting(c,opts);c.open=true;check(true,"pending")
  close(connect(map[string]byte{filter:0},nil));check(true,"subscribed")
  opts.OnConnectionLost(c,errors.New("late disconnect"));check(true,"subscribed")
  old:=c
  stale=connect(map[string]byte{filter:1},nil)
  c=&fixtureMQTTClient{open:true};m.client=c
  close(connect(nil,nil));check(true,"failed")
  close(stale);opts.OnConnectionLost(old,errors.New("old"));check(true,"failed")
  m.apply(defaultMQTTSettings());check(false,"disabled")
 })
}
