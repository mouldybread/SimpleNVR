# Spec: light and dark theme

Status: draft for approval. This document is the integration PR for the work. Each checkpoint below is built on its own branch cut from `ui/light-dark-theme`, opened as a PR back into `ui/light-dark-theme` and squash merged. When all checkpoints are merged and the required checks pass, `ui/light-dark-theme` is merged into `main`.

Issue: #60. Depends on #63 (vector icons), merged into `main`.

## Goal

The web interface and the login page follow the browser or system setting (`prefers-color-scheme`) by default, with a light set and a dark set of colours. An optional header button switches between System, Light and Dark and remembers the choice in the browser. Dark stays exactly as it looks today. Video tiles stay dark in both themes.

## Decisions

- Variables: every fixed colour in `web/static/style.css` and `web/static/icons.css` becomes a custom property set on `:root`. One dark set (the current values, byte for byte) and one light set.
- Dark is the base. `:root` holds the dark set. `color-scheme` is added in CP4 together with the light set, because adding it earlier would change scrollbars and form controls in dark. The light set applies in two places: inside `@media (prefers-color-scheme: light)` for `:root:not([data-theme="dark"])`, and for `:root[data-theme="light"]`. The two light blocks must be identical; a test in CP6 checks that.
- Order of work: the light set is switched on late (CP4), after every inline colour, the canvas and the login page can follow the theme. This way a half-converted light theme never reaches `main`.
- Inline colours move to variables. `style="..."` attributes in templates and `style.cssText` strings in JS may use `var(--name)`. This works in every browser we support and keeps one source of truth. The login page is the exception (see below).
- Video tiles stay dark in both themes: `.video-grid`, `.video-cell`, `.video-cell video`, `.video-label`, `.playback-video-container`, `.stream-container` and the "Select cameras" and "No Recording Available" messages inside the grid keep their current literal colours. They are listed in the inventory as KEEP.
- Timeline tooltip (`#event-tooltip`, built in `playback-canvas.js`) stays dark in both themes, like a video overlay. Its inner colours (#4CAF50, #ccc, #888) were chosen for a dark background and keep working. Decision to confirm.
- Camera colour palette (`COLORS` in `playback-state.js`, 16 colours) stays the same in both themes. These colours are labels and timeline blocks, not text colours. White text on the palette fails AA for most entries today (see the contrast file). Not changed here; reported only.
- Icons: `--icon-color` moves out of `icons.css` into the theme sets, so the cascade has one owner. `icons.css` loads after `style.css`, and a `:root { --icon-color }` left in it would override the light set. CP0 removes it.
- Header icon buttons: the inline `color: #4CAF50` on the six header buttons has no effect on the icons today, because `.icon` sets its own `color: var(--icon-color)`. The decision from #63 is settled this way: the inline colour is removed, icons use `--icon-color`, and the hover and focus rule in `icons.css` uses `--accent` instead of the literal `#4CAF50`.
- Canvas icons stay white in both themes. They are drawn on the filled event marker disc (accent colour), not on the canvas background, and white on the light accent is 6.53:1. The canvas background, ticks, labels, playhead, marker and badge read the theme.
- Canvas reads the theme with `getComputedStyle(document.documentElement)` and redraws when the theme changes (a `themechange` event fired by the switch and by a `matchMedia` listener).
- Login page: it is served before sign-in under `default-src 'none'` with the hashes of its one style sheet and its one script (the logo, `logo.css` and `logo.js`). It does not read a saved choice. It follows the system setting only (CSS in `@media (prefers-color-scheme: light)`). The CSP hash is computed from the CSS constant at start, so a longer CSS stays covered. The login page keeps its own inline CSS (no stylesheet is allowed) and uses `currentColor` for its icon. Decision to confirm: a saved Light or Dark choice does not apply to the login page.
- Light accent colours are darker than the dark ones, because #4CAF50 with white text is 2.78:1. In light, fills for buttons use darker values so white text reaches 4.5:1. Dark buttons keep their current colours (white on #4CAF50 is 2.78:1 today; not changed, because dark must look as it does now).
- No emoji or symbols. The switch button uses Lucide icons through the sprite (`sun`, `moon`, `monitor`), added in CP5. `tests/frontend/no-emoji.cjs` stays green.
- The saved choice is stored in `localStorage` under `simplenvr-theme` with the values `system`, `light`, `dark`. Reads and writes are wrapped in try/catch, like `selectedCameras`.
- A small external script `web/static/js/theme.js` loads in `<head>` before the stylesheets render, to set `data-theme` before first paint (no flash). It is a file, not inline, so it needs no CSP change.

## Inventory

The complete inventory is `docs/specs/theme-inventory.md`. It lists every hard-coded colour with file, line, surface, variable and checkpoint. It comes from a read-only PowerShell sweep of `web/`, `cmd/simplenvr/login_page.go` and `tests/frontend/` on the owner's clone of `main` (the commit is recorded in the first line of the inventory file). Surfaces were matched to lines by reading each file on `main` in order; the checkpoint that edits a file re-reads it first. The hits split into:

- CONVERT: moves to a variable.
- KEEP: stays literal (video tiles, tooltip, camera palette).
- TEST: a frontend test that asserts the old literal; updated in the same checkpoint.
- NOT A COLOUR: matches such as `#9660` in tests (a code point).

Files not yet read in full: `esphome-settings.js`, `filesystem-ceiling.js`, and the `tests/frontend` files listed under TEST. Their entries are marked UNREAD in the inventory and are checked against the file before the checkpoint that edits them.

## Design

### Variables

Names are by role. In the dark set each variable started with the value used before the theme work. The interface refresh added the `-fill` and `-text` variables and made neutral buttons the default: colour marks the main action, deleting, and status. Several roles share one dark value on purpose (for example `--bg-control`, `--bg-hover`, `--border` and `--tl-tick-minor` are all `#333`); they split in the light set. Do not merge roles in CP0.

| Variable | Dark | Light | Used for |
|---|---|---|---|
| --bg-page | #1a1a1a | #f3f4f6 | body, modal content, timeline area |
| --bg-surface | #2a2a2a | #ffffff | sections, notifications, list items, dropdown |
| --bg-panel | #1f1f1f | #e8ebef | header boxes, sidebar, export panel, sub-sections |
| --bg-control | #333 | #ffffff | inputs, selects, small buttons, camera card |
| --bg-hover | #333 | #e3e6ea | hover on list items, dropdown options |
| --bg-disabled | #444 | #d5d9de | disabled buttons |
| --border | #333 | #c9ced4 | dividers |
| --border-subtle | #444 | #b8bec6 | input and dropdown borders |
| --border-control | #555 | #7a818a | control borders that must reach 3:1 |
| --text | #fff | #14181c | main text |
| --text-1 to --text-8 | #ddd, #ccc, #bbb, #aaa, #999, #888, #777, #666 | #2a2f35 to #575f69 | secondary text, one variable per current grey |
| --accent | #4CAF50 | #256b29 | status dots, borders, focus rings |
| --accent-fill | #2e7d32 | #256b29 | the main button of an area, switches |
| --accent-fill-hover | #256b29 | #1b5e20 | hover |
| --danger | #f44336 | #bd2222 | error dots and borders, playhead |
| --danger-text | #ff8a80 | #bd2222 | red text: delete buttons, errors |
| --danger-fill | #b3261e | #bd2222 | a delete button that waits for its confirming click |
| --danger-fill-hover | #8c1d18 | #a51d1d | hover |
| --info | #2196F3 | #1565c0 | blue fills, borders |
| --warn | #ff9800 | #8f4e00 | warnings |
| --warn-text | #ffb300 | #8a5a00 | amber status text (cleanup panel) |
| --accent-ring | rgba(76,175,80,0.2) | rgba(37,107,41,0.25) | focus ring |
| --accent-shadow | rgba(76,175,80,0.3) | rgba(37,107,41,0.3) | event hover shadow |
| --info-tint | rgba(33,150,243,0.18) | rgba(21,101,192,0.15) | export range band |
| --tint-hover-strong | rgba(255,255,255,0.1) | rgba(0,0,0,0.1) | drag handle hover |
| --neutral | #666 | #596069 | secondary button |
| --neutral-hover | #555 | #434950 | hover |
| --on-fill | #fff | #fff | text on filled buttons |
| --icon-color | #fff | #14181c | all icons |
| --backdrop | rgba(0,0,0,0.65) | rgba(0,0,0,0.5) | modal backdrop |
| --tint-hover | rgba(255,255,255,0.05) | rgba(0,0,0,0.05) | hover on table rows and choices |
| --shadow | rgba(0, 0, 0, 0.3) | rgba(0,0,0,0.18) | dropdown shadows |
| --shadow-modal | rgba(0,0,0,0.5) | rgba(0,0,0,0.25) | modal shadow |
| --tl-bg | #1a1a1a | #ffffff | timeline canvas |
| --tl-tick-major | #555 | #7a818a | canvas |
| --tl-tick-minor | #333 | #d0d5db | canvas |
| --tl-label | #888 | #545c65 | canvas |
| --tl-playhead | #fff | #14181c | canvas |
| --neon-1 to --neon-4 | #22d3ee, #c06bff, #ff4fd8, #39ff9c | #0797b8, #8b3dff, #e0249f, #0ea968 | glow of the logo |
| --glow-ok, --glow-warn, --glow-error | #39e58c, #ffb300, #ff4d4d | #14914f, #a85f00, #d32f2f | notifications |
| --on-glow | #111 | #ffffff | number on the bell |

The dark `--text-1` to `--text-8` values are the greys in use: #ddd, #ccc, #bbb, #aaa, #999, #888, #777, #666. The light values are listed in `theme-contrast.md`. Final names and any merging of near-equal greys are a CP0 review point, but only after the dark set has been proven identical.

### Canvas

`renderTimeline()` gets a small helper, `timelineTheme()`, that reads `--tl-*` and `--accent`, `--danger` from the root. It falls back to the dark literals when `getComputedStyle` is not available (the test fake). The existing white icon stroke stays.

### Switch

A header button in the icon box cycles System, Light, Dark and shows the icon for the current mode. It sets `data-theme` on `<html>` (removed for System), saves the choice, and fires `themechange`. `aria-label` and `title` name the current mode and the next one.

## Checkpoints

Branch names: `ui/light-dark-theme-cp0-variables`, `-cp1-inline`, `-cp2-timeline`, `-cp3-login`, `-cp4-light`, `-cp5-switch`, `-cp6-docs-guard`. Each is cut from `ui/light-dark-theme`, opened as a PR back into it and squash merged. Merge in order and update the next branch from `ui/light-dark-theme` after each merge.

The order differs from the suggested one: the light set (CP4) comes after all inline colours, the canvas and the login page, so no checkpoint shows a half-light page.

### CP0: variables and the dark set (no visible change)

- Add the dark set at the top of `style.css` (without `color-scheme`, which would change dark), replace every CONVERT literal in `style.css` with `var(...)`, remove `:root { --icon-color }` from `icons.css`, and add the dark `--icon-color` to the set.
- Files: `web/static/style.css`, `web/static/icons.css`, `tests/frontend/icons.cjs` (line 69 asserts the old `--icon-color: #fff`; update), a new `tests/frontend/theme-variables.cjs` that checks every variable used is defined and that the dark set equals the old literals.
- Risks: a missed literal; two roles that share a dark value but later split; `rgba()` values used with `var()` need the whole colour as one variable; `!important` rules in the disabled button block.

### CP1: inline colours in templates and JS-built UI (no visible change)

- Replace inline colours with `var(...)`: `index.html` (header boxes, header buttons, cleanup results, three delete modals), `cameras.html` (empty-list notice), and JS-built UI in `events.js`, `modals.js`, `mqtt-settings.js`, `session-settings.js`, `esphome-settings.js`, `filesystem-ceiling.js`, `cameras.js` (cleanup panel colours, load failure), `playback-video-controls.js` (the grid message stays; see KEEP).
- Files: those above, plus tests that assert literals: `modal-titlebar.cjs` (line 90), `orphan-cleanup-reporting.cjs` (line 87). Header tests (`header-icon-box.cjs`, `header-transport-box.cjs`, `toolbar-icon-buttons.cjs`) are read first, since they may assert the inline strings.
- Remove the inline `color: #4CAF50` from the six header buttons (it has no effect today) and move the hover rule in `icons.css` to `--accent`.
- Risks: `cameras.js` sets `style.color` and `style.borderLeftColor` to literals and the test checks them; `var()` in `style.cssText` is not evaluated by the test fake DOM, so assertions change to the variable string; the hidden Camera Management section is `display:none` but still converted.

### CP2: timeline canvas

- `renderTimeline()` reads the theme: background, ticks, labels, playhead, event line, marker, badge. Redraw on `themechange` and on the `matchMedia` change event. White icon stroke stays.
- Files: `web/static/js/playback-canvas.js`, `tests/frontend/timeline-canvas.cjs` (lines 31 and 69 assert `#fff`; both still hold, because the test fake has no computed style and the canvas falls back to the dark literals; new asserts cover the fallback, the light values and the redraw), `web/static/style.css` (`--tl-*` already defined in CP0).
- Risks: the test fake has no `getComputedStyle`; the redraw loop; reading a variable before the stylesheet loads; the 8 px icon on a darker marker disc.

### CP3: login page

- Add a `@media (prefers-color-scheme: light)` block and `color-scheme: dark light` to `themedLoginCSS`. Dark values stay as they are.
- Files: `cmd/simplenvr/login_page.go` and `cmd/simplenvr/login_page_test.go`. The first-run setup page (`first_run_setup.go`) is built from the same CSS constant and the same CSP hash, so it follows the system setting too.
- Risks: the CSP hash changes with the CSS, which is expected because the hash is computed at start; this PR touches Go, so every CI job runs; the login icon uses `currentColor`, so it follows the text colour.

### CP4: light set and `prefers-color-scheme`

- Add the light set inside the media query for `:root:not([data-theme="dark"])` and the matching `:root[data-theme="light"]` block (the latter is unused until CP5 but keeps both blocks together). Add `color-scheme: dark` to `:root` and `color-scheme: light` to the light blocks.
- Files: `web/static/style.css`, `tests/frontend/theme-variables.cjs` (light set defines every variable the dark set defines, and every pair in `theme-contrast.md` reaches its ratio).
- Risks: the light set is first visible here; any CONVERT literal missed earlier shows as a dark patch on light; form controls and scrollbars need `color-scheme`.

### CP5: System, Light, Dark switch

- `web/static/js/theme.js` (head, before CSS), the header button, three icons (`sun`, `moon`, `monitor`) in `icons.svg` and `icons.js`, the `themechange` event.
- Files: `web/templates/index.html`, `web/static/js/theme.js`, `web/static/icons.svg`, `web/static/js/icons.js`, `web/static/icons.css` (switch icons), `tests/frontend/icons.cjs` (mapped list), a new `tests/frontend/theme-switch.cjs`, `tests/frontend/header-icon-box.cjs` (the box now holds seven buttons).
- Risks: the sprite generator script from #63 is not in the repo as far as I have seen; the three icons are added by hand with path data only; header width and the `header-*.cjs` layout tests; `localStorage` blocked in private modes.

### CP6: docs and guard test

- `tests/frontend/no-hardcoded-colours.cjs` fails on a new colour literal in `web/` and `login_page.go` outside an allowlist (the KEEP entries, the two palette definitions, the light and dark sets, the login CSS). `docs/` and README note the theme setting.
- Risks: false positives (HTML entities such as `&#9660;`, ids that look like hex); the allowlist must name file and reason.

## Verification for every checkpoint

1. Run every `tests/frontend/*.cjs` with Node in each of `TZ=UTC`, `TZ=America/Chicago` and `TZ=Asia/Hong_Kong`. Run `go test ./...` and `python3 -m unittest discover -s tests/acceptance` when Go or Python is touched (CP3).
2. Confirm `safety / Required checks - all must pass` on the PR.
3. Visual checks are done by the owner. Each PR body lists what to look at in both themes: header, timeline, camera dialog, export panel, toasts, login page, focus rings, and video tiles staying dark.
4. Contrast: every pair in the light set is in `docs/specs/theme-contrast.md`. All 95 pairs reach WCAG AA (4.5:1 for text, 3:1 for icons, borders and focus rings). The file also lists the existing dark pairs and the camera palette that do not.

Each PR body says what ran, what did not run, and what is untested. No visual result is claimed that has not been seen.

## CI behaviour

- `checkpoint-ci.yml` runs on every pull request. This spec PR changes only docs, so heavy jobs are skipped.
- CP0, CP1, CP2, CP4, CP5 and CP6 change only `web/`, `tests/frontend/` and docs, so they also skip `safety / Core` and the resource measurements. CP3 changes Go, so it runs every job except the `safety / Chrome acceptance` jobs, which are skipped on pull requests.
- Required check: `safety / Required checks - all must pass`.
- Pull requests and commits made by a workflow token do not start checks; the checkpoints are pushed by the owner's PowerShell script, so this does not apply.
- If a job fails, send the last 35 lines of its log before any change is made. Docker Hub limits are handled by `.github/scripts/ci-docker-build.sh`.

## Risks

- The inventory is a sweep of one commit. A literal added on `main` later is caught only by the CP6 guard.
- Some tests assert literal strings; each checkpoint updates them in the same PR.
- The light set is first seen in CP4, and nobody has seen it in a browser. Contrast numbers are computed, not visual.
- Canvas theme reading and the login CSS are the least certain parts.
- `var()` in `style.cssText` is not evaluated by the test fake DOM, so tests check strings, not rendered colours.
- Specificity: the light block for `[data-theme="light"]` must beat the media block for `:root:not([data-theme="dark"])`. They carry the same declarations, so order does not matter.

## Out of scope

- A light GUI snapshot picture. The snapshot workflow stays dark only.
- Light versions of the README logo or documentation screenshots.
- Changing any dark colour, including dark pairs that fail AA today.
- Changing the camera colour palette.
- A saved theme choice on the login page.
