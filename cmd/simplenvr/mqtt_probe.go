package main

import (
 "crypto/tls"
 "errors"
 "fmt"
 "log"
 "net"
 "net/url"
 "strconv"
 "strings"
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

// Share the same host, port and transport between Paho and diagnostics.
// Do not include unvalidated input in errors: it may contain credentials.
func mqttEndpoint(broker string) (*url.URL,error) {
 u,err:=url.Parse(broker)
 if err!=nil || u.Hostname()=="" {return nil,errors.New("broker must be a URL such as tcp://host:1883 or ssl://host:8883")}
 if u.User!=nil {return nil,errors.New("put credentials in username/password, not in the broker URL")}
 if (u.Path!="" && u.Path!="/") || strings.ContainsAny(broker,"?#") {return nil,errors.New("broker address must not include a path, query or fragment")}
 if strings.HasSuffix(u.Host,":") || (strings.Count(u.Host,":")>1 && !strings.HasPrefix(u.Host,"[")) {return nil,errors.New("invalid broker port or unbracketed IPv6 address")}
 switch u.Scheme {
 case "tcp","mqtt":u.Scheme="tcp"
 case "ssl","tls","mqtts":u.Scheme="ssl"
 default:return nil,errors.New("broker scheme must be tcp, ssl, tls, mqtt or mqtts")
 }
 port:=u.Port()
 if port=="" {
  if u.Scheme=="ssl" {port="8883"} else {port="1883"}
 } else if n,err:=strconv.ParseUint(port,10,16);err!=nil || n==0 {
  return nil,errors.New("broker port must be 1 to 65535")
 }
 return &url.URL{Scheme:u.Scheme,Host:net.JoinHostPort(u.Hostname(),port)},nil
}

func mqttProbe(broker string) error {
 u,err:=mqttEndpoint(broker)
 if err!=nil {return err}
 addr:=u.Host
 d:=&net.Dialer{Timeout:mqttProbeTimeout}
 if u.Scheme=="ssl" {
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
