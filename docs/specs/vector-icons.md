# Spec: replace emoji with vector icons

Status: draft. This document is the integration PR for the work. Each checkpoint below is built on its own branch cut from `ui/vector-icons` and merged back into it. When all checkpoints are merged, `ui/vector-icons` is merged into `main`.

## Goal

Replace every emoji and emoji-like symbol in the web interface with inline vector icons that are drawn in white on the dark interface. Replace emoji in the README and docs with plain button names.

## Decisions

- Icons are white. They use `currentColor`; one CSS rule sets the colour. Header icon buttons currently use `#4CAF50`; that colour moves to a hover/focus state or is dropped.
- Icons are stroke icons on a 24 by 24 grid, 2 px stroke, round caps and joins. Use the Lucide set (ISC licence). Keep the licence text in `web/static/icons/LICENSE-lucide.txt` and add a line to `LICENSE`-adjacent notices if the repo keeps a third-party notice file.
- Every icon is written as path data only (no `<circle>`, `<line>`, `<rect>` elements). Convert them to paths. This lets the same data drive both SVG and canvas `Path2D`.
- Dynamic values never enter HTML. Icons are created from fixed names, with DOM methods or fixed markup; never from event labels, camera names or any server text.
- Icon-only buttons keep their `aria-label` and `title`. Icons carry `aria-hidden="true"` and `focusable="false"`.
- The README and docs cannot rely on white icons (GitHub's light theme would hide them). Use the button name in text, for example "the Cameras button".
- The typographic close mark `&times;` on the modal close buttons stays. Everything else in the inventory below is replaced.

## Known inventory (from a read of `main` at 52f96a0)

This list is complete only for the files named. Checkpoint 0 produces the full list with the sweep command below.

| Where | Current | Icon name |
|---|---|---|
| `index.html` title | 🔴 | `circle-dot` |
| `index.html` play/pause (`#play-pause`) | ▶️ / ⏸️ | `play` / `pause` |
| `index.html` mute (`#mute-all-btn`) | 🔇 / 🔊 | `volume-x` / `volume-2` |
| `index.html` fullscreen (`#fullscreen-btn`) | ⛶ | `maximize` |
| header: events | 📋 | `clipboard-list` |
| header: export (`#download-btn`) | 📤 | `upload` |
| header: cameras | 📹 | `video` |
| header: session settings | 🔒 | `lock` |
| header: MQTT | 📡 | `radio` |
| header: ESPHome | 🏠 | `house` |
| export panel close | ✕ | `x` |
| hidden camera section heading | 📷 | `camera` |
| hidden: Go2RTC heading | 🔗 | `link` |
| hidden: add camera heading | ➕ | `plus` |
| hidden: your cameras heading | 📹 | `video` |
| hidden: cleanup result | ✓ | `check` |
| hidden: section toggle | ▼ | `chevron-down` |
| delete modals headings | ⚠️ | `triangle-alert` |
| `cameras.html` drag handle | ⋮⋮ | `grip-vertical` |
| `events.js` modal title | 📋 | `clipboard-list` |
| `events.js` Clear All Events | 🗑️ | `trash-2` |
| `events.js` Refresh | 🔄 | `refresh-cw` |
| `events.js` pagination | ⏮️ ◀️ ▶️ ⏭️ | `skip-back`, `chevron-left`, `chevron-right`, `skip-forward` |
| `events.js` event row | 📹 🕐 ⏱️ 📺 | `video`, `clock`, `timer`, `monitor-play` |
| `events.js` `eventIconText` fallback | 🔔 | `bell` |
| `playback-state.js` `EVENT_ICONS` | 👁️ 👤 🚗 ⚠️ ⏱️ 📦 🎒 🔔 ➡️ 🚨 | `eye`, `user`, `car`, `triangle-alert`, `timer`, `package`, `backpack`, `bell`, `arrow-right`, `siren` |
| `playback-seek-session.js` `setPlaybackButton` | ▶️ / ⏸️ text | `data-state` toggle (see below) |
| `playback-video-controls.js` `setMuteButton` | `\uD83D\uDD07` / `\uD83D\uDD0A` | `data-state` toggle (see below) |

Files not yet read and to be swept: `modals.js`, `cameras.js`, `camera-list-refresh.js`, `export-ui.js`, `recordings.js`, `toast.js`, `session-settings.js`, `mqtt-settings.js`, `esphome-settings.js`, `filesystem-ceiling.js`, `retention-days.js`, `playback-canvas.js`, `timeline-camera-filter.js`, `web/templates/*`, Go handlers that return user-facing strings, `scripts/ci/gui-snapshot.py`, `docs/*.md`.

### Sweep command

Emoji can also be written as JavaScript escapes, so search for both forms.

```sh
rg -nP '[\x{1F000}-\x{1FAFF}\x{2190}-\x{2BFF}\x{FE0F}\x{2713}\x{2715}\x{22EE}]' web internal cmd tests scripts docs README.md
rg -nP '\\u[dD][89a-bA-B][0-9a-fA-F]{2}|\\u[23][0-9a-fA-F]{3}' web tests
```

Adjust the Go directory names to the real layout. Commit the result as `docs/specs/vector-icons-inventory.md` in checkpoint 0.

## Design

### Files

- `web/static/icons.svg`: an SVG sprite with one `<symbol id="i-NAME" viewBox="0 0 24 24">` per icon.
- `web/static/icons.css`: `.icon { width: 1em; height: 1em; flex: none; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; vertical-align: -0.125em; color: #fff; }` plus size modifiers `.icon-lg` (24px, used in the header) and `.icon-sm`.
- `web/static/js/icons.js`: loaded first in `index.html`. Exports (as globals, matching the other scripts) `ICON_PATHS` (name to array of path `d` strings), `iconElement(name)` (builds `<svg class="icon"><use href="/static/icons.svg#i-NAME"/></svg>` with `createElementNS`, no `innerHTML`), and `iconSvgMarkup(name)` for fixed template strings only.
- The same path data lives in `ICON_PATHS` and in the sprite. A test (checkpoint 0) checks that they match.

### Toggle buttons

Play/pause and mute/unmute must not rebuild their content, because the existing tests forbid `innerHTML` there and their fake DOM only has `setAttribute`. Put both icons in the markup and select with an attribute:

```html
<button id="play-pause" data-state="paused" ...>
  <svg class="icon icon-state-paused" ...><use href="/static/icons.svg#i-play"/></svg>
  <svg class="icon icon-state-playing" ...><use href="/static/icons.svg#i-pause"/></svg>
</button>
```

```css
#play-pause[data-state="paused"] .icon-state-playing,
#play-pause[data-state="playing"] .icon-state-paused { display: none; }
```

The same pattern is used for `#mute-all-btn` with `data-state="muted" | "sound"`. `setPlaybackButton()` and `setMuteButton()` call `setAttribute('data-state', ...)` next to the existing `aria-label` and `title` updates.

### Timeline canvas

Event-type icons on the timeline are drawn with `new Path2D(d)` from `ICON_PATHS`, scaled to the marker size, stroked with the same white (or a contrasting colour where the marker background needs it). Read `playback-canvas.js` first to find how markers are drawn today. If they are drawn with `fillText`, replace that call. Tooltips and the events list use `iconElement()`.

### Event labels

`EVENT_ICONS` changes from label to emoji into label to icon name. `eventIconText()` becomes `eventIconName()` and returns `bell` for unknown labels. MQTT labels are free text and must only ever select from the fixed names.

## Checkpoints

Branch names: `ui/vector-icons-cp0-foundation`, `-cp1-header`, `-cp2-events`, `-cp3-timeline`, `-cp4-dialogs`, `-cp5-docs`. Each is cut from `ui/vector-icons` and opened as a PR back into `ui/vector-icons`. Merge them in order. Rebase later branches on `ui/vector-icons` after each merge.

### CP0: foundation (no visible change)

- Add the sprite, CSS, `icons.js`, the Lucide licence file and the link and script tags in `index.html` (script first).
- Add `tests/frontend/icons.cjs`: every icon name used in the mapping table exists in the sprite and in `ICON_PATHS`; path data is identical; each icon is a single `<path>`-only symbol; `iconElement` makes no `innerHTML` calls.
- Add the inventory file from the sweep command.
- Done when: the frontend suite and Go tests pass, and the page looks the same.

### CP1: header and transport controls

- Replace the emoji in the title, transport box, header icon box and export panel close button. Header icon buttons switch to white `icon-lg` icons; keep `title` and `aria-label` on each.
- Implement the `data-state` toggle for play/pause and mute; update `setPlaybackButton()`, `setMuteButton()` and the reset in `updateVideoGrid()`.
- Update tests: `toolbar-icon-buttons.cjs` (replace the `PLAY`, `PAUSE`, `MUTED`, `SOUND`, `FULL` constants and `textContent` assertions with `data-state` and icon-name assertions; keep the icon-only, order, id, class, aria and onclick checks; keep the no-`innerHTML` check), `header-icon-box.cjs`, `header-transport-box.cjs`, `header-alignment.cjs`, `header-spacing.cjs`, `header-narrow-layout.cjs`, `export-button-placement.cjs`, `download-entrypoints.cjs`, `playback-controls.cjs`.
- Done when: those tests pass, and a manual check shows all header icons are white and visible on `#1f1f1f`.

### CP2: event log

- Convert `EVENT_ICONS` and `eventIconText` to icon names. Rebuild the events modal (title, buttons, pagination, rows) with `iconElement()` and fixed markup; keep every dynamic value as a text node.
- Update tests: `event-rendering.cjs`, `event-clear-confirmation.cjs`, `event-navigation.cjs`, `modal-titlebar.cjs`.
- Done when: the events modal looks the same apart from the icons, and the tests pass. An unknown MQTT label still shows the bell icon.

### CP3: timeline canvas and tooltip

- Draw event markers and the tooltip icon from `ICON_PATHS` with `Path2D`.
- Update tests: `event-timeline.cjs`, `event-tooltip-position.cjs`, `timeline-canvas.cjs`, `timeline-geometry.cjs` if affected. Give the canvas test fake a `Path2D` stub if needed.
- Done when: markers render at all supported zoom levels and the tests pass.

### CP4: dialogs, toasts and templates

- Replace emoji and symbols in `modals.js`, `session-settings.js`, `mqtt-settings.js`, `esphome-settings.js`, `filesystem-ceiling.js`, `retention-days.js`, `toast.js`, `cameras.js`, `camera-list-refresh.js`, `recordings.js`, `export-ui.js`, `web/templates/cameras.html` (drag handle) and the hidden camera management section in `index.html` (headings, `▼`, `✓`, `⚠️`).
- Update the matching tests: `session-expiry.cjs`, `mqtt-settings.cjs`, `esphome-settings.cjs`, `filesystem-ceiling.cjs`, `retention-days.cjs`, `toast-text.cjs`, `camera-list-refresh.cjs`, `camera-removal-confirmation.cjs`, `recording-deletion-confirmation.cjs`, `orphan-cleanup-reporting.cjs`, `persistence-responses.cjs`, `live-stream-names.cjs`, `export-*.cjs`, plus Go template tests that match drag-handle text.
- Toasts keep plain text; an icon is added by class and never changes the message text asserted by `toast-text.cjs`.
- Done when: the sweep command finds no emoji under `web/`.

### CP5: docs, guard and snapshot

- README and `docs/*.md`: replace emoji with button names (for example "the Cameras button"). Check `scripts/ci/gui-snapshot.py` for selectors that depend on emoji or text.
- Add `tests/frontend/no-emoji.cjs`: scan `web/` and fail on any emoji or symbol in the sweep pattern (allow `&times;`).
- Re-run the GUI snapshot workflow so `docs/images/web-interface.png` shows the new icons.
- Done when: the guard test passes and the README has no emoji.

## Verification for every checkpoint

1. Run the same commands CI runs: every `tests/frontend/*.cjs` with Node, and `go test ./...`.
2. Confirm the required checks pass on the PR.
3. Open the interface in a browser. Check that icons are white, aligned and sized with the text, and that keyboard focus and screen-reader names are unchanged.

## Risks

- The frontend tests assert exact emoji text in places; each checkpoint must update them in the same PR.
- Canvas drawing and tooltips are the least certain part; read `playback-canvas.js` before CP3.
- Server-side strings, if any contain emoji, need the same treatment; the sweep covers Go sources.
- Reload and caching: add a version query to `icons.svg` and `icons.css` if the server sets long cache headers.

## Out of scope

- A light theme (issue #60). White icons assume the dark interface. When a light theme lands, the icon colour moves to a CSS variable.
