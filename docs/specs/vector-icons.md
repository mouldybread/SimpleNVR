# Spec: replace emoji with vector icons

Status: draft. This document is the integration PR for the work. Each checkpoint below is built on its own branch cut from `ui/vector-icons`, opened as a PR back into `ui/vector-icons` and squash merged. When all checkpoints are merged, `ui/vector-icons` is merged into `main`.

## Goal

Replace every emoji and emoji-like symbol in the web interface with inline vector icons. Icons in the page follow the theme. Icons drawn on the timeline canvas are white. Replace emoji in the README and docs with plain button names.

## Decisions

- Colour: `.icon` uses `stroke: currentColor` and `color: var(--icon-color)`. `:root` sets `--icon-color: #fff` for the current dark interface. When a light theme lands (#60) it overrides the variable and every icon in the page follows. Header icon buttons currently use `#4CAF50`; that colour moves to a hover and focus state or is dropped.
- Canvas icons are always white. Canvas drawing cannot read CSS variables, and the timeline background is dark.
- Icons are stroke icons on a 24 by 24 grid with a 2 px stroke and round caps and joins. Source: Lucide 1.93.0, pinned in the first line of `icons.svg` and `icons.js`.
- Licence: Lucide is ISC. Its LICENSE file also carries an MIT notice (Cole Bemis) for the icons derived from Feather, and several of ours are among them. Both licences require the notice to stay with copies of the icons. The whole file is kept unchanged in `web/static/icons/LICENSE-lucide.txt`, and the first line of `icons.svg` and `icons.js` points to it. CP0 checks whether the Go binary embeds `web/`, so the file ships with it.
- Every icon is path data only. The generator converts `circle`, `ellipse`, `line`, `polyline`, `polygon` and `rect` into paths, so the same data drives SVG and canvas `Path2D`.
- Dynamic values never enter HTML. Icons are created from fixed names, with DOM methods or fixed markup; never from event labels, camera names or any server text.
- Icon-only buttons keep their `aria-label` and `title`. Icons carry `aria-hidden="true"` and `focusable="false"`.
- The README and docs cannot rely on coloured icons. Use the button name in text, for example "the Cameras button".
- The typographic close mark (`&times;` or the multiplication sign) on close buttons and toasts stays, as do the em dash in `cameras.html` and the separator line in the events filter.
- The login page (`cmd/simplenvr/login_page.go`) is served before sign-in, so it uses inline `<svg>` markup with the `circle-dot` paths instead of the sprite.
- `web/static/app.js` is not loaded by any template, script or Go file, and no commit in `web`, `cmd` or the Dockerfile ever referenced it by that path. It expects elements that `index.html` does not have and redefines functions that exist elsewhere. CP3 deletes it.

## Inventory

The complete inventory is `docs/specs/vector-icons-inventory.md`. It lists every hit with file, line, glyph, meaning, surface, Lucide name and the checkpoint that changes it. It comes from a sweep of `ui/vector-icons` at 3504bab: 108 hits in 25 files, including this spec. The sweep found no emoji in CSS, in Go log or error strings, or in `scripts/ci/gui-snapshot.py`. Its pattern misses U+22EE, so the drag handle in `cameras.html` was added by hand.

CP4 adds a guard test that scans `web/` and the Go login page for the same characters.

## Design

### Files

- `web/static/icons.svg`: an SVG sprite with one `<symbol id="i-NAME" viewBox="0 0 24 24">` per icon, path elements only.
- `web/static/icons.css`: `--icon-color`, `.icon` (1em square, no fill, `currentColor` stroke, 2 px, round caps and joins, `color: var(--icon-color)`), `.icon-lg` (24 px, header) and `.icon-sm`.
- `web/static/js/icons.js`: loaded before every other script in `index.html`. Defines the globals `ICON_PATHS` (name to array of path `d` strings), `iconKnown(name)`, `iconElement(name, extraClass)` (builds `<svg class="icon"><use href="/static/icons.svg#i-NAME"/></svg>` with `createElementNS`, no `innerHTML`) and `iconSvgMarkup(name, extraClass)` for fixed template strings only. Unknown names throw.
- `web/static/icons/LICENSE-lucide.txt`: the Lucide licence, unchanged.
- `tests/frontend/icons.cjs`: checks that the sprite and `ICON_PATHS` match, that every mapped name exists, that symbols hold path elements only, that `icons.js` uses no `innerHTML`, that the licence has both notices, and that `index.html` links the CSS and loads `icons.js` first.

The sprite and `icons.js` were generated from Lucide 1.93.0 by a PowerShell script that downloads the icons, converts shapes to paths and writes both files. To add an icon later, add its name to that list, regenerate and update the mapped list in `icons.cjs`.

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

The same pattern is used for `#mute-all-btn` with `data-state="muted" | "sound"`. `setPlaybackButton()` and `setMuteButton()` call `setAttribute('data-state', ...)` next to the existing `aria-label` and `title` updates. The Python acceptance test that checks the play and pause text changes with them.

### Timeline canvas

The marker is a 6 px radius circle, so its icon is about 8 px. Draw it with `ctx.save()`, `ctx.translate()` and `ctx.scale(size / 24, size / 24)`, then `ctx.stroke(new Path2D(d))` for each path. Set `lineWidth` in icon units, about 1.5 divided by the scale, so strokes stay near 1.5 px instead of vanishing. Stroke white. Tooltip icons are DOM and use `iconElement()`. The canvas test fake needs a `Path2D` stub.

### Event labels

`EVENT_ICONS` changes from label to emoji into label to icon name. `eventIconText()` becomes `eventIconName()` and returns `bell` for unknown labels. MQTT labels are free text and must only ever select from the fixed names. Rows and tooltips build an icon element and keep every dynamic value in a text node.

## Checkpoints

Branch names: `ui/vector-icons-cp0-foundation`, `-cp1-header`, `-cp2-events-timeline`, `-cp3-dialogs`, `-cp4-docs`. Each is cut from `ui/vector-icons`, opened as a PR back into `ui/vector-icons` and squash merged. Merge them in order and update the next branch from `ui/vector-icons` after each merge.

### CP0: foundation (no visible change)

- Sprite, CSS, `icons.js`, the Lucide licence, the link and script tags in `index.html`, `tests/frontend/icons.cjs`, the inventory file and this spec.
- Files: `web/static/icons.svg`, `web/static/icons.css`, `web/static/js/icons.js`, `web/static/icons/LICENSE-lucide.txt`, `web/templates/index.html`, `tests/frontend/icons.cjs`, `docs/specs/`.
- Risks: shapes converted to paths by hand-written code (the parity test and a visual check cover it); Lucide names that change between versions; browser caching of the new files.

### CP1: header, transport and login

- Title, transport box, header icon box, export panel close, and the `data-state` toggles for play/pause and mute, including the reset in `updateVideoGrid()`. The login page gets inline SVG.
- Files: `index.html` (lines 15 to 42), `playback-seek-session.js`, `playback-video-controls.js`, `cmd/simplenvr/login_page.go` and its Go test, `tests/acceptance/browser_playback_control.py`, and the tests `toolbar-icon-buttons.cjs`, `header-icon-box.cjs`, `header-transport-box.cjs`, `header-alignment.cjs`, `header-spacing.cjs`, `header-narrow-layout.cjs`, `export-button-placement.cjs`, `download-entrypoints.cjs`, `playback-controls.cjs` and `filesystem-ceiling.cjs` (lines 260 and 261).
- `export-button-placement.cjs` asserts that the README contains the export emoji. Change it to check for the "Export range" wording so CP4 can remove the emoji.
- Risks: the acceptance test runs in the required browser checks; the login page may be served before static files are available.

### CP2: events log and timeline

- Events modal (title, buttons, pagination, rows), the event-type icon map, the timeline marker and the tooltip. Remove `eventIconText()` and the emoji map.
- Files: `events.js`, `playback-state.js`, `playback-canvas.js`, and the tests `event-rendering.cjs`, `event-clear-confirmation.cjs`, `event-navigation.cjs`, `event-timeline.cjs`, `event-tooltip-position.cjs`, `timeline-canvas.cjs`, `timeline-geometry.cjs` if affected, and the Event Log line of `modal-titlebar.cjs`.
- Risks: the 8 px marker icon; the `Path2D` stub in the canvas test; the events modal is built from a template string, so only fixed markup may go in it.

### CP3: dialogs, toasts and templates

- Cameras dialog, hidden camera section, delete dialogs, toast icons, the camera dropdown caret, the drag handle in `cameras.html`, and deletion of `app.js`.
- Files: `modals.js`, `index.html` (lines 55 to 99), `toast.js`, `playback-camera-date.js`, `web/templates/cameras.html`, `web/static/app.js` (delete), the tests `toast-text.cjs`, `modal-titlebar.cjs` (Cameras line), `session-expiry.cjs`, `mqtt-settings.cjs`, `esphome-settings.cjs`, `filesystem-ceiling.cjs`, `retention-days.cjs`, `camera-list-refresh.cjs`, `camera-removal-confirmation.cjs`, `recording-deletion-confirmation.cjs`, `orphan-cleanup-reporting.cjs`, `persistence-responses.cjs`, `live-stream-names.cjs` and `export-*.cjs` where they match, plus the Go template tests for the drag handle.
- Toasts keep plain message text; the icon is added beside it and never changes the text that `toast-text.cjs` asserts.
- Risks: `cameras.html` is a server-rendered fragment that the browser inserts with `innerHTML`, so it takes fixed SVG markup; the dropdown caret is an HTML entity inside a template string.

### CP4: docs, guard and snapshot

- README (5 places), `docs/ESPHOME.md` (2) and `docs/MQTT_EVENTS.md` (1) use button names. Add `tests/frontend/no-emoji.cjs`, which scans `web/` and `cmd/simplenvr/login_page.go` and fails on any emoji or symbol in the sweep pattern. Re-run the GUI snapshot workflow so `docs/images/web-interface.png` shows the new icons.
- Risks: false positives in the guard (the multiplication sign, `&times;`, the em dash, the box-drawing separator); the snapshot workflow has not been read yet.

## Verification for every checkpoint

1. Run every `tests/frontend/*.cjs` with Node in each of the three time zones: `TZ=UTC`, `TZ=America/Chicago` and `TZ=Asia/Hong_Kong`. Run `go test ./...` and `python3 -m unittest discover -s tests/acceptance`.
2. Confirm the required checks pass on the PR.
3. Open the interface in a browser. Check that icons are aligned and sized with the text, that colours are right in the dark theme, and that keyboard focus and screen-reader names are unchanged.

Each PR body says which of these ran and which did not. Work that has not run is marked untested.

## CI behaviour

- `checkpoint-ci.yml` runs on every pull request, whatever its base branch, so each checkpoint PR runs the required checks.
- A PR that changes only `docs/`, `*.md` or `LICENSE` skips every heavy job. A PR that changes only those and files under `web/` or `tests/frontend/` also skips `safety / Core` and the resource measurements; the prepared Go, prepared browser and pruning jobs still run. CP2 is expected to qualify. A checkpoint that touches Go files, as CP1 did, runs everything. On pull requests the `safety / Chrome acceptance` jobs are skipped, because `prepared_browser` runs the same script.
- The workflow was changed in #66 to do this. The required check names did not change.

## Risks

- The frontend tests assert exact emoji text in places; each checkpoint updates them in the same PR.
- Canvas drawing and tooltips are the least certain part.
- The acceptance and browser checks only run in CI.
- Reload and caching: add a version query to `icons.svg` and `icons.css` if the server sets long cache headers.

## Out of scope

- The light theme itself (issue #60). The `--icon-color` variable is the only hook this work adds for it.
