# ESPHome integration: design note

Tracking issue: #35. Integration branch: `feature/esphome-integration`. Template: mouldybread/android-stream-viewer#42 (final PR #56).

User guide: [ESPHOME.md](../ESPHOME.md).

## Goal

SimpleNVR speaks the ESPHome native API and advertises itself over mDNS, so Home Assistant finds it as an ESPHome device. It is mostly a monitoring device with a few switches. It is not an ESP device and claims nothing beyond what the protocol needs. The web interface, the HTTP API, the event token and MQTT stay as they are.

## Pinned versions

Read on 14 December 2026.

| Item | Value | Where it was read |
|---|---|---|
| ESPHome release followed | 2026.11.3 (latest release, published 10 December 2026) | GitHub releases, esphome/esphome |
| Server API version in `HelloResponse` | 1.19 | `api_connection.cpp` for 2026.11.3 (ESPHome API docs): `resp.api_version_major = 1; resp.api_version_minor = 19;` |
| CI client | `aioesphomeapi` 46.34.0 (latest release, published 7 December 2026) | GitHub releases, esphome/aioesphomeapi |

API 1.20 exists on ESPHome `dev` (crash report messages). It is newer than the release tag, and this server does not have those messages, so it must not report 1.20. Re-read these values at the start of CP1 if a newer ESPHome release has appeared.

Re-read on 14 December 2026 at the start of CP1: `aioesphomeapi` 46.34.0 is still the latest release, and ESPHome 2026.11.3 is still the release the ESPHome site points to. Nothing changed.

## Where the CP1 message numbers come from

The message ids and base field numbers in `internal/esphome/proto` (Hello, Disconnect, Ping, DeviceInfo, ListEntities request and done, SubscribeStates, DeviceCapabilities) were taken from `docs/design/esphome.md` in mouldybread/android-stream-viewer. That note says it read them from `api.proto` on `dev`, not at the 2026.11.3 tag, and that these base fields are older than the 2026.11 beta cut. `api.proto` at the tag could not be read for CP1. The first check against the tag is the `aioesphomeapi` interop run in CP2.

Update: the field numbers were later checked against `api.proto` at the 2026.11.3 tag, and the `aioesphomeapi` interop jobs in CI pass.

## Decisions

- The feature is off by default. Turning it off closes port 6053 and stops advertising.
- Noise encryption `Noise_NNpsk0_25519_ChaChaPoly_SHA256`. The key is 32 random bytes, base64, made on first use and stored with the other secrets. No password login (removed from the ESPHome API in 2026.1.0).
- Key provisioning from a client is not supported. The page shows the key on request for manual entry, holds it in memory for at most 60 seconds and never stores it.
- Release builds and the default Docker image accept encrypted connections only. Plaintext exists for tests and a debug setting (`SIMPLENVR_ESPHOME_ALLOW_PLAINTEXT=1`).
- Crypto: `crypto/ecdh` (X25519), ChaCha20-Poly1305 from `golang.org/x/crypto` (already an indirect dependency; CP6 checks the standard library first), Noise responder written by hand with known-answer tests.
- Protocol: hand-written protobuf codec in `internal/esphome/proto`. No generated code.
- mDNS: `github.com/brutella/dnssd` (MIT), confirmed in CP7.
- Code lives in `internal/esphome/...` and talks to SimpleNVR through one `Backend` interface implemented in `cmd/simplenvr`.

## What is supported

- One TCP server on port 6053, with a small client limit.
- Encrypted connections.
- The entities in the next section, pushed when they change.
- Discovery through mDNS, or manual add by host and port.
- A settings dialog on the web page (house icon in the header) and four session-protected routes: `status`, `settings`, `key` and `regenerate-key` (CP8). The on/off setting applies at once, with no restart.

## What is not supported

- Password login.
- Camera images, snapshots, MJPEG and video. Live video is done with go2rtc in Home Assistant.
- Services (`play_stream`, `start_tour` in the template). Nothing here is worth one.
- Bluetooth proxy, voice assistant, OTA, log streaming, crash reports.
- Setting the key from a client, and the all-zero provisioning key.
- Changing the disk ceiling, retention or recording mode from Home Assistant.

## Entities

What is built (CP3, `cmd/simplenvr/esphome_backend.go`):

- Per camera, with the camera name in the entity name: `camera_<Camera.ID>_recording` (switch), `camera_<Camera.ID>_problem` (binary sensor, class `problem`, on only while a running continuous recording is failing) and `camera_<Camera.ID>_mode` (text sensor, diagnostic, the recording mode).
- For the server: `recording_storage_free` (sensor, `%`, one decimal, diagnostic, at most once a minute, changes of at least 1 point).

The tables below are the original plan. Only the Recording switch, Recording problem and the storage sensor above (as `recording_storage_free`) exist, in the simpler form just described. Everything else in the tables was not built, and no checkpoint is planned for it. The recording mode text sensor was built and is not in the tables.

Keys come from fixed object ids and never change. Unknown values are sent as unavailable.

Server (planned)

