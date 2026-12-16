const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'filesystem-ceiling.js'), 'utf8');
const indexHtml = fs.readFileSync(path.join(root, 'web', 'templates', 'index.html'), 'utf8');
const ENDPOINT = '/api/storage/ceiling';
const SECTION = 'filesystem-ceiling-section';
const LOADED_TEXT = 'Filesystem used: 61.3%.';
const body80 = {
  max_filesystem_used_percent: 80,
  filesystem_prune_trigger_percent: 78,
  filesystem_used_percent: 61.3,
  filesystem_observed_at: '2026-11-29T12:00:00Z'
};
const body90 = Object.assign({}, body80, {max_filesystem_used_percent: 90, filesystem_prune_trigger_percent: 88});

class El {
  constructor(tag) {
    this.tagName = tag;
    this.children = [];
    this.parentNode = null;
    this.style = {};
    this.listeners = {};
    this.id = '';
    this.className = '';
    this.textContent = '';
    this.value = '';
    this.disabled = false;
  }
  append(...nodes) {
    for (const node of nodes) { node.parentNode = this; this.children.push(node); }
  }
  insertBefore(node, ref) {
    const index = this.children.indexOf(ref);
    assert.ok(index >= 0, 'reference node must be a child');
    node.parentNode = this;
    this.children.splice(index, 0, node);
  }
  closest(selector) {
    assert.equal(selector, '.config-subsection');
    for (let node = this; node; node = node.parentNode) if (node.className === 'config-subsection') return node;
    return null;
  }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  find(id) {
    if (this.id === id) return this;
    for (const child of this.children) { const found = child.find(id); if (found) return found; }
    return null;
  }
}

function jsonResponse(data, options) {
  const status = (options && options.status) || 200;
  const type = (options && options.type) || 'application/json; charset=utf-8';
  return Promise.resolve({
    ok: status >= 200 && status < 300,
    status,
    headers: {get: name => name.toLowerCase() === 'content-type' ? type : null},
    json: () => Promise.resolve(data)
  });
}

const isPost = options => !!options && options.method === 'POST';
const settle = async () => { for (let i = 0; i < 10; i++) await new Promise(resolve => setImmediate(resolve)); };

function makeEnv(respond) {
  const body = new El('body');
  const modal = new El('div');
  modal.id = 'camera-settings-modal';
  const bulk = new El('div');
  bulk.className = 'config-subsection';
  const cameras = new El('div');
  cameras.className = 'config-subsection';
  const list = new El('div');
  list.id = 'modal-camera-list';
  cameras.append(list);
  modal.append(bulk, cameras);
  body.append(modal);
  const requests = [], successes = [], errors = [];
  let baseCalls = 0;
  const window = {
    openCameraSettings() { baseCalls++; },
    showSuccess(message) { successes.push(message); },
    showError(message) { errors.push(message); }
  };
  const context = vm.createContext({
    console: {error() {}, warn() {}, log() {}},
    window,
    document: {getElementById: id => body.find(id), createElement: tag => new El(tag)},
    fetch(url, options) { requests.push({url, options}); return respond(url, options); }
  });
  vm.runInContext(script, context, {filename: 'filesystem-ceiling.js'});
  return {body, modal, cameras, window, requests, successes, errors, baseCalls: () => baseCalls};
}

const usageText = env => env.body.find('filesystem-usage-text').textContent;
const input = env => env.body.find('filesystem-ceiling-input');
const button = env => env.body.find('filesystem-ceiling-button');

async function openAddsOneRowAndRefreshes() {
  const env = makeEnv(() => jsonResponse(body80));
  env.window.openCameraSettings();
  await settle();
  assert.equal(env.baseCalls(), 1, 'the original openCameraSettings must still run');
  const section = env.body.find(SECTION);
  assert.ok(section, 'row is added');
  assert.equal(env.modal.children.indexOf(section), env.modal.children.indexOf(env.cameras) - 1, 'row sits directly before the camera list');
  assert.equal(input(env).min, '10');
  assert.equal(input(env).max, '95');
  assert.equal(env.requests.length, 1);
  assert.equal(env.requests[0].url, ENDPOINT);
  assert.equal(env.requests[0].options.cache, 'no-store');
  assert.notEqual(env.requests[0].options.method, 'POST');
  assert.equal(usageText(env), LOADED_TEXT);
  assert.equal(input(env).value, '80');
  env.window.openCameraSettings();
  await settle();
  assert.equal(env.baseCalls(), 2);
  assert.equal(env.modal.children.filter(child => child.id === SECTION).length, 1, 'reopening must not duplicate the row');
  assert.equal(env.requests.length, 2, 'every open refreshes usage');
  assert.deepEqual(env.errors, []);
  assert.deepEqual(env.successes, []);
}

