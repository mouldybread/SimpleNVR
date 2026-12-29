# Home Assistant (ESPHome)

SimpleNVR can show up in Home Assistant as an ESPHome device. Home Assistant gets a recording switch and two status sensors for each camera, plus one storage sensor for the server. It is off by default.

This guide covers the standard Compose setup from the README (Docker, default bridge network) with Home Assistant running on another machine.

## What you get

For each camera, named after the camera:

- **Recording** switch. Turning it on or off starts or stops recording, the same as the Start and Stop buttons in the web interface. A second command for the same camera within 5 seconds is ignored and the real state is sent again.
- **Recording problem**. On while a continuous recording that is running is failing. It is off for stopped cameras and for event-based cameras.
- **Recording mode**. The mode as text: `continuous`, `event_based` or `no_recording`. It is a diagnostic entity.

For the server:

- **Recording storage free**. The share of free space, in percent, on the filesystem that holds the recordings. It is a diagnostic entity. It updates at most once a minute, and only when the value moves by at least one point.

Home Assistant lists diagnostic entities under a separate heading on the device page.

The Recording switch is the only thing Home Assistant can change. Retention and the disk ceiling are not exposed at all, because lowering them deletes recordings.

## What it does not do

- No live video, MJPEG or snapshots. Use go2rtc in Home Assistant for live video, as before.
- No password login. Only encrypted connections are accepted.
- No services, Bluetooth proxy, voice assistant, OTA updates or log streaming.
- No sensors for events, server version, start time or per-camera disk use. These were in the first design and were not built.

## Turn it on

1. Sign in to SimpleNVR and click the ESPHome Settings button in the header.
2. Turn on **Let Home Assistant control recording**. It applies at once; there is nothing to restart. The dialog should say "ESPHome is on and listening".
3. Publish the port. In your `compose.yaml`, add a line under `ports`:

```yaml
    ports:
      - "127.0.0.1:8443:443"
      - "6053:6053"
```

4. Apply it:

```sh
docker compose up -d
```

Port 6053 is then open to your network. A client without the encryption key cannot do anything, but publish it only on a network you trust.

## Add it in Home Assistant

The default Docker bridge network does not carry mDNS, so Home Assistant will usually not find SimpleNVR by itself. Add it by hand:

1. In Home Assistant, go to **Settings > Devices & services**.
2. Select **Add integration**, search for **ESPHome** and select it.
3. Enter the address of the machine that runs SimpleNVR as the host, and `6053` as the port.
4. When Home Assistant asks for the encryption key, go back to the ESPHome Settings dialog in SimpleNVR, click **Copy key** (or **Show key**) and paste it in.

The device appears as `simplenvr-` followed by four characters, for example `simplenvr-0a1b`.

## The encryption key

The key is made the first time you turn ESPHome on and is kept in `esphome.key`, next to the login file (in `recordings/.auth` with the default setup). Back it up with that folder.

In the dialog:

- **Show key** displays it for up to 60 seconds. **Hide key**, closing the dialog, switching tabs or leaving the page hides it sooner. The page never stores it.
- **Copy key** copies it without showing it. If your browser does not allow copying on this connection, the key is shown so you can select it by hand.
- **Replace key** makes a new key. Click it twice to confirm. Every connected Home Assistant is disconnected and cannot reconnect until you give it the new key.

## If something does not work

| What you see | What to check |
|---|---|
| Home Assistant cannot connect | Is `6053:6053` under `ports` and the container restarted? Does the dialog say "ESPHome is on and listening"? Can Home Assistant reach that machine on port 6053 (firewall)? |
| Home Assistant says the key is wrong | Copy the key again from the dialog. If you replaced it, update it in Home Assistant. |
| The dialog says it is on but not listening | Something else is using port 6053 on the container, or the server is still starting. Check `docker compose logs simplenvr`. |
| The device went unavailable after you added or removed a camera | Expected. The server closes the connection so Home Assistant reads the new list, at most once every 10 seconds. It reconnects by itself. |
| The device went unavailable after you turned ESPHome off | Expected. Turning it off closes port 6053. |

The dialog also shows how many clients are connected and whether discovery is announcing. On the default bridge network, discovery will not reach Home Assistant, so adding by host and port is the normal way.

## Settings you can change

These are environment variables for the container:

| Variable | Effect |
|---|---|
| `SIMPLENVR_ESPHOME_DISABLE_MDNS=1` | Do not announce the device over mDNS. |
| `SIMPLENVR_ESPHOME_ALLOW_PLAINTEXT=1` | For debugging only. Also accepts unencrypted connections. Do not use it on a real network. |

The on/off setting is saved in `recordings/cameras.json`. If you go back to an older SimpleNVR version, ESPHome is off there.

For how it works and what was checked, see the [design note](design/esphome.md) and the [discovery note](design/esphome-discovery.md).