| Object id | Name | Kind | Source |
|---|---|---|---|
| `started_at` | Started at | text sensor, `timestamp` | process start time |
| `version` | Version | text sensor, diagnostic | build version (open) |
| `problem` | Problem | text sensor | fixed words from recording health and storage inspection |
| `disk_used` | Disk used | sensor, `%` | `readFilesystemUsage(recordingsRoot)` |
| `disk_free` | Disk free | sensor, `GB` | `readRecordingStorageCapacity` |
| `disk_ceiling` | Disk ceiling | sensor, `%`, diagnostic | `recordingFilesystemCeiling.get()` |
| `events_24h` | Events (24 h) | sensor, count | `nvr.events` |

Per camera (planned; object ids are `camera_<Camera.ID>_...`)

| Suffix | Name | Kind | Source | Changeable |
|---|---|---|---|---|
| `recording` | Recording | switch | `Camera.IsRecording`; start and stop through `nvr.transitionRecordingAndSave` | yes |
| `problem` | Recording problem | binary sensor, `problem` | `snapshotContinuousHealth` | no |
| `last_event` | Last event | text sensor, `timestamp` | newest `Event.StartTime`; unavailable when the camera name is shared | no |
| `retention` | Retention days | sensor, diagnostic, off by default | `Camera.RetentionDays` | no |
| `disk_camera` | Disk used (camera) | sensor, diagnostic, off by default | `recordingDiskUsage` | no |

Rules

- The Recording switch reports the real state after the transition, not the command. One command per camera runs at a time, with a 5 second cooldown. A command during the cooldown is ignored and the state is sent again.
- Values are checked every 5 seconds and sent only when they change, with per-entity limits and at most 10 state messages per second per client.
- When the camera list changes, subscribed clients are closed (at most once per 10 seconds) and Home Assistant reads the list again. The protocol has no "list changed" message.
- Not exposed: camera source URL and credentials, `RecordDir` or any path, event labels, tokens, the Noise key. Disk ceiling and retention are read-only because lowering them deletes recordings.

## Existing settings storage

Settings are saved in `/recordings/cameras.json` through `persistedDocument` (`filesystem_ceiling.go`), written by `saveAtWithWriter` and read by `loadAt` and `decodeState` (`persistence.go`).

- `decodeState` decodes without rejecting unknown top-level keys. An older SimpleNVR build therefore starts when the file has an ESPHome key.
- An older build does not write the key back on its next save, so the feature is off again after a rollback. That is the safe direction.
- The on/off setting is a new top-level key. Adding it means changing `persistedDocument`, `saveAtWithWriter`, `loadAt` and the validation in `decodeState`. A missing key means off. An invalid value is an error, like the ceiling. This change lands in CP2, with the server that reads the setting.
- The key, device name and MAC address are not stored in `cameras.json`. They go in a separate file next to the login file (CP2 and CP6).

## Threat model

- Port 6053 is open to the local network. The Noise key is the only protection, so a client without it can do nothing.
- Every frame and field has a size limit. A client that has not finished the handshake can do nothing and times out. The number of clients is capped.
- The key is never in a log line, a status answer or an error message. It is only in the answers of the key routes (CP8).
- No camera source URL, password, token or file path is sent over the API.
- Commands go through the same functions as the HTTP routes. The only write is the per-camera Recording switch.
- Plaintext is refused unless the debug setting is on, and the server logs a warning at start when it is.
- mDNS needs multicast. The default Docker bridge network does not carry it, so the default install is added by host and port. Host networking would also open the HTTPS port, so it waits for a listen-address setting (open question in #35).

## Checkpoints

CP0 design and switch. CP1 protocol core. CP2 server, identity and the on/off setting in `cameras.json`. CP3 entities and state. CP4 services (dropped). CP5 dynamic entities. CP6 encryption. CP7 discovery. CP8 API (8a) and page (8b), done. CP9 user guide (9a), a hand check with Home Assistant (9b) and a live refresh of the camera list in the camera settings dialog (9c, found in 9b), done except for mDNS discovery (see below). Details are in #35.

## Not verified yet

- The Go code is compiled and tested in CI, which passed through CP9c.
- Checked by hand on 15 December 2026 against Home Assistant 2026.12.2, with SimpleNVR in Docker on the default bridge network on a separate test machine: adding by host and port, a wrong key refused and the right key accepted, the entities that exist (per camera the Recording switch, the recording problem sensor and the recording mode sensor, and for the server Recording storage free), the Recording switch in both directions and its cooldown, adding and removing a camera (Home Assistant reconnected by itself and read the new list), replacing the key, turning ESPHome off and on, a container restart, and no key in the log. The camera dialog did not follow changes made from Home Assistant until it was reopened; CP9c fixed that.
- mDNS discovery is not verified. The hand check ran on the default bridge network, which carries no multicast, so Home Assistant was never offered the device by itself. Whether Home Assistant lists it under Discovered on a network that carries multicast, and what the dialog's Discovery line shows there, is still unchecked.
- The licence question (CC BY-NC-SA 4.0 on `LICENSE.md`) is open in #35.
