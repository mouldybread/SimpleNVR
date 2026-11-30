# MQTT event triggers (#15)

MQTT is an extra intake for the existing event system. Each message becomes the same request as `POST /api/events/trigger` and is handled by `triggerEventHandlerWithState`: camera lookup, storage admission, prebuffer pinning, recovery checkpoints and event metadata are unchanged. Recording layout, media URLs and storage policy (#13, #14) are untouched.

## Settings

`GET`/`POST /api/mqtt/settings` (behind the normal login). Stored in `/recordings/mqtt.json`, mode 0600, because it holds the broker password. The API never returns the password (`password_set` only). A POST with an empty password keeps the stored one; send `"clear_password":true` to remove it.

| Field | Meaning |
|---|---|
| `enabled` | Connect to the broker |
| `broker` | `tcp://host:1883` or `ssl://host:8883` (also `tls`, `mqtt`, `mqtts`); no credentials in the URL |
| `username`, `password` | Optional broker credentials |
| `topic_prefix` | Default `camera`; no wildcards, no leading/trailing `/`, no `$` prefix |
| `default_duration_seconds` | Post-trigger duration when the payload has none (1 to 3600, default 30) |

## Topic and payload

Subscription: `<topic_prefix>/+/event`, QoS 1. The middle level is the camera **name** exactly as shown in SimpleNVR, so camera names containing `/` cannot be addressed. Ambiguous names are rejected by the existing handler (409).

Payloads (max 4096 bytes):

- `ON`, `true`, `1`, `detected`, `triggered`: event labelled `MQTT event`.
- `OFF`, `false`, `0`, `clear`, `idle`, `none`, or empty: ignored.
- Any other plain text: used as the label (max 128 characters).
- JSON: `{"label":"Person Detected","duration_seconds":45,"state":"ON"}`. All fields are optional; `state` of OFF is ignored.

The trigger timestamp is the time the message is received by SimpleNVR; payload timestamps are not used. Retained messages are ignored so a reconnect cannot replay old triggers.

## Limits

- Pre-recording is the fixed 30 s ring buffer; it is not configurable.
- Repeated triggers currently each start their own clip (at most 2 concurrent captures per camera; further triggers get 429 and are logged). Extending an open clip is not implemented yet.
- Requested versus captured lead-in is not yet recorded.
- Connection starts about 10 s after process start so camera configuration loads first. Messages that fail (unknown camera, busy, storage) are logged, not retried.
- TLS uses the system trust store; custom CAs and client certificates are not supported yet.
