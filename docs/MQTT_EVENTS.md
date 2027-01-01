# MQTT event triggers (#15)

MQTT is an extra intake for the existing event system. Each message becomes the same request as `POST /api/events/trigger` and is handled by `triggerEventHandlerWithState`: camera lookup, storage admission, prebuffer pinning, recovery checkpoints and event metadata are unchanged. Recording layout, media URLs and storage policy (#13, #14) are untouched.

SimpleNVR is a subscriber only. It does not publish Home Assistant MQTT discovery messages, so nothing appears in Home Assistant by itself; Home Assistant (or any other client) publishes to SimpleNVR.

## Quick start

1. Open the **MQTT Settings** button in the top bar.
2. Turn on **Log events from MQTT**, enter the broker address (for example `tcp://192.168.1.10:1883` or `ssl://broker.example:8883`), add a username and password if the broker needs them, and press **Save**.
3. Look for **Connected and subscribed to events.** The dialog checks once, 3 seconds after saving; **Refresh status** checks again.
4. Publish to `camera/<camera name>/event`, using the camera name exactly as SimpleNVR shows it:

```sh
mosquitto_pub -h BROKER -t 'camera/Front Door/event' -m 'ON'
mosquitto_pub -h BROKER -t 'camera/Front Door/event' -m '{"label":"Person Detected","duration_seconds":45}'
```

In Home Assistant, use the `mqtt.publish` action with the same topic and payload.

## Settings

The modal and `GET`/`POST /api/mqtt/settings` (behind the normal login) edit the same settings. Saving applies at once: SimpleNVR disconnects, then reconnects with the new values. No restart is needed.

Settings are stored in `/recordings/mqtt.json`, mode 0600, because the file holds the broker password. The API never returns the password (`password_set` only). In the modal the password box is never filled in: leave it empty to keep the saved password, type a new one to replace it, or use **Clear saved password** (click twice to confirm) to remove it. A POST with an empty password keeps the stored one; send `"clear_password":true` to remove it.

| Field | Meaning |
|---|---|
| `enabled` | Connect to the broker |
| `broker` | `tcp` and `mqtt` default to port 1883; `ssl`, `tls` and `mqtts` to 8883. An explicit port overrides the default. Bracket IPv6 addresses, e.g. `mqtts://[::1]`. No credentials, paths, queries or fragments in the URL. |
| `username`, `password` | Optional broker credentials (each at most 256 characters) |
| `topic_prefix` | Default `camera`; no wildcards, no leading/trailing `/`, no `$` prefix, at most 128 characters |
| `default_duration_seconds` | Post-trigger duration when the payload has none (1 to 3600, default 30) |

A broker is required only while MQTT is enabled. If `mqtt.json` exists but cannot be read or is invalid, MQTT stays off, the reason is logged at startup, and the modal shows the defaults; saving from the modal replaces the file.

## Topic and payload

Subscription: `<topic_prefix>/+/event`, QoS 1. The middle level is the camera **name** exactly as shown in SimpleNVR, so camera names containing `/` cannot be addressed. Ambiguous names are rejected by the existing handler (409).

Payloads (max 4096 bytes):

- `ON`, `true`, `1`, `detected`, `trigger`, `triggered` (any case): event labelled `MQTT event`.
- `OFF`, `false`, `0`, `clear`, `idle`, `none`, or empty: ignored.
- Any other plain text: used as the label (max 128 characters).
- JSON: `{"label":"Person Detected","duration_seconds":45,"state":"ON"}`. All fields are optional; a `state` of OFF (or one of the other ignored words) is ignored. A `duration_seconds` outside 1 to 3600 is rejected and logged.

The trigger timestamp is the time SimpleNVR receives the message; payload timestamps are not used. Retained messages are ignored so a reconnect cannot replay old triggers.

## What a message does

- On a camera that is recording in event-based mode, the event queues a clip: the pre-recording window plus the post-trigger duration. On any other camera the event is logged without a clip.
- Pre-recording uses a fixed 30 s window; it is not configurable. The buffer is made of 5 s segments and only finished segments count, so the footage before an event is typically 25 to 30 s, and a `partial` lead-in is normal. Each event that queues a clip records how much of the window was available (`lead_in`); see `docs/EVENT_LEAD_IN.md`.
- A repeat trigger while a clip is open is logged as its own event and can queue one follow-on clip; it does not lengthen the open clip. See `docs/EVENT_FOLLOW_ON.md`.
- Events appear on the timeline and in the Event Log. Labels without their own icon show a bell. Markers that are close together share one marker with a count; the tooltip shows camera, label, trigger time, duration and lead-in.
- At most 2 captures are active per camera. Triggers that cannot be admitted get 429 and are logged.

## Troubleshooting a connection

The settings API reports transport separately from event delivery. `connected` only means the connection is open. `subscribed` becomes true only when the broker grants QoS 0 or 1 for the requested `subscription` filter on that connection. This does not guarantee a publisher is sending messages.

`subscription_status` is `disabled` when MQTT is off, `disconnected` without an open connection, `pending` while awaiting confirmation, or `subscribed` after a grant. A `refused` result means the broker rejected the filter (check topic permissions); `failed` means a subscription error or a missing or invalid grant. Each reconnect requests a fresh subscription. After fixing permissions, save settings to reconnect.

While MQTT is enabled but not connected, SimpleNVR logs `MQTT not connected to <broker>: <reason>` 15 s after settings are applied and then once a minute. The reason comes from SimpleNVR's own TCP/TLS check against the broker, using the same system trust store: for example `x509: certificate signed by unknown authority`, a hostname mismatch, `connection refused` or a timeout. If that check succeeds, the line says so and the broker may be rejecting the username, password or client; check the broker's own log, because a rejected login is not visible from SimpleNVR's check. Read the lines with `docker logs`.

## Limits

- Messages that fail (unknown camera, ambiguous name, busy, storage, bad payload) are logged and not retried. The log line includes the topic and the HTTP-style status.
- The connection uses a clean session. Messages published while SimpleNVR is disconnected are not delivered afterwards. The client reconnects automatically and retries the first connection every 10 seconds.
- MQTT starts after camera configuration is loaded and startup recovery has finished, so early messages are not matched against an empty camera list.
- `tcp://` sends the password unencrypted. Use `ssl://` on untrusted networks.
- TLS uses the system trust store, which SimpleNVR reads when it starts. A CA added to the system store (for example with `update-ca-certificates` inside the container) is used only after SimpleNVR restarts; for a container, `docker restart` is enough but the CA must be added again if the container is recreated. Custom CAs set in the GUI, self-signed broker certificates that are not in the system store, and client certificates are not supported yet.
- Several SimpleNVR instances on one broker and prefix would all react to the same message.