async function usageSharesTheCeilingLine() {
  const env = makeEnv(() => jsonResponse(body80));
  env.window.openCameraSettings();
  await settle();
  const section = env.body.find(SECTION);
  assert.deepEqual(section.children.map(child => child.id || child.tagName), ['h3', 'div', 'p'], 'heading, one line, then the note');
  const line = section.children[1];
  assert.deepEqual(line.children.map(child => child.id || child.tagName), ['label', 'filesystem-ceiling-input', 'filesystem-ceiling-button', 'filesystem-usage-text'], 'the used percentage comes after the Set Ceiling button on the same line');
  assert.doesNotMatch(usageText(env), /Ceiling|Trigger/i, 'the ceiling is in the input and the trigger level is not shown');
}

async function unknownUsageIsShownPlainly() {
  const env = makeEnv(() => jsonResponse(Object.assign({}, body80, {filesystem_used_percent: null, filesystem_observed_at: null})));
  env.window.openCameraSettings();
  await settle();
  assert.equal(usageText(env), 'Filesystem used: unknown.');
}

async function failedLoadsAreShownPlainly() {
  const variants = [
    () => jsonResponse(body80, {status: 500}),
    () => jsonResponse(body80, {type: 'text/html'}),
    () => jsonResponse({}),
    () => jsonResponse(Object.assign({}, body80, {max_filesystem_used_percent: '80'})),
    () => Promise.reject(new Error('network unavailable'))
  ];
  for (const variant of variants) {
    const env = makeEnv(variant);
    env.window.openCameraSettings();
    await settle();
    assert.equal(usageText(env), 'Filesystem usage could not be loaded.');
    assert.equal(env.requests.length, 1, 'no retries');
    assert.deepEqual(env.successes, []);
  }
}

async function validSaveSendsOneRequestAndShowsStoredValue() {
  const env = makeEnv((url, options) => jsonResponse(isPost(options) ? body90 : body80));
  env.window.openCameraSettings();
  await settle();
  input(env).value = ' 90 ';
  button(env).listeners.click();
  await settle();
  assert.equal(env.requests.length, 2);
  const post = env.requests[1];
  assert.equal(post.url, ENDPOINT);
  assert.equal(post.options.method, 'POST');
  assert.equal(post.options.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(post.options.body), {max_filesystem_used_percent: 90});
  assert.equal(usageText(env), LOADED_TEXT);
  assert.equal(input(env).value, '90', 'the input shows the stored ceiling');
  assert.deepEqual(env.successes, ['Filesystem usage ceiling updated']);
  assert.deepEqual(env.errors, []);
  assert.equal(button(env).disabled, false);
  for (const edge of ['10', '95']) {
    input(env).value = edge;
    button(env).listeners.click();
    await settle();
    assert.equal(JSON.parse(env.requests[env.requests.length - 1].options.body).max_filesystem_used_percent, Number(edge));
  }
}

async function invalidInputIsNeverSent() {
  for (const value of ['', ' ', '9', '96', '0', '100', '80.5', 'abc', '1e1', '-5', '+80', '0950']) {
    const env = makeEnv(() => jsonResponse(body80));
    env.window.openCameraSettings();
    await settle();
    input(env).value = value;
    button(env).listeners.click();
    await settle();
    assert.equal(env.requests.length, 1, 'no request for ' + JSON.stringify(value));
    assert.equal(env.errors.length, 1, 'one error for ' + JSON.stringify(value));
    assert.deepEqual(env.successes, []);
    assert.equal(button(env).disabled, false);
  }
}

