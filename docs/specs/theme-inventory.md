# Theme inventory (issue #60)

Source: read-only sweep of `web/`, `cmd/simplenvr/login_page.go` and `tests/frontend/` on the owner's clone of `main`. Commit: main at 5a9d41b (the clone was pulled to this commit before the sweep).

Action: CONVERT = becomes a variable. KEEP = stays literal on purpose. TEST = frontend test asserts the old literal. UNREAD = file not read in full yet; surface is a guess from the sweep and must be checked before its checkpoint. Line numbers come from the sweep and are rechecked against the file before every edit.

## web/static/style.css (CP0)

| Line | Value | Surface | Action |
|---|---|---|---|
| 11, 12 | #1a1a1a, #fff | body background and text | CONVERT (--bg-page, --text) |
| 37 | #ffffff | h1 | CONVERT (--text) |
| 40 | #2a2a2a | .section | CONVERT (--bg-surface) |
| 69 | rgba white 5% | .section-header:hover | CONVERT (--tint-hover) |
| 79 | #4CAF50 | .toggle-icon | CONVERT (--accent) |
| 108 | #1f1f1f | .config-subsection | CONVERT (--bg-panel) |
| 121 | #4CAF50 | .config-subsection h3 | CONVERT (--accent) |
| 124 | #444 | input, button, select border | CONVERT (--border-subtle) |
| 126 | #333, #fff | input, select | CONVERT (--bg-control, --text) |
| 132, 134 | #4CAF50, white, #45a049 | button and hover | CONVERT (--accent, --on-fill, --accent-hover) |
| 136 | #333 | .camera-card | CONVERT (--bg-control) |
| 138 | #4CAF50 | .camera-name | CONVERT (--accent) |
| 140 | #ccc | .camera-info | CONVERT (--text-2) |
| 142 | #f44336 | .recording | CONVERT (--danger) |
| 144, 146, 148 | #f44336, #da190b, #da190b | .btn-danger, hover, .confirm | CONVERT (--danger, --danger-hover) |
| 150, 152 | #2196F3, #0b7dda | .btn-view | CONVERT (--info, --info-hover) |
| 154, 156, 158 | #ff6b00, #e65100, #e65100 | .btn-remove-all | CONVERT (--orange, --orange-hover) |
| 160, 162 | #9C27B0, #7B1FA2 | .btn-set-all-retention | CONVERT (--purple, --purple-hover) |
| 168 | #2a2a2a | .retention-control | CONVERT (--bg-surface) |
| 208 | rgba black 90% | .modal backdrop | CONVERT (--backdrop) |
| 221, 224 | #1a1a1a, rgba shadow | .modal-content | CONVERT (--bg-page, --shadow) |
| 233 | #333 | .modal-header border | CONVERT (--border) |
| 237 | #4CAF50 | .modal-title | CONVERT (--accent) |
| 243, 244, 253 | #f44336, white, #da190b | .close-btn and hover | CONVERT (--danger, --on-fill, --danger-hover) |
| 258 | #000 | .stream-container | KEEP (video) |
| 272, 278 | #f44336, #4CAF50 | .stream-error, .stream-loading (on #000) | KEEP (on video surface) |
| 300 | #333 | .modal-footer border | CONVERT (--border) |
| 304, 308 | #666, #555 | .btn-secondary and hover | CONVERT (--neutral, --neutral-hover) |
| 320 | #1f1f1f | .playback-sidebar | CONVERT (--bg-panel) |
| 330 | #4CAF50 | .playback-sidebar h3 | CONVERT (--accent) |
| 345, 355, 359, 360 | #2a2a2a, #333, #333, #4CAF50 | .recording-item, hover, active | CONVERT (--bg-surface, --bg-hover, --accent) |
| 365, 371, 376 | #4CAF50, #999, #777 | .recording-time, -date, -size | CONVERT (--accent, --text-5, --text-7) |
| 384 | #1f1f1f | .playback-player | CONVERT (--bg-panel) |
| 390, 395 | #2196F3, #0b7dda | .btn-fullscreen | CONVERT (--info, --info-hover) |
| 400 | #000 | .playback-video-container | KEEP (video) |
| 414 | #666 | .placeholder-text (on #000) | KEEP (on video surface) |
| 428 | #1a1a1a | .playback-container.fullscreen | CONVERT (--bg-page) |
| 447 | #1f1f1f | .timeline-controls | CONVERT (--bg-panel) |
| 463 | #ccc | .control-group label | CONVERT (--text-2) |
| 470, 471, 472 | #333, #555, #fff | .btn-small | CONVERT (--bg-control, --border-control, --text) |
| 481, 482 | #444, #4CAF50 | .btn-small:hover | CONVERT (--bg-disabled, --accent) |
| 486, 487 | #4CAF50 | .btn-small:active | CONVERT (--accent) |
| 494 | #000 | .video-grid | KEEP (video) |
| 506 | #1a1a1a | .video-cell | KEEP (video) |
| 518 | #000 | .video-cell video | KEEP (video) |
| 525, 526, 532 | rgba black 80%, #fff, #4CAF50 | .video-label | KEEP (video) |
| 537, 541 | #1a1a1a, #333 | .timeline-container | CONVERT (--tl-bg, --border) |
| 550 | #1a1a1a | #timeline-canvas | CONVERT (--tl-bg) |
| 554 | #1f1f1f | .camera-selector | CONVERT (--bg-panel) |
| 564 | #ccc | .camera-selector h3 | CONVERT (--text-2) |
| 578, 582 | #ddd, #2a2a2a | .camera-checkbox | CONVERT (--text-1, --bg-surface) |
| 589, 590 | #333, #444 | .camera-checkbox:hover | CONVERT (--bg-hover, --border-subtle) |
| 602, 603, 604 | #333, #555, #fff | #timeline-date-picker, #speed-control | CONVERT (--bg-control, --border-control, --text) |
| 613, 619, 620 | #4CAF50, #4CAF50, rgba green 20% | hover and focus ring | CONVERT (--accent, --accent-ring) |
| 632, 636 | #1f1f1f, #4CAF50 | #delete-code | CONVERT (--bg-panel, --accent) |
| 645, 646, 647 | #333, #555, #fff | #delete-code-input | CONVERT (--bg-control, --border-control, --text) |
| 654, 655 | #4CAF50, rgba green 20% | #delete-code-input:focus | CONVERT (--accent, --accent-ring) |
| 663 | #f44336 | #delete-recordings-modal h2 | CONVERT (--danger) |
| 680, 686 | #666, #da190b | .btn:disabled, .btn.confirm | CONVERT (--neutral, --danger-hover) |
| 702, 705 | #3a3a3a, #4CAF50 | .camera-box | CONVERT (--bg-box, --accent) |
| 722 | rgba white 10% | .drag-handle:hover | CONVERT (--tint-hover-strong) |
| 731 | #4CAF50 | .camera-box.drag-over | CONVERT (--accent) |
| 749 | #4CAF50 | .camera-title | CONVERT (--accent) |
| 763, 780 | #ccc | .camera-rtsp, .recording-mode | CONVERT (--text-2) |
| 768, 784 | #4CAF50 | .status-recording, .recording-mode span | CONVERT (--accent) |
| 773 | #999 | .status-idle | CONVERT (--text-5) |
| 791 | #2a2a2a | .camera-retention | CONVERT (--bg-surface) |
| 825, 826, 833 | #4CAF50, white, #45a049 | .btn-update and hover | CONVERT (--accent, --on-fill, --accent-hover) |
| 853, 857 | #4CAF50, #45a049 | .btn-start | CONVERT (--accent, --accent-hover) |
| 861, 865, 877, 881 | #f44336, #da190b | .btn-stop, .btn-remove | CONVERT (--danger, --danger-hover) |
| 869, 873 | #9C27B0, #7B1FA2 | .btn-mode | CONVERT (--purple, --purple-hover) |
| 885, 886, 890 | #ff9800, white, #f57c00 | .btn-warning | CONVERT (--warn, --on-fill, --warn-hover) |
| 999, 1000, 1002 | #2a2a2a, #444, #fff | .dropdown-toggle | CONVERT (--bg-surface, --border-subtle, --text) |
| 1012, 1013 | #333, #555 | .dropdown-toggle:hover | CONVERT (--bg-hover, --border-control) |
| 1032, 1033, 1035 | #2a2a2a, #444, rgba shadow | .dropdown-menu | CONVERT (--bg-surface, --border-subtle, --shadow) |
| 1053 | #333 | .dropdown-option:hover | CONVERT (--bg-hover) |
| 1074 | rgba green 30% | .event-item:hover shadow | CONVERT (--accent-shadow) |
| 1078, 1079, 1080 | #333, #555, #fff | #events-filter-camera | CONVERT (--bg-control, --border-control, --text) |
| 1087 | #4CAF50 | #events-filter-camera:hover | CONVERT (--accent) |
| 1095, 1096 | #444, #666 | button:disabled | CONVERT (--bg-disabled, --text-8) |
| 1101 | #444 | button:disabled:hover | CONVERT (--bg-disabled) |
| 1112 | #ccc | .camera-disk-usage | CONVERT (--text-2) |
| 1132, 1133, 1136, 1137 | #2a2a2a, #fff, #4CAF50, rgba shadow | .toast | CONVERT (--bg-surface, --text, --accent, --shadow) |
| 1155, 1159, 1163, 1167 | #f44336, #4CAF50, #ff9800, #2196F3 | .toast.error, success, warning, info | CONVERT (--danger, --accent, --warn, --info) |
| 1184, 1190 | #999, #fff | .toast-close and hover | CONVERT (--text-5, --text) |
| 1216, 1217, 1218, 1232 | rgba blue 18%, #2196F3 | .timeline-range-band and handle | CONVERT (--info, --info-tint) |
| 1246, 1250 | #fff | handle grip, focus outline | CONVERT (--on-fill for grip on blue; --text for focus outline) |
| 1255 | #555 | .timeline-range-handle:disabled | CONVERT (--neutral-hover) |
| 1265, 1266 | #1f1f1f, #333 | .export-panel | CONVERT (--bg-panel, --border) |
| 1295 | #bbb | .export-guidance | CONVERT (--text-3) |
| 1327 | #4CAF50 | .export-mode-toggle border | CONVERT (--accent) |
| 1335, 1336 | #2a2a2a, #ddd | .export-mode-option | CONVERT (--bg-surface, --text-1) |
| 1341, 1342 | #4CAF50, #fff | .export-mode-option pressed | CONVERT (--accent, --on-fill) |
| 1358, 1359 | #2a2a2a, #888 | .export-job, left border | CONVERT (--bg-surface, --text-6) |
| 1373 | #ccc | .export-job p | CONVERT (--text-2) |
| 1384, 1391, 1397, 1405 | #4CAF50, #2196F3, #f44336, #666 | export job state borders | CONVERT (--accent, --info, --danger, --neutral) |

