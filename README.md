<div align="center">

[![GitHub stars](https://img.shields.io/github/stars/mouldybread/SimpleNVR?style=for-the-badge)](https://github.com/mouldybread/SimpleNVR)
[![GitHub release](https://img.shields.io/github/v/release/mouldybread/SimpleNVR?style=for-the-badge)](https://github.com/mouldybread/SimpleNVR/releases)
[![Image pulls](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fipitio.github.io%2Fbackage%2Fmouldybread%2FSimpleNVR%2Fsimplenvr.json&query=%24.downloads&label=image%20pulls&style=for-the-badge)](https://github.com/mouldybread/SimpleNVR/pkgs/container/simplenvr)
[![Image size](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fipitio.github.io%2Fbackage%2Fmouldybread%2FSimpleNVR%2Fsimplenvr.json&query=%24.size&label=image%20size&style=for-the-badge)](https://github.com/mouldybread/SimpleNVR/pkgs/container/simplenvr)
[![GitHub issues](https://img.shields.io/github/issues/mouldybread/SimpleNVR?style=for-the-badge)](https://github.com/mouldybread/SimpleNVR/issues)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo-light.svg" alt="SimpleNVR logo" width="160">
  </picture>
</p>

# SimpleNVR
</div>



SimpleNVR records RTSP cameras and event streams. Use the web interface to add cameras (or import them from go2rtc), play back recordings, review events and export clips.

It is deliberately lean. It leaves live viewing and sharing camera feeds to go2rtc and similar tools, and event detection to Home Assistant, rather than duplicating that functionality.

<img src="docs/images/web-interface.png" alt="The SimpleNVR web interface showing three cameras and the timeline" width="100%"></a>



## Install

You need Docker with Compose running Linux containers. The example uses `ghcr.io/mouldybread/simplenvr:latest`, which follows the [Latest stable release](https://github.com/mouldybread/SimpleNVR/releases/latest), not pre-releases or the development branch.

For a repeatable install, replace `latest` with a specific stable release tag and use the Compose file and documentation from that tag. This checkout may describe features that have not shipped yet.

1. Make a folder and copy [docs/compose/compose.yaml](docs/compose/compose.yaml) into it as `compose.yaml`.
2. Create the data folders and give the container user access:

```sh
mkdir -p recordings exports certs
chown 1000:1000 recordings exports certs
chmod 700 exports
```

3. Start it:

```sh
docker compose up -d
```

4. Get the one-time setup code from the logs:

```sh
docker compose logs simplenvr
```

5. Open `https://localhost:8443`. Enter the setup code, pick a username and choose a password of at least 15 characters. Then sign in.

Your browser will warn about the certificate. That is expected: SimpleNVR makes its own self-signed certificate on first start. To use your own, put `cert.pem` and `key.pem` in the `certs` folder.

The certificate SimpleNVR makes is valid for one year. If it has expired or has less than 30 days left when SimpleNVR starts, SimpleNVR replaces it. Browsers then warn again, and a sender that trusts the old certificate needs the new `certs/cert.pem`. SimpleNVR never renews a certificate you supply.

By default SimpleNVR only listens on the machine it runs on. To reach it from other devices, change the port line in `compose.yaml` or use a reverse proxy you trust. Keep the `Host` header unchanged if you use a proxy.

If you lose your password, stop SimpleNVR and run `docker compose run --rm simplenvr auth set-password admin`, then start it again.

## Add cameras and record

- Click the Cameras button to open the Cameras dialog. Add an RTSP URL, or import streams from go2rtc.
- The ? buttons open a short explanation. Turn them off under Settings, Show help, once they are not needed. The choice applies to the browser it was made in.
- Pick a recording mode for each camera: continuous, event-based (with a short pre-recording buffer), or none. Choosing continuous or event-based also starts recording. Adding a camera does not.
- To change several cameras at once, select them with the checkboxes in the Cameras dialog, or use Select all. The bar above the table then sets the recording mode and the days to keep, and starts or stops recording. Keep the page open until it has finished: the cameras are changed one after the other.
- If any selected camera is still waiting for a change, the new batch is not sent. Your selection and unsent days-to-keep value stay in place. Retry after the change finishes, or select only cameras that are free. A failure after a batch starts is reported without stopping the remaining changes.
- Live view needs go2rtc running on the host in the camera's RTSP URL, with its API on port `1984`. The camera name must match the go2rtc stream name.
- If a camera fails to record, its status shows "Recording failed". The "Recording enabled" setting only means you asked for recording.
- Removing a camera also deletes its recordings. Files or folders that are already gone do not stop it. Files SimpleNVR did not create are kept, and the message says where they are.
- Click a column heading in the Cameras dialog to sort by it, again to reverse it, and a third time to return to your own order. The rows are sorted by that click and when the dialog opens, so a camera does not move while it is being changed. Sorting is only for viewing: drag a camera by its handle to change your own order.
- The bell in the header holds all notifications. New ones drop down for a few seconds. Warnings and errors stay in the list until you dismiss them, in that browser. Long-running work, such as removing cameras or deleting all recordings, shows its progress there and goes on if you close the page.

Recordings are saved to `recordings/<camera>/<YYYYMMDD>/`. The day folder uses the UTC date, not your local date.

A continuous camera is recorded by one long-running FFmpeg process that keeps the camera connection open and starts a new file about every 10 minutes, at the next keyframe. Files join with no gap between them. By default a file appears on the timeline and can be played only once it is finished. To play the newest recording while it is still being written, set `SIMPLENVR_RECORDING_FORMAT=hybrid` (see below). If the camera drops, SimpleNVR reconnects after 5 seconds, and the time in between is a real gap in the recording.

### Recording settings (optional)

Both settings are environment variables in your `compose.yaml`. They are read when a recording session starts, so restart SimpleNVR after changing them. A value that is not valid is ignored with one line in the log, and recording continues with the default.

| Variable | Default | Meaning |
| --- | --- | --- |
| `SIMPLENVR_RECORDING_FORMAT` | `faststart` | `faststart` or `hybrid`. See below. |
| `SIMPLENVR_SEGMENT_SECONDS` | `600` | Target length of each file, in whole seconds from 15 to 3600. |

- **faststart** writes each file so it can be read only after it is closed, when FFmpeg moves the index to the front. If FFmpeg is killed, the file that was open is lost.
- **hybrid** writes a fragmented MP4 that can be read while it grows and after a crash. FFmpeg turns it into a regular MP4 when it closes. It needs FFmpeg 7.1 or newer. With an older FFmpeg, SimpleNVR logs one line and uses `faststart`.

With `hybrid`, the newest recording is drawn on the timeline as an amber block that advances in 10-second steps. You can play it, about 10 seconds behind the newest footage. It has been tried in Chrome and Firefox, not in Safari or on iOS. Shorter files mean more files: at 60 seconds, 34 cameras over a year is about 17.9 million files, against 1.8 million at 600 seconds.

## Play back

Use the timeline to find recordings and events. Recordings that meet, overlap or are less than 5 seconds apart are drawn as one block, and playback carries on into the next recording. A longer gap, such as a camera restart or an outage, shows as a gap, and playback stops there. Playback can pause briefly while the next recording loads. With the `hybrid` recording format you can also play the newest recording while it is still being written.

To find an exact moment:

- Click the timeline to play from there, or drag the white line. Its time is shown to the second while you drag, and playback jumps when you let go. Escape puts the line back.
- Zoom with the mouse wheel or the `+` and `-` buttons, down to a quarter of an hour across the timeline.
- When zoomed in, move through the day with the scroll bar, with Shift and the mouse wheel, or by holding the white line at an edge.

## Light and dark theme

The web interface follows your browser or system setting, light or dark. To choose for yourself, use the theme button, the last button on the right of the header. Each click steps through System, Light and Dark, and the icon shows the current choice (monitor, sun or moon). System follows your device. The choice is saved in your browser, so it applies to that browser only.

The sign-in and first-run setup pages follow the system setting only, because they run before the web interface loads and cannot read your saved choice. Video tiles stay dark in both themes.

## Keeping disk space under control

There are two limits. Whichever is reached first wins.

- **Retention.** Each camera keeps recordings for 1 to 365 days. Use 0 for no age limit. New cameras start at 7 days.
- **Disk ceiling.** SimpleNVR checks how full the disk holding `/recordings` is every 5 minutes. At 2 points below the ceiling (78% with the default 80%) it deletes the oldest day of recordings for each camera. It never deletes the current UTC day. Set the ceiling between 10% and 95% in the Cameras dialog under Filesystem Usage.

Deleted recordings cannot be recovered. Recording never stops because of the ceiling.

Disk used per camera shows "Unavailable" if the folders could not be fully read. Refresh the page after a restart if it takes a while.

## Export video

1. Select the cameras to export (up to 8).
2. Move the playhead, then click the Export range button.
3. Set the start and end by dragging the handles or with the arrow buttons.
4. Choose a mode and click Export.

Modes:

- **Copy** (default) does not re-encode, so it is fast and loses no quality. To cut cleanly, the range may grow at each end, by up to 30 seconds by default. The saved range is shown. If no clean cut is possible, the export is refused and you can use Accurate.
- **Accurate** re-encodes to cut at the exact times. It is slower and not lossless.

SimpleNVR makes one export per camera and prepares them in order. When one is ready, click Download. Files are kept for 30 minutes and are lost on restart. Exports need the `exports` folder from the Compose file.

An export that crosses several recordings joins them. A gap between two recordings is skipped, so the exported video is shorter than the range by the length of the gap. The server log notes each gap and overlap it joined. The start and end of the range must fall inside recordings, or the export is refused.

Copy cannot cut inside a single recording longer than about two hours. Use Accurate for those. See [large exports](docs/LARGE_MEDIA_EXPORTS.md) for limits and settings.

## Sessions

A session ends after 20 minutes without activity, or 8 hours after sign-in. To change these, click the lock button in the header, enter new values in minutes and choose Save and restart. This restarts SimpleNVR, pauses recording until it is back and signs everyone out. It relies on `restart: unless-stopped` in your Compose file.

Idle time can be 1 minute to 24 hours. Maximum session length can be 5 minutes to 30 days, and must not be shorter than the idle time. See [authentication](docs/AUTHENTICATION.md).

## Events

Events mark moments on the timeline and, for event-based cameras, start a clip with 30 seconds of pre-recording. If another trigger arrives while a clip is recording, it is logged as its own event and may queue one more clip of the same length.

Click the View Events button to review events. Refresh updates markers for the day currently on screen when the event list arrives, without interrupting playback. Clear All Events removes event records only, never recordings.

### Home Assistant and other systems (HTTP)

Create an event token:

```sh
docker compose run --rm simplenvr auth rotate-event-token
```

The token is shown once. Store it in your secrets, for example Home Assistant secrets. Creating a new token signs everyone out of the dashboard.

To trigger an event, send `POST /api/events/trigger` with these headers and a JSON body:

```text
Authorization: Bearer TOKEN
Content-Type: application/json
```

```json
{
  "camera_name": "Front Door",
  "label": "Person Detected",
  "start_time": "2026-12-03T11:30:00Z",
  "duration_seconds": 30
}
```

- `camera_name` must match one camera exactly (up to 256 characters).
- `label` is up to 128 characters.
- `start_time` is an RFC 3339 time.
- `duration_seconds` is 1 to 3600.

A successful reply includes `event_id`, `recording_queued` and `lead_in`, and may include `follow_on` (`pending` or `dropped`). Errors: `404` unknown camera, `409` more than one camera with that name, `429` or `503` try again shortly (with `Retry-After`), and a storage error if the disk is too full to record.

The token can only trigger events. The sender must reach SimpleNVR over HTTPS with a certificate it trusts.

### MQTT

Click the MQTT Settings button, turn on Log events from MQTT, enter your broker address (and username and password if needed) and Save. It applies straight away.

Publish `ON`, or JSON such as `{"label":"Person Detected","duration_seconds":45}`, to `camera/<camera name>/event`. Use the camera name exactly as shown. Use an `ssl://` broker address unless your network is trusted. See [MQTT events](docs/MQTT_EVENTS.md).

### Home Assistant (ESPHome)

SimpleNVR can also appear in Home Assistant as an ESPHome device, with a recording switch and health sensors for each camera. It is off by default. Click the ESPHome Settings button, turn it on, publish port `6053` and add the device in Home Assistant with the key shown there. It does not provide live video; use go2rtc in Home Assistant for that. See [Home Assistant (ESPHome)](docs/ESPHOME.md).

## Monitoring resource use (optional)

SimpleNVR can record how hard it works the disk, CPU and memory, so you can see over weeks and months whether the disk is being thrashed or anything is creeping up. It is off by default. When it is off, nothing runs and nothing is read. When it is on it only records and marks days. It sends no alerts and never changes how recording works. It needs Linux.

To turn it on, uncomment `SIMPLENVR_STATS: "1"` in the `environment` section of your `compose.yaml` and restart. The lines are in the [example file](docs/compose/compose.yaml).

| Variable | Default | Meaning |
| --- | --- | --- |
| `SIMPLENVR_STATS` | off | `1` turns it on. Any other value is off. |
| `SIMPLENVR_STATS_DIR` | `/recordings/.stats` | Where the files go. Must be an absolute path. The default is inside the recordings folder, so it needs no new mount. |
| `SIMPLENVR_STATS_INTERVAL` | `60s` | Time between samples, from `10s` to `10m`. |

If a value is not valid, the statistics do not start and SimpleNVR starts and records as normal. The log says which value was wrong.

Files in the stats folder:

- `daily/YYYYMMDD.json`: one summary per day, with the minimum, mean, 95th percentile and maximum of each figure, a `status` of `ok` or `warn`, and the list of warnings. The newest 120 are kept.
- `history.csv`: one line per day for plotting, the newest 120 days. Columns: `date`, `status`, `samples`, `net_rx_bytes` (bytes received from cameras and clients), `io_wchar_bytes` (bytes SimpleNVR wrote), `write_amplification` (bytes written over bytes received), `avg_cores`, `mem_anon_max`, `pub_ms_p95` (time to finish one recording file), `psi_io_some_avg60_max` (share of time stalled on disk, peak) and `warnings` (how many). An empty field means that figure was not available that day.
- `raw/YYYYMMDD.csv`: one line per sample for the current day. A finished day is deleted as soon as its summary is written, and never kept more than 3 days.
- `state.json`: the last day and sample written, so a gap is noticed.

Days are UTC days, the same as the recording folders. The files are plain CSV and JSON. The stats folder starts with a dot, so the web interface, exports, retention and orphan cleanup all ignore it. Writing is about one small line a minute. Where Linux does not provide a figure, for example disk statistics that the file system does not report, that figure is left empty, never written as zero.

A day is marked `warn` when any of these hold. They are starting points and are not alerts.

| Figure | Warns when |
| --- | --- |
| Bytes received in a day | more than 25% away from the median of the last 7 days (needs 3 earlier days) |
| Write amplification | above 2.5 |
| Bytes published over bytes received | below 0.9 |
| Time to finish a recording file | 95th percentile above 1 second |
| Failed publishes, refused publishes, out-of-memory kills | any |
| Disk stall (some) | mean of the 5-minute peaks above 20% |
| Disk stall (full) | day mean above 2% |
| Memory waiting to be written | rises through the whole day |
| App heap | end of day above 1.5 times the start, 3 days running |
| Goroutines | day mean above 1.5 times the 7-day median |
| CPU cores used | above 2 times the 7-day median |
| Recorder restarts | more than 10 for one camera in a day |
| Open files | above 70% of the limit |
| Disk full | at or above the ceiling, 3 days running (the pruner normally holds it 2 points below) |

A stream-copy recording writes each byte about once, so write amplification near 1.0 is normal. Near 2.0 means every finished file is written twice.

## Storage advice

- Record to a dedicated local disk. Check it is mounted before starting the container.
- Stop the container before changing or unmounting the recordings disk.
- Watch free space. Test your cameras and storage before relying on them.
- Back up `recordings/cameras.json` and the `recordings/.auth` folder if you want to keep your settings and login.

[License](LICENSE.md) | [Disclaimer](DISCLAIMER.md)
