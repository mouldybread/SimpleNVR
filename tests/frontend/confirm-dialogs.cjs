'use strict';
// #60: Delete All Recordings, Delete All Cameras and Clear All Events are one dialog with three texts.
// Same box, same hazard icon, white title, red warning, white centred body, white outline on the code box, a Confirm button.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');
const read = (...parts) => fs.readFileSync(path.join(root, ...parts), 'utf8');
const index = read('web', 'templates', 'index.html');
const css = read('web', 'static', 'style.css').replace(/\/\*[\s\S]*?\*\//g, '');
const DIALOGS = [
  { id: 'delete-recordings-modal', file: 'recordings.js', title: 'Delete All Recordings', pending: 'Deleting...',
    warning: 'This will permanently delete ALL recordings from ALL cameras!', code: 'delete-code', input: 'delete-code-input', button: 'delete-recordings-btn', action: 'deleteAllRecordings()', close: 'closeDeleteRecordingsModal()' },
  { id: 'delete-cameras-modal', file: 'cameras.js', title: 'Delete All Cameras', pending: 'Deleting...',
    warning: 'This will permanently delete ALL cameras!', code: 'delete-cameras-code', input: 'delete-cameras-code-input', button: 'delete-cameras-btn', action: 'removeAllCameras()', close: 'closeDeleteAllCamerasModal()' },
  { id: 'clear-events-modal', file: 'modals.js', title: 'Clear All Events', pending: 'Clearing...',
    warning: 'This will permanently delete ALL events from ALL cameras!', code: 'clear-events-code', input: 'clear-events-code-input', button: 'clear-events-btn', action: 'clearAllEvents()', close: 'closeClearEventsModal()' },
];
const HAZARD = '<svg class="icon" aria-hidden="true" focusable="false"><use href="/static/icons.svg#i-triangle-alert"/></svg>';

function markup(dialog) {
  const start = index.indexOf('<div id="' + dialog.id + '"');
  assert.ok(start >= 0, dialog.id + ' exists');
  const end = index.indexOf('\n    <div id="', start + 1);
  assert.ok(end > start, dialog.id + ' ends');
  return index.slice(index.indexOf('\n', start) + 1, end);
}
function rule(selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const match = css.match(new RegExp('(?:^|\\})\\s*' + escaped + '\\s*\\{([^}]*)\\}'));
  assert.ok(match, 'style.css has a rule for ' + selector);
  return match[1].replace(/\s+/g, ' ');
}

function sameMarkup() {
  const shapes = DIALOGS.map(d => {
    let text = markup(d);
    for (const [from, to] of [[d.id, 'ID'], [d.close, 'CLOSE'], [d.code, 'CODE'], [d.input, 'INPUT'], [d.button, 'BUTTON'], [d.action, 'ACTION'], [d.warning, 'WARNING'], [d.title, 'TITLE']]) text = text.split(from).join(to);
    return text;
  });
  assert.equal(shapes[1], shapes[0], 'Delete All Cameras has the same markup as Delete All Recordings');
  assert.equal(shapes[2], shapes[0], 'Clear All Events has the same markup as Delete All Recordings');
}
function eachDialogHasTheParts() {
  for (const d of DIALOGS) {
    const html = markup(d);
    assert.ok(html.includes('<div class="modal-content confirm-box">'), d.id + ' uses the shared box');
    assert.ok(html.includes('<h2>' + HAZARD + ' ' + d.title + '</h2>'), d.id + ' has the hazard icon and its title');
    assert.ok(html.includes('<p class="confirm-warning">' + d.warning + '</p>'), d.id + ' has its warning');
    assert.ok(html.includes('<p class="confirm-prompt">To confirm, enter the code:</p>'), d.id + ' has the prompt');
    assert.ok(html.includes('<strong id="' + d.code + '" class="confirm-code"></strong>'), d.id + ' has the code');
    assert.ok(html.includes('<input type="text" id="' + d.input + '" class="confirm-input" placeholder="Enter code" maxlength="4" autocomplete="off">'), d.id + ' has the code box');
    assert.ok(html.includes('class="btn btn-danger confirm-button" disabled>Confirm</button>'), d.id + ' has a Confirm button');
    assert.equal((html.match(/style="/g) || []).length, 0, d.id + ' has no inline styles inside the box');
  }
}
function sharedStyles() {
  const box = rule('.modal-content.confirm-box');
  assert.match(box, /width: 520px;/); assert.match(box, /height: auto;/);
  assert.match(rule('.confirm-box h2'), /color: var\(--text\);/);
  const body = rule('.confirm-body');
  assert.match(body, /align-items: center;/); assert.match(body, /text-align: center;/); assert.match(body, /color: var\(--text\);/);
  assert.match(rule('.confirm-body .confirm-warning'), /color: var\(--danger\);/);
  assert.match(rule('.confirm-body .confirm-input'), /border: 2px solid var\(--text\);/);
  assert.match(rule('.confirm-body .confirm-input:focus'), /outline: 2px solid var\(--text\);/);
  assert.ok(!/#delete-code|#delete-recordings-modal/.test(css), 'the per-dialog rules are gone');
}
function buttonTexts() {
  for (const d of DIALOGS) {
    const source = read('web', 'static', 'js', d.file);
    const resets = source.match(/btn\.textContent = '([^']*)'; btn\.classList\.remove\('confirm'\);/g) || [];
    assert.deepEqual(resets, ["btn.textContent = 'Confirm'; btn.classList.remove('confirm');"], d.file + ' resets the button to Confirm');
    assert.ok(source.includes("? '" + d.pending + "' : 'Confirm';"), d.file + ' shows Confirm until the request starts');
    assert.ok(!source.includes('Click to Confirm'), d.file + ' no longer says Click to Confirm');
    assert.ok(source.includes("'Click Again to Confirm'"), d.file + ' still asks for the second click');
  }
}

const tests = [
  ['the three dialogs have the same markup', sameMarkup],
  ['each dialog has the icon, warning, prompt, code, code box and Confirm button', eachDialogHasTheParts],
  ['the shared styles give the white title, red warning, white outline and centred body', sharedStyles],
  ['the button says Confirm and still needs a second click', buttonTexts],
];
let failed = 0;
console.log('TAP version 13');
tests.forEach(([name, run], i) => {
  try { run(); console.log('ok ' + (i + 1) + ' - ' + name); }
  catch (error) { failed++; console.log('not ok ' + (i + 1) + ' - ' + name); console.error(error.stack || error); }
});
console.log('1..' + tests.length);
if (failed) process.exitCode = 1;