Extra variables needed by the table above: --accent-ring (rgba green 20%), --accent-shadow (rgba green 30%), --info-tint (rgba blue 18%), --tint-hover-strong (white 10%). They are added to the set in CP0.

## web/static/icons.css (CP0, CP1)

| Line | Value | Surface | Action |
|---|---|---|---|
| 2 | #1f1f1f | comment text only | CONVERT (reword the comment) |
| 3 | #fff | `:root { --icon-color }` | CONVERT (moves into the theme sets) |
| 10 | #4CAF50 | header button hover and focus icon colour | CONVERT (--accent) |

## web/templates/index.html (CP1)

| Line | Value | Surface | Action |
|---|---|---|---|
| 27 | #1f1f1f | .header-transport-box inline background | CONVERT (--bg-panel) |
| 32 | #1f1f1f | .header-icon-box inline background | CONVERT (--bg-panel) |
| 33-38 | #4CAF50 | inline colour on the six header icon buttons (no visible effect on icons) | CONVERT (remove) |
| 80 | #1f1f1f, #4CAF50 | #cleanup-results background and border | CONVERT (--bg-panel, --accent) |
| 81 | #4CAF50, #ccc | cleanup heading, text | CONVERT (--accent, --text-2) |
| 92, 93 | #f44336, #4CAF50 | delete recordings: warning, code | CONVERT (--danger, --accent) |
| 101, 102 | #f44336, #4CAF50 | delete cameras: warning, code | CONVERT (--danger, --accent) |
| 110, 111 | #f44336, #4CAF50 | clear events: warning, code | CONVERT (--danger, --accent) |

