# Emoji and symbol inventory

Sweep of `ui/vector-icons` at 3504bab, run with `vector-icons-sweep.ps1` (108 hits in 25 files, including the spec itself). Line numbers are from that run. Surface is where the icon is shown. The mapping uses Lucide 1.93.0 names.

Glyphs matched: emoji, arrows, miscellaneous technical symbols, geometric shapes, dingbats, `FE0F`, JavaScript `\u` escapes and numeric HTML entities. Not matched: `×`, `&times;`, `—` and box-drawing characters. The pattern misses `⋮` (U+22EE), so the drag handle was added by hand.

## Interface

| File:line | Glyph | Meaning | Surface | Lucide icon | Checkpoint |
|---|---|---|---|---|---|
| `cmd/simplenvr/login_page.go:36` | 🔴 | Brand mark on the login page | DOM, server-generated string | `circle-dot` (inline SVG) | CP1 |
| `web/templates/index.html:15` | 🔴 | Brand mark | DOM | `circle-dot` | CP1 |
| `index.html:27`, `playback-seek-session.js:20`, `tests/acceptance/browser_playback_control.py:5-6` | ▶️ ⏸️ | Play / pause | DOM | `play`, `pause` | CP1 |
| `index.html:28`, `playback-video-controls.js:26` | 🔇 🔊 | Muted / sound | DOM | `volume-x`, `volume-2` | CP1 |
| `index.html:29` | ⛶ | Fullscreen | DOM | `maximize` | CP1 |
| `index.html:32-37` | 📋 📤 📹 🔒 📡 🏠 | Header: events, export, cameras, session, MQTT, ESPHome | DOM | `clipboard-list`, `upload`, `video`, `lock`, `radio`, `house` | CP1 |
| `index.html:42` | ✕ | Close export panel | DOM | `x` | CP1 |
| `events.js:32` | 📋 | Event log title | DOM | `clipboard-list` | CP2 |
| `events.js:41` | 🗑️ | Clear All Events | DOM | `trash-2` | CP2 |
| `events.js:43` | 🔄 | Refresh | DOM | `refresh-cw` | CP2 |
| `events.js:50,52` | ⏮️ ◀️ ▶️ ⏭️ | Pagination | DOM | `skip-back`, `chevron-left`, `chevron-right`, `skip-forward` | CP2 |
| `events.js:165` | 🔔 | Fallback event icon | DOM and canvas | `bell` | CP2 |
| `events.js:211,213,214,216` | 📹 🕐 ⏱️ 📺 | Event row details and View Recording | DOM | `video`, `clock`, `timer`, `monitor-play` | CP2 |
| `playback-state.js:12` | 👁️ 👤 🚗 ⚠️ ⏱️ 📦 🎒 🔔 ➡️ 🚨 | `EVENT_ICONS` map | DOM and canvas | `eye`, `user`, `car`, `triangle-alert`, `timer`, `package`, `backpack`, `bell`, `arrow-right`, `siren` | CP2 |
| `playback-canvas.js:55` (no literal glyph) | from the map | Timeline marker drawn with `fillText` | Canvas | `Path2D` from `ICON_PATHS`, white | CP2 |
| `playback-canvas.js:102` (no literal glyph) | from the map | Tooltip heading | DOM | `iconElement()` | CP2 |
| `playback-canvas.js:104-106` | 📹 🕐 ⏱️ | Tooltip camera, time, duration | DOM | `video`, `clock`, `timer` | CP2 |
| `index.html:55` | 📷 ▼ | Hidden section heading and toggle | DOM | `camera`, `chevron-down` | CP3 |
| `index.html:58,62,82` | 🔗 ➕ 📹 | Hidden section subheadings | DOM | `link`, `plus`, `video` | CP3 |
| `index.html:80` | ✓ | Cleanup complete | DOM | `check` | CP3 |
| `index.html:90,99` | ⚠️ | Delete dialog headings | DOM | `triangle-alert` | CP3 |
| `modals.js:291,337` | 📹 | Cameras dialog title and list heading | DOM | `video` | CP3 |
| `modals.js:294` | 🔗 | Go2RTC heading | DOM | `link` | CP3 |
| `modals.js:303` | ➕ | Add camera heading | DOM | `plus` | CP3 |
| `modals.js:332` | ✓ | Cleanup complete | DOM | `check` | CP3 |
| `toast.js:8-11` | ✓ ✗ ⚠ ℹ | Toast types | DOM | `check`, `x`, `triangle-alert`, `info` | CP3 |
| `web/templates/cameras.html:4` (missed by the pattern) | ⋮⋮ | Drag handle | DOM, server-rendered Go template | `grip-vertical` | CP3 |
| `playback-camera-date.js:27` | `&#9660;` | Camera dropdown caret | DOM, entity inside `innerHTML` | `chevron-down` | CP3 |
| `web/static/app.js:80,395,398` | ❌ ⛶ ⛉ | Legacy file that nothing loads | DOM | none; delete the file | CP3 |

## Documentation

| File:line | Glyph | Replacement text | Checkpoint |
|---|---|---|---|
| `README.md:73` | 📹 | the Cameras button | CP4 |
| `README.md:99` | 📤 | the Export range button | CP4 |
| `README.md:122` | 📋 | the Events button | CP4 |
| `README.md:161` | 📡 | the MQTT Settings button | CP4 |
| `README.md:167` | 🏠 | the ESPHome Settings button | CP4 |
| `docs/ESPHOME.md:32,57` | 🏠 | the ESPHome Settings button | CP4 |
| `docs/MQTT_EVENTS.md:9` | 📡 | already names MQTT Settings; drop the glyph | CP4 |

## Tests that assert glyphs

| File:line | What it asserts | Checkpoint |
|---|---|---|
| `tests/acceptance/browser_playback_control.py:5-6` | Play and pause text | CP1 |
| `tests/frontend/toolbar-icon-buttons.cjs:8` | Play, pause, mute, sound and fullscreen constants | CP1 |
| `tests/frontend/playback-controls.cjs:3` | Play and pause constants | CP1 |
| `tests/frontend/export-button-placement.cjs:31,67,71` | The export button text and that the README contains it. Relax the README assertion to the button name | CP1 |
| `tests/frontend/filesystem-ceiling.cjs:260-261` | Header camera icon present, gear icon absent | CP1 |
| `tests/frontend/event-rendering.cjs:41-54` | `eventIconText()` and the bell fallback | CP2 |
| `tests/frontend/timeline-canvas.cjs:68` | The marker label is the event emoji | CP2 |
| `tests/frontend/modal-titlebar.cjs:38` | Cameras dialog title | CP3 |
| `tests/frontend/modal-titlebar.cjs:43` | Event Log title | CP2 |
| `tests/frontend/toast-text.cjs:42,55,56` | Toast glyph per type | CP3 |

## Left as they are

- `&times;`, `\u00d7` and `×` on close buttons: typographic, not icons.
- `—` in `cameras.html` status text and the `──────────` option separator in `events.js`.
- `tests/frontend/live-stream-names.cjs:56,71`: `\ud800` is deliberate malformed-string test data.
- `tests/frontend/export-button-placement.cjs:25`: asserts the absence of `⬇`.
- `tests/frontend/toast-text.cjs:68`: `✓` is part of a sample message.

## Not found

No emoji in CSS, in Go log or error strings, or in `scripts/ci/gui-snapshot.py`. The only Go hit is the login page.
