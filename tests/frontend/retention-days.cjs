const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'retention-days.js'), 'utf8');
const indexHtml = fs.readFileSync(path.join(root, 'web', 'templates', 'index.html'), 'utf8');
const cameraTemplate = fs.readFileSync(path.join(root, 'web', 'templates', 'cameras.html'), 'utf8');
const select = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'camera-select.js'), 'utf8');
const INVALID = 'Please enter a whole number of days from 0 to 365 (0 = no age limit)';

// changeRetention (cameras.js) sends the request; tests/frontend/camera-changes.cjs covers that part.
function makeEnv(inputs, modalInputs = {}) {
  const elements = {};
  for (const id of Object.keys(inputs)) elements[id] = {id, value: inputs[id], closest: () => ({classList: {remove() {}}})};
  elements['modal-camera-list'] = {
    querySelector(selector) {
      const match = /^\[id="(.*)"\]$/.exec(selector);
      return match ? (modalInputs[match[1]] || null) : null;
    }
  };
  const changes = [], errors = [], listeners = {}, window = {};
  const context = vm.createContext({
    window, showError(message) { errors.push(message); }, changeRetention(...args) { changes.push(args); }, selectedCameraIds: () => ['cam1', 'cam2'],
    document: {getElementById: id => elements[id] || null, addEventListener(type, fn) { listeners[type] = fn; }}
  });
  vm.runInContext(script, context, {filename: 'retention-days.js'});
  return {elements, window, changes, errors, listeners};
}

const actions = [
  {name: 'per camera', inputId: 'retention-cam1', call: env => env.window.updateRetention('cam1'), ids: ['cam1']},
  {name: 'selected cameras', inputId: 'bulk-retention', call: env => env.window.updateSelectedRetention(), ids: ['cam1', 'cam2']}
];

function zeroAndBoundsAreSent() {
  for (const action of actions) for (const days of [0, 1, 7, 365]) {
    const env = makeEnv({[action.inputId]: ' ' + days + ' '});
    action.call(env);
    assert.deepEqual(env.changes, [[days, ...action.ids]], action.name + ' ' + days);
    assert.deepEqual(env.errors, []);
  }
}

function invalidInputIsNeverSent() {
  for (const action of actions) {
    for (const value of ['', ' ', '-1', '366', '1000', '1.5', 'abc', '1e1', '+7', '0x10', '0007', null]) {
      const env = makeEnv(value === null ? {} : {[action.inputId]: value});
      action.call(env);
      assert.deepEqual(env.changes, [], action.name + ': no request for ' + JSON.stringify(value));
      assert.deepEqual(env.errors, [INVALID]);
    }
  }
}

function perCameraReadsTheSettingsListCopy() {
  // The hidden section's input still shows 7; the settings dialog's copy was edited to 0.
  const env = makeEnv({'retention-cam1': '7'}, {'retention-cam1': {value: '0'}});
  env.window.updateRetention('cam1');
  assert.deepEqual(env.changes, [[0, 'cam1']]);
  // An invalid value in the settings copy is refused even though the hidden copy is valid.
  const refused = makeEnv({'retention-cam1': '7'}, {'retention-cam1': {value: '999'}});
  refused.window.updateRetention('cam1');
  assert.deepEqual(refused.changes, []);
  assert.deepEqual(refused.errors, [INVALID]);
}

function bulkInputAllowsZeroAndSaysWhatItMeans() {
  assert.match(select, /id="bulk-retention" min="0" max="365"/);
  assert.match(select, /0 = no age limit/);
}

function saveShowsOnlyForAChangedNumber() {
  const env = makeEnv({});
  let clicks = 0;
  const classes = new Set();
  const editor = {
    classList: {toggle: (name, on) => { if (on) classes.add(name); else classes.delete(name); }, contains: name => classes.has(name)},
    querySelector: selector => selector === '.btn-update' ? {click() { clicks++; }} : null
  };
  const target = {value: '7', defaultValue: '7', matches: selector => selector === 'input', closest: selector => selector === '.camera-retention' ? editor : null};
  const enter = () => env.listeners.keydown({key: 'Enter', target});
  enter(); assert.equal(clicks, 0, 'Enter does nothing while the number is the saved one');
  target.value = '3'; env.listeners.input({target}); assert.ok(classes.has('changed'));
  assert.equal(env.changes.length, 0, 'a changed number is never saved by itself');
  enter(); assert.equal(clicks, 1, 'Enter saves');
  target.value = '7'; env.listeners.input({target}); assert.ok(!classes.has('changed'));
  env.listeners.input({target: {}}); env.listeners.input({target: {matches: () => false, closest: () => null}});
}

function scriptLoadsOnceAfterCamerasAndModals() {
  const tags = Array.from(indexHtml.matchAll(/<script src="([^"]+)"><\/script>/g)).map(match => match[1]);
  const mine = tags.indexOf('/static/js/retention-days.js');
  assert.ok(mine > tags.indexOf('/static/js/cameras.js') && tags.indexOf('/static/js/cameras.js') >= 0);
  assert.ok(mine > tags.indexOf('/static/js/modals.js') && tags.indexOf('/static/js/modals.js') >= 0);
  assert.equal(tags.filter(tag => tag === '/static/js/retention-days.js').length, 1);
}

function cameraListInputAllowsZero() {
  assert.match(cameraTemplate, /id="retention-\{\{ \.ID \}\}"[^>]*min="0"[^>]*max="365"/);
  assert.match(cameraTemplate, /0 = no age limit/);
  assert.doesNotMatch(cameraTemplate, /id="retention-\{\{ \.ID \}\}"[^>]*min="1"/);
}

const tests = [
  ['zero and the bounds are sent as explicit integers', zeroAndBoundsAreSent],
  ['invalid input is never sent', invalidInputIsNeverSent],
  ['per-camera update reads the settings dialog input, not the hidden duplicate', perCameraReadsTheSettingsListCopy],
  ['the bulk input allows 0 and explains it', bulkInputAllowsZeroAndSaysWhatItMeans],
  ['Save shows only for a changed number, and Enter saves it', saveShowsOnlyForAChangedNumber],
  ['script loads once, after cameras.js and modals.js', scriptLoadsOnceAfterCamerasAndModals],
  ['camera list input allows 0 and explains it', cameraListInputAllowsZero]
];

(async () => {
  let count = 0, failed = 0;
  console.log('TAP version 13');
  for (const [name, run] of tests) {
    count++;
    try {
      await run();
      console.log('ok ' + count + ' - ' + name);
    } catch (error) {
      failed++;
      console.log('not ok ' + count + ' - ' + name);
      console.error(error.stack || error);
    }
  }
  console.log('1..' + count);
  if (failed) process.exitCode = 1;
})().catch(error => { console.error(error); process.exitCode = 1; });