## web/templates/cameras.html (CP1)

| Line | Value | Surface | Action |
|---|---|---|---|
| 39 | #999 | empty camera list notice | CONVERT (--text-5) |

## web/static/js (CP1 unless noted)

| File | Lines | Value | Surface | Action |
|---|---|---|---|---|
| cameras.js | 47 | #f44336 | camera list load failure | CONVERT (--danger) |
| cameras.js | 496, 497 | #4CAF50, #ffb300, #f44336 | cleanup result heading and left border | CONVERT (--accent, --warn-text, --danger); TEST orphan-cleanup-reporting.cjs:87 |
| modals.js | 331-333 | #1f1f1f, #4CAF50, #ccc | #modal-cleanup-results | CONVERT (--bg-panel, --accent, --text-2) |
| events.js | 33 | #333 | events toolbar border-bottom | CONVERT (--border) |
| events.js | 34-37 | #333, #555, #fff | four filter controls | CONVERT (--bg-control, --border-control, --text) |
| events.js | 45 | #1a1a1a | #events-info bar | CONVERT (--bg-page) |
| events.js | 46, 48, 51 | #888 | counts, loading text, page indicator | CONVERT (--text-6) |
| events.js | 49 | #333 | pagination border-top | CONVERT (--border) |
| events.js | 77 | #f44336 | load failure | CONVERT (--danger) |
| events.js | 203 | #888 | "No events to display" | CONVERT (--text-6) |
| events.js | 210 | #2a2a2a, #4CAF50 | event item background and left border | CONVERT (--bg-surface, --accent) |
| events.js | 215 | #4CAF50 | event label | CONVERT (--accent) |
| events.js | 216 | #1a1a1a, #666 | event id badge | CONVERT (--bg-page, --text-8) |
| events.js | 218 | #ccc | camera line | CONVERT (--text-2) |
| events.js | 220, 221 | #888 | time and duration lines | CONVERT (--text-6) |
| mqtt-settings.js | 33 | #4CAF50 | checkbox accent-color | CONVERT (--accent) |
| mqtt-settings.js | 41, 121, 125, 142, 145 | #ccc | labels, notes, status | CONVERT (--text-2) |
| mqtt-settings.js | 124, 141 | #888 | hint lines | CONVERT (--text-6) |
| mqtt-settings.js | 130 | #aaa | password state line | CONVERT (--text-4) |
| mqtt-settings.js | 150 | #333 | footer border-top | CONVERT (--border) |
| mqtt-settings.js | 157 | #555 | refresh button border | CONVERT (--border-control) |
| session-settings.js | 48, 51 | #ccc | intro text, status line | CONVERT (--text-2) |
| esphome-settings.js | 45, 53, 54, 135, 139, 146, 154-156, 164, 169 | #555, #aaa, #ddd, #ccc, #4CAF50, #888, #1f1f1f, #333 | ESPHome settings modal; line 156 is the encryption key box | UNREAD: CONVERT, mapped after reading |
| filesystem-ceiling.js | 139 | #ccc | filesystem ceiling text | UNREAD: CONVERT (--text-2) |
| playback-video-controls.js | 39 | #888 | "Select cameras to begin playback" inside the dark grid | KEEP |
| playback-video-controls.js | 44, 45, 46 | #1a1a1a, #888, #888 | .video-cell background, label fallback colour, "No Recording" message | KEEP |
| playback-camera-date.js | 33 | #fff | white text on a camera-colour label in the dropdown | KEEP (the label background is a palette colour) |
| playback-state.js | 15 | 16 palette colours | camera colour palette | KEEP |

