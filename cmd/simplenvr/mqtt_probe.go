package main

import (
 "crypto/tls"
 "fmt"
 "log"
 "net"
 "net/url"
 "time"

 mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Paho retries the first connection silently, so an unreachable broker, an
// untrusted certificate and a wrong hostname all look the same in the log.
// While a client is not connected, watchConnect runs a plain TCP/TLS check with
// the system trust store and logs its result: 15 s after settings are applied,
// then once a minute. The broker URL never contains credentials (validate).

const (
 mqttFirstProbeDelay=15*time.Second
 mqttProbeInterval=time.Minute
 mqttProbeTimeout=5*time.Second
)

func mqttProbe(broker string) error {
 u,err:=url.Parse(broker)
 if err!=nil {return err}
 secure:=false
 switch u.Scheme {case "ssl","tls","mqtts":secure=true}
 port:=u.Port()
 if port=="" {
  if secure {port="8883"} else {port="1883"}
 }
 addr:=net.JoinHostPort(u.Hostname(),port)
 d:=&net.Dialer{Timeout:mqttProbeTimeout}
 if secure {
  c,err:=tls.DialWithDialer(d,"tcp",addr,&tls.Config{ServerName:u.Hostname(),MinVersion:tls.VersionTLS12})
  if err!=nil {return err}
  return c.Close()
 }
 c,err:=d.Dial("tcp",addr)
 if err!=nil {return err}
 return c.Close()
}

func mqttNotConnectedMessage(broker string,probe error) string {
 if probe!=nil {return fmt.Sprintf("MQTT not connected to %s: %v",broker,probe)}
 return fmt.Sprintf("MQTT not connected to %s: the network and TLS check succeeded, so the broker may be rejecting the username, password or client",broker)
}

func (m *mqttManager) watchConnect(client mqtt.Client,broker string) {
 delay:=mqttFirstProbeDelay
 for {
  time.Sleep(delay)
  m.mu.Lock();current:=m.client==client;m.mu.Unlock()
  if !current || client.IsConnectionOpen() {return}
  log.Print(mqttNotConnectedMessage(broker,mqttProbe(broker)))
  delay=mqttProbeInterval
 }
}