async function failedSaveNeverAnnouncesSuccess() {
  const variants = [
    () => jsonResponse('bad request', {status: 400, type: 'text/plain'}),
    () => jsonResponse('server error', {status: 500, type: 'text/plain'}),
    () => jsonResponse(body90, {type: 'text/html'}),
    () => jsonResponse({}),
    () => Promise.reject(new Error('network unavailable'))
  ];
  for (const variant of variants) {
    const env = makeEnv((url, options) => isPost(options) ? variant() : jsonResponse(body80));
    env.window.openCameraSettings();
    await settle();
    input(env).value = '90';
    button(env).listeners.click();
    await settle();
    assert.equal(env.requests.length, 2, 'exactly one save request; no retries');
    assert.deepEqual(env.successes, [], 'failure must not announce success');
    assert.deepEqual(env.errors, ['Failed to update filesystem usage ceiling']);
    assert.equal(usageText(env), LOADED_TEXT, 'failure must not change the displayed values');
    assert.equal(button(env).disabled, false, 'button must be usable again');
  }
}

async function pendingSaveBlocksASecondRequest() {
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const env = makeEnv((url, options) => isPost(options) ? pending.then(() => jsonResponse(body90)) : jsonResponse(body80));
  env.window.openCameraSettings();
  await settle();
  input(env).value = '90';
  button(env).listeners.click();
  button(env).listeners.click();
  await settle();
  assert.equal(env.requests.filter(request => isPost(request.options)).length, 1, 'second click must not send another request');
  assert.equal(button(env).disabled, true);
  release();
  await settle();
  assert.equal(button(env).disabled, false);
  assert.equal(env.requests.filter(request => isPost(request.options)).length, 1);
  assert.deepEqual(env.successes, ['Filesystem usage ceiling updated']);
}

function scriptLoadsOnceAfterModals() {
  const tags = Array.from(indexHtml.matchAll(/<script src="([^"]+)"><\/script>/g)).map(match => match[1]);
  const modals = tags.indexOf('/static/js/modals.js');
  const ceiling = tags.indexOf('/static/js/filesystem-ceiling.js');
  assert.ok(modals >= 0, 'modals.js is loaded');
  assert.ok(ceiling > modals, 'filesystem-ceiling.js must load after modals.js');
  assert.equal(tags.filter(tag => tag === '/static/js/filesystem-ceiling.js').length, 1);
}

function cameraButtonIsLabelledCameras() {
  const found = indexHtml.match(/<button[^>]*onclick="openCameraSettings\(\);"[^>]*>[\s\S]*?<\/button>/);
  assert.ok(found, 'the camera button exists');
  assert.ok(found[0].includes('title="Cameras"'), 'it is titled Cameras');
  assert.ok(found[0].includes('#i-video'), 'it uses the camera icon');
  assert.ok(!indexHtml.includes('\u2699'), 'the gear icon is gone');
  assert.equal((indexHtml.match(/openCameraSettings\(\)/g) || []).length, 1);
}

function scriptBuildsDomWithoutHtmlStrings() {
  assert.doesNotMatch(script, /innerHTML|insertAdjacentHTML|outerHTML|document\.write|eval\(/);
}

const tests = [
  ['open adds one row and refreshes usage', openAddsOneRowAndRefreshes],
  ['usage shares the ceiling line, after the button', usageSharesTheCeilingLine],
  ['unknown usage is shown plainly', unknownUsageIsShownPlainly],
  ['failed loads are shown plainly', failedLoadsAreShownPlainly],
  ['valid save sends one request and shows the stored value', validSaveSendsOneRequestAndShowsStoredValue],
  ['invalid input is never sent', invalidInputIsNeverSent],
  ['failed save never announces success', failedSaveNeverAnnouncesSuccess],
  ['pending save blocks a second request', pendingSaveBlocksASecondRequest],
  ['script loads once, after modals.js', scriptLoadsOnceAfterModals],
  ['camera button is labelled Cameras with the camera icon', cameraButtonIsLabelledCameras],
  ['script builds DOM without HTML strings', scriptBuildsDomWithoutHtmlStrings]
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
