package main

import (
 "errors"
 "net"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
)

func TestMQTTProbeRefusesUntrustedCertificate(t *testing.T) {
 srv:=httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter,*http.Request){}))
 defer srv.Close()
 err:=mqttProbe("ssl://"+strings.TrimPrefix(srv.URL,"https://"))
 if err==nil {t.Fatal("a certificate the system does not trust was accepted")}
 if !strings.Contains(err.Error(),"certificate") {t.Fatalf("error does not name the certificate: %v",err)}
}

func TestMQTTProbeTCPReachableAndRefused(t *testing.T) {
 l,err:=net.Listen("tcp","127.0.0.1:0")
 if err!=nil {t.Fatal(err)}
 addr:=l.Addr().String()
 if err:=mqttProbe("tcp://"+addr);err!=nil {t.Fatalf("reachable listener failed the check: %v",err)}
 l.Close()
 if err:=mqttProbe("tcp://"+addr);err==nil {t.Fatal("closed port passed the check")}
}

func TestMQTTProbeRejectsBadURL(t *testing.T) {
 if err:=mqttProbe("tcp://[::1");err==nil {t.Fatal("malformed broker URL passed the check")}
}

func TestMQTTNotConnectedMessage(t *testing.T) {
 got:=mqttNotConnectedMessage("ssl://mq:8883",errors.New("x509: certificate signed by unknown authority"))
 if !strings.Contains(got,"ssl://mq:8883") || !strings.Contains(got,"unknown authority") {t.Fatalf("failure message lacks broker or reason: %q",got)}
 ok:=mqttNotConnectedMessage("tcp://mq:1883",nil)
 if !strings.Contains(ok,"rejecting") || strings.Contains(ok,"password:") {t.Fatalf("success-path message is wrong: %q",ok)}
}
