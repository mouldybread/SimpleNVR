const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'retention-days.js'), 'utf8');
const indexHtml = fs.readFileSync(path.join(root, 'web', 'templates', 'index.html'), 'utf8');
const cameraTemplate = fs.readFileSync(path.join(root, 'web', 'templates', 'cameras.html'), 'utf8');
const HTML = '<div class="camera-box">Updated</div>';
const INVALID = 'Please enter a whole number of days from 0 to 365 (0 = no age limit)';

function makeEnv(respond, inputs, modalInputs) {
  const scoped = modalInputs || {};
  const elements = {};
  for (const id of Object.keys(inputs)) elements[id] = {id, value: inputs[id]};
  elements['camera-list'] = {innerHTML: 'original-main'};
  elements['modal-camera-list'] = {
    innerHTML: 'original-modal',
    querySelector(selector) {
      const match = /^\[id="(.*)"\]$/.exec(selector);
      return match ? (scoped[match[1]] || null) : null;
    }
  };
  const requests = [], successes = [], errors = [], heights = [];
  let baseCalls = 0;
  const window = {
    openCameraSettings() { baseCalls++; },
    showSuccess(message) { successes.push(message); },
    showError(message) { errors.push(message); },
    updateSectionHeight(id) { heights.push(id); }
  };
  const context = vm.createContext({
    console: {error() {}, warn() {}, log() {}},
    window,
    document: {getElementById: id => elements[id] || null},
    fetch(url, options) { requests.push({url, options}); return respond(); }
  });
  vm.runInContext(script, context, {filename: 'retention-days.js'});
  return {elements, window, requests, successes, errors, heights, baseCalls: () => baseCalls};
}

const okResponse = () => Promise.resolve({ok: true, status: 200, text: () => Promise.resolve(HTML)});
const failResponse = status => () => Promise.resolve({ok: false, status, text: () => { throw new Error('body must not be read'); }});
const settle = async () => { for (let i = 0; i < 10; i++) await new Promise(resolve => setImmediate(resolve)); };

const actions = [
  {name: 'per camera', inputId: 'retention-cam1', call: env => env.window.updateRetention('cam1'), url: '/api/cameras/update-retention', body: days => ({id: 'cam1', retention_days: days}), success: 'Retention period updated', both: true},
  {name: 'all cameras', inputId: 'retention-all', call: env => env.window.setAllRetention(), url: '/api/cameras/update-retention-all', body: days => ({retention_days: days}), success: 'Retention period updated for all cameras', both: true},
  {name: 'all cameras from settings', inputId: 'modal-retention-all', call: env => env.window.setAllRetentionFromModal(), url: '/api/cameras/update-retention-all', body: days => ({retention_days: days}), success: 'Retention period updated for all cameras', both: false}
];

async function zeroAndBoundsAreSent() {
  for (const action of actions) {
    for (const days of [0, 1, 7, 365]) {
      const env = makeEnv(okResponse, {[action.inputId]: ' ' + days + ' '});
      action.call(env);
      await settle();
      assert.equal(env.requests.length, 1, action.name + ': exactly one request');
      assert.equal(env.requests[0].url, action.url);
      assert.equal(env.requests[0].options.method, 'POST');
      assert.deepEqual(JSON.parse(env.requests[0].options.body), action.body(days), action.name + ' ' + days);
      assert.deepEqual(env.successes, [action.success]);
      assert.deepEqual(env.errors, []);
      assert.equal(env.elements['modal-camera-list'].innerHTML, HTML);
      assert.equal(env.elements['camera-list'].innerHTML, action.both ? HTML : 'original-main');
      assert.deepEqual(env.heights, action.both ? ['cameras-content'] : []);
    }
  }
}

async function invalidInputIsNeverSent() {
  for (const action of actions) {
    for (const value of ['', ' ', '-1', '366', '1000', '1.5', 'abc', '1e1', '+7', '0x10', '0007']) {
      const env = makeEnv(okResponse, {[action.inputId]: value});
      action.call(env);
      await settle();
      assert.equal(env.requests.length, 0, action.name + ': no request for ' + JSON.stringify(value));
      assert.deepEqual(env.errors, [INVALID]);
      assert.deepEqual(env.successes, []);
    }
  }
}

async function missingInputIsNeverSent() {
  for (const action of actions) {
    const env = makeEnv(okResponse, {});
    action.call(env);
    await settle();
    assert.equal(env.requests.length, 0);
    assert.deepEqual(env.errors, [INVALID]);
  }
}

async function failuresNeverAnnounceSuccess() {
  const variants = [failResponse(400), failResponse(500), () => Promise.reject(new Error('network unavailable'))];
  for (const action of actions) {
    for (const variant of variants) {
      const env = makeEnv(variant, {[action.inputId]: '0'});
      action.call(env);
      await settle();
      assert.equal(env.requests.length, 1, 'no retries');
      assert.deepEqual(env.successes, []);
      assert.equal(env.errors.length, 1);
      assert.equal(env.elements['camera-list'].innerHTML, 'original-main');
      assert.equal(env.elements['modal-camera-list'].innerHTML, 'original-modal');
    }
  }
}

async function perCameraReadsTheSettingsListCopy() {
  // The hidden section's input still shows 7; the settings dialog's copy was edited to 0.
  const env = makeEnv(okResponse, {'retention-cam1': '7'}, {'retention-cam1': {id: 'retention-cam1', value: '0'}});
  env.window.updateRetention('cam1');
  await settle();
  assert.equal(env.requests.length, 1);
  assert.deepEqual(JSON.parse(env.requests[0].options.body), {id: 'cam1', retention_days: 0});
  // An invalid value in the settings copy is refused even though the hidden copy is valid.
  const refused = makeEnv(okResponse, {'retention-cam1': '7'}, {'retention-cam1': {id: 'retention-cam1', value: '999'}});
  refused.window.updateRetention('cam1');
  await settle();
  assert.equal(refused.requests.length, 0);
  assert.deepEqual(refused.errors, [INVALID]);
}

function openingSettingsAllowsZero() {
  const env = makeEnv(okResponse, {'modal-retention-all': '7'});
  env.elements['modal-retention-all'].min = '1';
  env.window.openCameraSettings();
  assert.equal(env.baseCalls(), 1, 'the original openCameraSettings must still run');
  assert.equal(env.elements['modal-retention-all'].min, '0');
  assert.equal(env.elements['modal-retention-all'].max, '365');
  assert.equal(env.elements['modal-retention-all'].title, '0 = no age limit');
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
  ['a missing input is never sent', missingInputIsNeverSent],
  ['failures never announce success', failuresNeverAnnounceSuccess],
  ['per-camera update reads the settings dialog input, not the hidden duplicate', perCameraReadsTheSettingsListCopy],
  ['opening settings allows 0 in the bulk input', openingSettingsAllowsZero],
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