## web/static/js/playback-canvas.js (CP2)

| Line | Value | Surface | Action |
|---|---|---|---|
| 37 | #fff | canvas icon stroke on the marker disc | KEEP (decision: canvas icons stay white) |
| 44 | #1a1a1a | canvas background | CONVERT (--tl-bg) |
| 52 | #333, #555 | minor and major ticks | CONVERT (--tl-tick-minor, --tl-tick-major) |
| 55 | #888 | tick labels | CONVERT (--tl-label) |
| 62 | rgba green 30% | event line | CONVERT (--accent at 30%) |
| 63 | #4CAF50 | event marker disc | CONVERT (--accent) |
| 66, 67 | #f44336, #fff | count badge and its text | CONVERT (--danger); text stays white |
| 74 | #888 | fallback segment colour when a camera has no palette entry | KEEP |
| 78 | #fff | playhead | CONVERT (--tl-playhead) |
| 111, 112 | #4CAF50, #ccc | tooltip heading and details | KEEP (tooltip stays dark) |
| 148 | #fff, rgba black 90% | tooltip text and background | KEEP |
| 153, 158 | #888 | tooltip hint and "+N more" lines | KEEP |
| 155, 157 | #4CAF50, #ccc | tooltip group heading, "+N more" | KEEP |

## cmd/simplenvr/login_page.go (CP3)

| Line | Value | Surface | Action |
|---|---|---|---|
| 12 | color-scheme: dark | html | CONVERT (`dark light`, light set in the media query) |
| 13 | #1a1a1a, #fff | body | CONVERT in the light block only; dark stays |
| 17 | #2a2a2a, #444, rgba shadow | .login-card | same |
| 19 | #ccc | label | same |
| 20 | #333, #555, #fff | input | same |
| 21, 22 | #4CAF50, #fff, #45a049 | button and hover | same |
| 23 | #4CAF50 | focus outline | same |

The login page keeps literal colours inside its own CSS constant (CSP: no stylesheet, no script). The CP6 guard allowlists this file with that reason.

## tests/frontend

| File | Line | Value | Action |
|---|---|---|---|
| icons.cjs | 69 | #fff | TEST: asserts the `--icon-color` value; update in CP0 (UNREAD) |
| modal-titlebar.cjs | 90 | #4CAF50 | TEST: update in CP1 (UNREAD) |
| orphan-cleanup-reporting.cjs | 87 | #4CAF50 | TEST: update in CP1 (UNREAD) |
| timeline-canvas.cjs | 31, 69 | #fff | TEST: canvas fake; update in CP2 (UNREAD) |
| dialog-icons.cjs | 39 | #9660 | NOT A COLOUR (a code point) |
| no-emoji.cjs | 54, 58 | #9660, #215 | NOT A COLOUR (code points) |
