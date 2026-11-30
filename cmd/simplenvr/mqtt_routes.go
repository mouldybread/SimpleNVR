package main

const mqttSettingsPath="/api/mqtt/settings"

// The settings route serves GET (read) and POST (change). Registering it as a tracked
// mutation makes the shutdown gate wait for an in-flight save, and registering it as
// read-write lets the auth layer accept its GET as well as its POST. Without this the
// auth layer answers every POST with 405 before the handler runs.
func init() {
 mutationPaths[mqttSettingsPath]=true
 readWriteMutationPaths[mqttSettingsPath]=true
}
