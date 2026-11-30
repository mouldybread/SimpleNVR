package main

import (
 "net/http"
 "testing"
)

func TestMQTTSettingsRouteIsTrackedAndAcceptsGetAndPost(t *testing.T) {
 if mqttSettingsPath!="/api/mqtt/settings" {t.Fatalf("route constant changed: %s",mqttSettingsPath)}
 if !mutationPaths[mqttSettingsPath] {t.Fatal("the shutdown gate would not wait for an in-flight MQTT settings save")}
 if !readWriteMutationPaths[mqttSettingsPath] {t.Fatal("the auth layer would reject a read or a save")}
 for _,method:=range []string{http.MethodGet,http.MethodHead,http.MethodPost} {
  if _,ok:=methodPolicy(mqttSettingsPath,method);!ok {t.Fatalf("auth layer refuses %s on the MQTT settings route",method)}
 }
 for _,method:=range []string{http.MethodPut,http.MethodPatch,http.MethodDelete} {
  if _,ok:=methodPolicy(mqttSettingsPath,method);ok {t.Fatalf("auth layer accepts %s on the MQTT settings route",method)}
 }
}
