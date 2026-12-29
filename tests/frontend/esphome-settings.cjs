'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'esphome-settings.js'), 'utf8');
const dialogs = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'dialogs.js'), 'utf8');
const indexHtml = fs.readFileSync(path.join(root, 'web', 'templates', 'index.html'), 'utf8');
const STATUS = '/api/esphome/status', SETTINGS = '/api/esphome/settings', KEYURL = '/api/esphome/key', REGEN = '/api/esphome/regenerate-key';
const KEY = 'AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=';
const KEY2 = 'ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8=';
const on = {enabled: true, running: true, name: 'simplenvr-0a1b', port: 6053, clients: 2, discovery: 'announcing'};
const off = {enabled: false, running: false, clients: 0};
const hostile = '<img src=x onerror="globalThis.pwned=1">';

class El {
  constructor(tag) {
    this.tagName = tag; this.children = []; this.parentNode = null; this.style = {}; this.listeners = {};
    this.id = ''; this.className = ''; this.textContent = ''; this.value = ''; this.checked = false; this.disabled = false;
    this.attrs = {}; this.classes = new Set();
    this.classList = {add: name => this.classes.add(name), remove: name => this.classes.delete(name)};
  }
  appendChild(node) { node.parentNode = this; this.children.push(node); return node; }
  setAttribute(name, value) { this.attrs[name] = value; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  find(id) {
    if (this.id === id) return this;
    for (const child of this.children) { const found = child.find(id); if (found) return found; }
    return null;
  }
}

function reply(data, options = {}) {
  const status = options.status || 200;
  return Promise.resolve({ok: status >= 200 && status < 300, status, json: () => Promise.resolve(data), text: () => Promise.resolve(typeof data === 'string' ? data : JSON.stringify(data))});
}
const isPost = options => !!options && options.method === 'POST';
const settle = async () => { for (let i = 0; i < 10; i++) await new Promise(resolve => setImmediate(resolve)); };

function serve(overrides = {}) {
  const table = {
    ['GET ' + STATUS]: () => reply(on),
    ['POST ' + SETTINGS]: () => reply(on),
    ['GET ' + KEYURL]: () => reply({key: KEY}),
    ['POST ' + REGEN]: () => reply({success: true, message: 'New key saved', key: KEY2, disconnected: 2}),
    ...overrides
  };
  return (url, options) => {
    const handler = table[(isPost(options) ? 'POST ' : 'GET ') + url];
    if (!handler) throw new Error('unexpected request ' + url);
    return handler(options);
  };
}
const withStatus = (get, overrides = {}) => serve({['GET ' + STATUS]: get, ...overrides});

function makeEnv(respond, options = {}) {
  const body = new El('body'), timers = new Map(), requests = [], copied = [], docListeners = {}, winListeners = {};
  let nextTimer = 0;
  const doc = {body, hidden: false, visibilityState: 'visible', createElement: tag => new El(tag), getElementById: id => body.find(id), addEventListener: (type, fn) => { docListeners[type] = fn; }};
  const clipboard = options.clipboard === undefined ? {writeText: text => { copied.push(text); return Promise.resolve(); }} : options.clipboard;
  const context = vm.createContext({
    console, document: doc,
    window: {addEventListener: (type, fn) => { winListeners[type] = fn; }},
    navigator: clipboard === null ? {} : {clipboard},
    fetch(url, init) { requests.push({url, options: init}); return respond(url, init); },
    setTimeout(fn, delay) { const id = ++nextTimer; timers.set(id, {fn, delay}); return id; },
    clearTimeout(id) { timers.delete(id); }
  });
  vm.runInContext(dialogs, context, {filename: 'dialogs.js'});
  vm.runInContext(script, context, {filename: 'esphome-settings.js'});
  const env = {
    body, context, doc, requests, timers, copied, docListeners, winListeners,
    el: id => body.find(id),
    async open() { context.openESPHomeSettings(); await settle(); },
    async click(id) { env.el(id).listeners.click(); await settle(); },
    async toggle(want) { const box = env.el('esphome-settings-enabled'); box.checked = want; box.listeners.change(); await settle(); },
    runTimers(delay) { for (const [id, timer] of [...timers]) if (timer.delay === delay) { timers.delete(id); timer.fn(); } },
    hasTimer: delay => [...timers.values()].some(timer => timer.delay === delay),
    text: id => env.el(id).textContent,
    status: () => env.text('esphome-settings-status'),
    line: () => env.text('esphome-settings-state'),
    key: () => env.text('esphome-settings-key'),
    posts: () => requests.filter(request => isPost(request.options)),
    pageText() {
      const parts = [];
      (function walk(node) { parts.push(node.textContent, node.value); node.children.forEach(walk); })(body);
      return parts.join('\n');
    },
    keyCopies: key => env.pageText().split(key).length - 1
  };
  return env;
}

async function openLoadsStatusAndNeverShowsTheKey() {
  const env = makeEnv(serve());
  await env.open();
  assert.equal(env.requests.length, 1);
  assert.equal(env.requests[0].url, STATUS); assert.equal(env.requests[0].options.cache, 'no-store'); assert.ok(!isPost(env.requests[0].options));
  assert.equal(env.el('esphome-settings-enabled').checked, true); assert.equal(env.el('esphome-settings-enabled').disabled, false);
  assert.equal(env.line(), 'ESPHome is on and listening.');
  assert.equal(env.text('esphome-settings-name'), 'simplenvr-0a1b'); assert.equal(env.text('esphome-settings-port'), '6053');
  assert.equal(env.text('esphome-settings-clients'), '2'); assert.equal(env.text('esphome-settings-discovery'), 'Announcing on the network');
  assert.equal(env.key(), ''); assert.equal(env.el('esphome-settings-key').style.display, 'none');
  assert.equal(env.text('esphome-settings-show-key'), 'Show key');
  for (const id of ['show-key', 'copy-key', 'replace-key']) assert.equal(env.el('esphome-settings-' + id).disabled, false, id);
  assert.equal(env.status(), '');
  const modal = env.el('esphome-settings-modal');
  assert.equal(modal.style.display, 'block'); assert.ok(modal.classes.has('active'));
  assert.equal(env.keyCopies(KEY), 0);
  await env.open();
  assert.equal(env.body.children.filter(child => child.id === 'esphome-settings-modal').length, 1, 'reopening must not duplicate the modal');
}

async function stateLinesMatchTheServer() {
  const cases = [
    [off, '', false],
    [{enabled: true, running: false, clients: 0, name: 'simplenvr-0a1b'}, 'ESPHome is on, but the server is not listening. Port 6053 may be in use; check the server log.', true],
    [on, 'ESPHome is on and listening.', true]
  ];
  for (const [data, expected, keysUsable] of cases) {
    const env = makeEnv(serve({['GET ' + STATUS]: () => reply(data)}));
    await env.open();
    assert.equal(env.line(), expected);
    assert.equal(env.el('esphome-settings-details').hidden, !keysUsable, 'connection and key are shown only when it is on');
    assert.equal(env.el('esphome-settings-show-key').disabled, !keysUsable);
    assert.equal(env.el('esphome-settings-copy-key').disabled, !keysUsable);
    assert.equal(env.el('esphome-settings-replace-key').disabled, !keysUsable);
    if (!data.running) { assert.equal(env.text('esphome-settings-port'), '-'); assert.equal(env.text('esphome-settings-clients'), '-'); assert.equal(env.text('esphome-settings-discovery'), '-'); }
  }
  for (const [discovery, expected] of [['off', 'Off. Add the device in Home Assistant by host and port.'], ['starting', 'Starting'], ['failed', 'Not working on this network. Add the device in Home Assistant by host and port.']]) {
    const env = makeEnv(serve({['GET ' + STATUS]: () => reply({...on, discovery})}));
    await env.open();
    assert.equal(env.text('esphome-settings-discovery'), expected);
  }
}

async function failedLoadsAreShownPlainly() {
  for (const [respond, expected] of [
    [() => reply('nope', {status: 500}), 'Unable to load ESPHome status: HTTP 500'],
    [() => reply({}), 'Unable to load ESPHome status: Unexpected response from the server'],
    [() => reply({...on, clients: 'two'}), 'Unable to load ESPHome status: Unexpected response from the server'],
    [() => Promise.reject(new Error('network unavailable')), 'Unable to load ESPHome status: network unavailable']
  ]) {
    const env = makeEnv(respond);
    await env.open();
    assert.equal(env.status(), expected);
    assert.equal(env.requests.length, 1, 'no retries');
    for (const id of ['enabled', 'show-key', 'copy-key', 'replace-key']) assert.equal(env.el('esphome-settings-' + id).disabled, true, id + ' waits for a loaded status');
  }
}

async function turningOnPostsOnceAndRechecksOnce() {
  let current = off;
  const env = makeEnv(serve({
    ['GET ' + STATUS]: () => reply(current),
    ['POST ' + SETTINGS]: () => reply({enabled: true, running: false, clients: 0, name: 'simplenvr-0a1b'})
  }));
  await env.open();
  await env.toggle(true);
  assert.equal(env.posts().length, 1);
  const post = env.posts()[0];
  assert.equal(post.url, SETTINGS); assert.equal(post.options.headers['Content-Type'], 'application/json'); assert.deepEqual(JSON.parse(post.options.body), {enabled: true});
  assert.equal(env.line(), 'Starting...'); assert.equal(env.status(), 'ESPHome turned on.');
  assert.equal(env.el('esphome-settings-show-key').disabled, false);
  assert.equal(env.el('esphome-settings-enabled').disabled, false);
  assert.equal([...env.timers.values()].filter(timer => timer.delay === 3000).length, 1);
  const reads = env.requests.length;
  current = on;
  env.runTimers(3000); await settle();
  assert.equal(env.requests.length, reads + 1);
  assert.equal(env.line(), 'ESPHome is on and listening.'); assert.equal(env.status(), '');
  assert.equal(env.timers.size, 0, 'only one re-check');
}

async function turningOffPostsAndForgetsTheKey() {
  const env = makeEnv(serve({['POST ' + SETTINGS]: () => reply(off)}));
  await env.open();
  await env.click('esphome-settings-show-key');
  assert.equal(env.keyCopies(KEY), 1);
  await env.toggle(false);
  assert.deepEqual(JSON.parse(env.posts()[0].options.body), {enabled: false});
  assert.equal(env.line(), ''); assert.equal(env.status(), 'ESPHome turned off. Home Assistant is disconnected.');
  assert.equal(env.keyCopies(KEY), 0); assert.equal(env.key(), '');
  assert.equal(env.hasTimer(60000), false);
  for (const id of ['show-key', 'copy-key', 'replace-key']) assert.equal(env.el('esphome-settings-' + id).disabled, true, id);
  assert.equal(env.el('esphome-settings-enabled').checked, false);
}

async function failedChangeRevertsTheCheckbox() {
  for (const [respond, expected] of [
    [() => reply('port 6053 is busy', {status: 400}), 'Not changed: port 6053 is busy'],
    [() => reply('', {status: 500}), 'Not changed: HTTP 500'],
    [() => Promise.reject(new Error('network unavailable')), 'Not changed: network unavailable']
  ]) {
    const env = makeEnv(serve({['POST ' + SETTINGS]: respond}));
    await env.open();
    await env.toggle(false);
    assert.equal(env.status(), expected);
    assert.equal(env.el('esphome-settings-enabled').checked, true, 'the box shows the real state again');
    assert.equal(env.el('esphome-settings-enabled').disabled, false);
    assert.equal(env.posts().length, 1, 'no retries');
  }
  const env = makeEnv(serve({['POST ' + SETTINGS]: () => reply('not json')}));
  await env.open();
  await env.toggle(false);
  assert.equal(env.status(), 'ESPHome turned off, but the reply from the server could not be read. Use Refresh status to check.');
  assert.equal(env.el('esphome-settings-enabled').disabled, true);
  await env.click('esphome-settings-refresh');
  assert.equal(env.el('esphome-settings-enabled').disabled, false);
}

async function showAndHideTheKey() {
  const env = makeEnv(serve());
  await env.open();
  await env.click('esphome-settings-show-key');
  const get = env.requests.at(-1);
  assert.equal(get.url, KEYURL); assert.equal(get.options.cache, 'no-store'); assert.ok(!isPost(get.options));
  assert.equal(env.key(), KEY); assert.equal(env.el('esphome-settings-key').style.display, 'block');
  assert.equal(env.text('esphome-settings-show-key'), 'Hide key');
  assert.equal(env.status(), 'The key is hidden again after 60 seconds.');
  assert.equal(env.keyCopies(KEY), 1, 'the key is in one place only');
  assert.equal(env.hasTimer(60000), true);
  await env.click('esphome-settings-show-key');
  assert.equal(env.key(), ''); assert.equal(env.keyCopies(KEY), 0); assert.equal(env.hasTimer(60000), false);
  assert.equal(env.text('esphome-settings-show-key'), 'Show key');
  await env.click('esphome-settings-show-key');
  env.runTimers(60000);
  assert.equal(env.key(), ''); assert.equal(env.keyCopies(KEY), 0); assert.equal(env.status(), 'Key hidden after 60 seconds.');
  assert.equal(env.text('esphome-settings-show-key'), 'Show key');
}

async function failedKeyReadsShowNoKey() {
  for (const [respond, expected] of [
    [() => reply('', {status: 503}), 'Unable to read the key: HTTP 503'],
    [() => reply({key: 'short'}), 'Unable to read the key: Unexpected response from the server'],
    [() => reply({}), 'Unable to read the key: Unexpected response from the server'],
    [() => Promise.reject(new Error('network unavailable')), 'Unable to read the key: network unavailable']
  ]) {
    const env = makeEnv(serve({['GET ' + KEYURL]: respond}));
    await env.open();
    await env.click('esphome-settings-show-key');
    assert.equal(env.status(), expected); assert.equal(env.key(), '');
    assert.equal(env.el('esphome-settings-show-key').disabled, false);
  }
}

async function theKeyDisappearsWhenThePageIsLeft() {
  const env = makeEnv(serve());
  await env.open();
  const shown = async () => { await env.click('esphome-settings-show-key'); assert.equal(env.keyCopies(KEY), 1); };
  await shown();
  env.docListeners.visibilitychange();
  assert.equal(env.keyCopies(KEY), 1, 'a visible tab keeps the key');
  env.doc.hidden = true; env.docListeners.visibilitychange(); env.doc.hidden = false;
  assert.equal(env.keyCopies(KEY), 0); assert.equal(env.hasTimer(60000), false);
  await shown(); env.winListeners.pagehide(); assert.equal(env.keyCopies(KEY), 0);
  await shown(); env.winListeners.beforeunload(); assert.equal(env.keyCopies(KEY), 0);
  await shown(); env.context.closeESPHomeSettings();
  assert.equal(env.keyCopies(KEY), 0); assert.equal(env.timers.size, 0);
  assert.equal(env.el('esphome-settings-modal').style.display, 'none'); assert.ok(!env.el('esphome-settings-modal').classes.has('active'));
  await env.open();
  assert.equal(env.key(), '', 'reopening starts with the key hidden');
}

async function copyKeepsAHiddenKeyHidden() {
  const env = makeEnv(serve());
  await env.open();
  await env.click('esphome-settings-copy-key');
  assert.deepEqual(env.copied, [KEY]);
  assert.equal(env.status(), 'Key copied. Your clipboard keeps it until you copy something else.');
  assert.equal(env.keyCopies(KEY), 0, 'the key was not put on the page'); assert.equal(env.hasTimer(60000), false);
  await env.click('esphome-settings-show-key');
  await env.click('esphome-settings-copy-key');
  assert.deepEqual(env.copied, [KEY, KEY]);
  assert.equal(env.keyCopies(KEY), 1, 'a shown key stays shown and is not fetched again');
  assert.equal(env.requests.filter(request => request.url === KEYURL).length, 2);
}

async function copyWithoutAClipboardShowsTheKey() {
  const none = makeEnv(serve(), {clipboard: null});
  await none.open();
  await none.click('esphome-settings-copy-key');
  assert.ok(none.status().startsWith('Copying is not available on this connection'));
  assert.equal(none.keyCopies(KEY), 1); assert.equal(none.hasTimer(60000), true);
  const refused = makeEnv(serve(), {clipboard: {writeText: () => Promise.reject(new Error('denied'))}});
  await refused.open();
  await refused.click('esphome-settings-copy-key');
  assert.ok(refused.status().startsWith('The browser refused to copy'));
  assert.equal(refused.keyCopies(KEY), 1);
}

async function replacingTheKeyIsATwoClickButton() {
  const env = makeEnv(serve());
  await env.open();
  await env.click('esphome-settings-show-key');
  const button = env.el('esphome-settings-replace-key');
  assert.equal(button.textContent, 'Replace key');
  await env.click('esphome-settings-replace-key');
  assert.equal(env.posts().length, 0, 'the first click only arms the button');
  assert.equal(button.textContent, 'Click again to confirm'); assert.ok(button.classes.has('confirm'));
  assert.ok(env.status().includes('disconnects Home Assistant'));
  env.runTimers(3000);
  assert.equal(button.textContent, 'Replace key'); assert.ok(!button.classes.has('confirm'));
  await env.click('esphome-settings-replace-key');
  assert.equal(env.posts().length, 0, 'after expiry the next click arms again');
  const reads = env.requests.length;
  await env.click('esphome-settings-replace-key');
  assert.equal(env.posts().length, 1);
  const post = env.posts()[0];
  assert.equal(post.url, REGEN); assert.equal(post.options.headers['Content-Type'], 'application/json'); assert.equal(post.options.body, '{}');
  assert.equal(env.key(), KEY2); assert.equal(env.keyCopies(KEY), 0, 'the old key is gone'); assert.equal(env.keyCopies(KEY2), 1);
  assert.equal(env.status(), 'New key saved. 2 connections closed. Enter the new key in Home Assistant. It is hidden again after 60 seconds.');
  assert.equal(env.requests.length, reads + 2, 'one POST and one status read');
  assert.equal(button.textContent, 'Replace key'); assert.equal(env.hasTimer(60000), true);
  for (const [count, text] of [[1, '1 connection closed'], [0, '0 connections closed']]) {
    const other = makeEnv(serve({['POST ' + REGEN]: () => reply({success: true, message: 'New key saved', key: KEY2, disconnected: count})}));
    await other.open();
    await other.click('esphome-settings-replace-key'); await other.click('esphome-settings-replace-key');
    assert.ok(other.status().includes(text), other.status());
  }
}

async function failedReplaceShowsNoKey() {
  for (const [respond, expected] of [
    [() => reply('cannot write the key file', {status: 500}), 'Key not replaced: cannot write the key file'],
    [() => reply('', {status: 503}), 'Key not replaced: HTTP 503'],
    [() => Promise.reject(new Error('network unavailable')), 'Key not replaced: network unavailable'],
    [() => reply('not json'), 'A new key was saved, but the reply from the server could not be read. Use Show key to read it.'],
    [() => reply({success: true, key: 'short', disconnected: 0}), 'A new key was saved, but the reply from the server could not be read. Use Show key to read it.']
  ]) {
    const env = makeEnv(serve({['POST ' + REGEN]: respond}));
    await env.open();
    await env.click('esphome-settings-replace-key'); await env.click('esphome-settings-replace-key');
    assert.equal(env.status(), expected); assert.equal(env.key(), ''); assert.equal(env.posts().length, 1, 'no retries');
    assert.equal(env.el('esphome-settings-replace-key').disabled, false);
  }
}

async function aKeyThatArrivesTooLateIsDropped() {
  for (const how of ['close', 'hide']) {
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    const env = makeEnv(serve({['GET ' + KEYURL]: () => pending.then(() => reply({key: KEY}))}));
    await env.open();
    env.el('esphome-settings-show-key').listeners.click(); await settle();
    assert.equal(env.el('esphome-settings-show-key').disabled, true);
    if (how === 'close') env.context.closeESPHomeSettings();
    else { env.doc.hidden = true; env.docListeners.visibilitychange(); env.doc.hidden = false; }
    release(); await settle();
    assert.equal(env.keyCopies(KEY), 0, how); assert.equal(env.hasTimer(60000), false, how);
  }
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const env = makeEnv(serve({['POST ' + REGEN]: () => pending.then(() => reply({success: true, message: 'x', key: KEY2, disconnected: 0}))}));
  await env.open();
  await env.click('esphome-settings-replace-key');
  env.el('esphome-settings-replace-key').listeners.click(); await settle();
  env.doc.hidden = true; env.docListeners.visibilitychange(); env.doc.hidden = false;
  release(); await settle();
  assert.equal(env.keyCopies(KEY2), 0, 'a key that arrives after the page was hidden is not shown');
  assert.ok(env.status().includes('Use Show key to read it'));
}

async function pendingChangeBlocksASecondRequest() {
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const env = makeEnv(serve({['POST ' + SETTINGS]: () => pending.then(() => reply(off))}));
  await env.open();
  const box = env.el('esphome-settings-enabled');
  box.checked = false; box.listeners.change(); await settle();
  assert.equal(box.disabled, true);
  for (const id of ['show-key', 'copy-key', 'replace-key']) assert.equal(env.el('esphome-settings-' + id).disabled, true, id);
  box.checked = true; box.listeners.change(); await settle();
  await env.click('esphome-settings-show-key');
  assert.equal(env.posts().length, 1);
  assert.equal(env.requests.filter(request => request.url === KEYURL).length, 0);
  release(); await settle();
  assert.equal(env.line(), ''); assert.equal(box.disabled, false); assert.equal(box.checked, false);
}

async function refreshUpdatesTheStatus() {
  let current = on;
  const env = makeEnv(serve({['GET ' + STATUS]: () => reply(current)}));
  await env.open();
  current = {...on, clients: 0};
  await env.click('esphome-settings-refresh');
  assert.equal(env.text('esphome-settings-clients'), '0'); assert.equal(env.status(), 'Status refreshed.');
}

async function staleRepliesAreIgnored() {
  const pending = [];
  const env = makeEnv(() => new Promise(resolve => pending.push(resolve)));
  env.context.openESPHomeSettings(); env.context.closeESPHomeSettings(); env.context.openESPHomeSettings();
  await settle();
  assert.equal(pending.length, 2);
  const ok = data => ({ok: true, status: 200, json: () => Promise.resolve(data), text: () => Promise.resolve('')});
  pending[1](ok({...on, name: 'new'})); await settle();
  pending[0](ok({...on, name: 'old'})); await settle();
  assert.equal(env.text('esphome-settings-name'), 'new');
}

async function hostileTextIsShownAsText() {
  const env = makeEnv(serve({
    ['GET ' + STATUS]: () => reply({...on, name: hostile, discovery: hostile}),
    ['POST ' + SETTINGS]: () => reply(hostile, {status: 400})
  }));
  await env.open();
  assert.equal(env.text('esphome-settings-name'), hostile); assert.equal(env.text('esphome-settings-discovery'), hostile);
  await env.toggle(false);
  assert.equal(env.status(), 'Not changed: ' + hostile);
  const tags = [];
  (function walk(node) { tags.push(node.tagName); node.children.forEach(walk); })(env.body);
  assert.ok(!tags.includes('img')); assert.equal(env.context.pwned, undefined);
}

function pageHasTheButtonAndScriptOnce() {
  const tags = Array.from(indexHtml.matchAll(/<script src="([^"]+)"><\/script>/g)).map(match => match[1]);
  assert.equal(tags.filter(tag => tag === '/static/js/esphome-settings.js').length, 1);
  assert.ok(tags.indexOf('/static/js/esphome-settings.js') > tags.indexOf('/static/js/core.js'));
  assert.equal((indexHtml.match(/openESPHomeSettings\(\)/g) || []).length, 1);
  assert.ok(indexHtml.includes('title="ESPHome Settings"'));
}

function scriptBuildsDomWithoutHtmlStrings() {
  assert.doesNotMatch(script, /innerHTML|insertAdjacentHTML|outerHTML|document\.write|eval\(/);
  assert.doesNotMatch(script, /localStorage|sessionStorage|indexedDB/, 'the key is never stored');
}

const tests = [
  ['open loads the status and never shows the key', openLoadsStatusAndNeverShowsTheKey],
  ['state lines match the server', stateLinesMatchTheServer],
  ['failed loads are shown plainly', failedLoadsAreShownPlainly],
  ['turning on posts once and re-checks once', turningOnPostsOnceAndRechecksOnce],
  ['turning off posts and forgets the key', turningOffPostsAndForgetsTheKey],
  ['a failed change reverts the checkbox', failedChangeRevertsTheCheckbox],
  ['show and hide the key', showAndHideTheKey],
  ['failed key reads show no key', failedKeyReadsShowNoKey],
  ['the key disappears when the page is left', theKeyDisappearsWhenThePageIsLeft],
  ['copy keeps a hidden key hidden', copyKeepsAHiddenKeyHidden],
  ['copy without a clipboard shows the key', copyWithoutAClipboardShowsTheKey],
  ['replacing the key is a two-click button', replacingTheKeyIsATwoClickButton],
  ['a failed replace shows no key', failedReplaceShowsNoKey],
  ['a key that arrives too late is dropped', aKeyThatArrivesTooLateIsDropped],
  ['a pending change blocks a second request', pendingChangeBlocksASecondRequest],
  ['refresh updates the status', refreshUpdatesTheStatus],
  ['stale replies are ignored', staleRepliesAreIgnored],
  ['hostile text is shown as text', hostileTextIsShownAsText],
  ['page has the button and the script once', pageHasTheButtonAndScriptOnce],
  ['script builds DOM without HTML strings and stores nothing', scriptBuildsDomWithoutHtmlStrings]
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
