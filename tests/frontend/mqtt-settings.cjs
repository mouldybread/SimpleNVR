'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'mqtt-settings.js'), 'utf8');
const dialogs = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'dialogs.js'), 'utf8');
const indexHtml = fs.readFileSync(path.join(root, 'web', 'templates', 'index.html'), 'utf8');
const ENDPOINT = '/api/mqtt/settings';
const saved = {enabled: true, broker: 'tcp://broker.local:1883', username: 'nvr', password_set: true, topic_prefix: 'camera', default_duration_seconds: 30, subscription: 'camera/+/event', connected: true};
const hostile = '<img src=x onerror="globalThis.pwned=1">';

class El {
  constructor(tag) {
    this.tagName = tag; this.children = []; this.parentNode = null; this.style = {}; this.listeners = {};
    this.id = ''; this.className = ''; this.textContent = ''; this.value = ''; this.checked = false; this.disabled = false;
    this.attrs = {}; this.classes = new Set();
    this.classList = {add: name => this.classes.add(name), remove: name => this.classes.delete(name)};
  }
  get lastChild() { return this.children[this.children.length - 1]; }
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

function makeEnv(respond) {
  const body = new El('body'), timers = new Map(), requests = [];
  let nextTimer = 0;
  const context = vm.createContext({
    console,
    document: {body, createElement: tag => new El(tag), getElementById: id => body.find(id)},
    fetch(url, options) { requests.push({url, options}); return respond(url, options); },
    setTimeout(fn, delay) { const id = ++nextTimer; timers.set(id, {fn, delay}); return id; },
    clearTimeout(id) { timers.delete(id); }
  });
  vm.runInContext(dialogs, context, {filename: 'dialogs.js'});
  vm.runInContext(script, context, {filename: 'mqtt-settings.js'});
  const env = {
    body, context, requests, timers,
    el: id => body.find(id),
    async open() { context.openMQTTSettings(); await settle(); },
    async click(id) { env.el(id).listeners.click(); await settle(); },
    runTimers(delay) { for (const [id, timer] of [...timers]) if (timer.delay === delay) { timers.delete(id); timer.fn(); } },
    status: () => env.el('mqtt-settings-status').textContent,
    connection: () => env.el('mqtt-settings-connection').textContent,
    posts: () => requests.filter(request => isPost(request.options)),
    lastBody: () => JSON.parse(env.posts().at(-1).options.body)
  };
  return env;
}
const serve = (post, get = saved) => (url, options) => reply(isPost(options) ? post : get);

async function openLoadsSettingsAndNeverShowsAPassword() {
  const env = makeEnv(() => reply(saved));
  await env.open();
  assert.equal(env.requests.length, 1);
  assert.equal(env.requests[0].url, ENDPOINT); assert.equal(env.requests[0].options.cache, 'no-store'); assert.ok(!isPost(env.requests[0].options));
  assert.equal(env.el('mqtt-settings-enabled').checked, true);
  assert.equal(env.el('mqtt-settings-broker').value, saved.broker);
  assert.equal(env.el('mqtt-settings-username').value, 'nvr');
  assert.equal(env.el('mqtt-settings-topic-prefix').value, 'camera');
  assert.equal(env.el('mqtt-settings-duration').value, '30');
  assert.equal(env.el('mqtt-settings-password').value, '');
  assert.equal(env.el('mqtt-settings-password').type, 'password');
  assert.equal(env.el('mqtt-settings-password').autocomplete, 'new-password');
  assert.equal(env.el('mqtt-settings-password-state').textContent, 'A password is saved. Leave the box empty to keep it.');
  assert.equal(env.connection(), 'Connected to the broker.');
  assert.equal(env.status(), '');
  const hint = env.el('mqtt-settings-topic-hint').textContent;
  assert.ok(hint.includes('camera/+/event')); assert.ok(hint.includes('camera/<camera name>/event'));
  const modal = env.el('mqtt-settings-modal');
  assert.equal(modal.style.display, 'block'); assert.ok(modal.classes.has('active'));
  await env.open();
  assert.equal(env.body.children.filter(child => child.id === 'mqtt-settings-modal').length, 1, 'reopening must not duplicate the modal');
}

async function layoutIsCompactWithButtonsAlwaysVisible() {
  const env = makeEnv(() => reply(saved));
  await env.open();
  const all = [];
  (function walk(node) { all.push(node); node.children.forEach(walk); })(env.el('mqtt-settings-modal'));
  assert.equal(all.filter(node => node.tagName === 'input' && node.type === 'checkbox').length, 1, 'only Enabled is a checkbox');
  assert.equal(env.el('mqtt-settings-clear-password').tagName, 'button');
  assert.equal(env.el('mqtt-settings-username').parentNode.parentNode, env.el('mqtt-settings-password').parentNode.parentNode, 'username and password share a row');
  assert.equal(env.el('mqtt-settings-topic-prefix').parentNode.parentNode, env.el('mqtt-settings-duration').parentNode.parentNode.parentNode, 'prefix and length share a row');
  const footer = env.el('mqtt-settings-footer');
  assert.equal(env.el('mqtt-settings-save').parentNode, footer); assert.equal(env.el('mqtt-settings-refresh').parentNode, footer);
  const inside = (node, ancestor) => { for (let n = node; n; n = n.parentNode) if (n === ancestor) return true; return false; };
  assert.ok(!inside(footer, env.el('mqtt-settings-body')), 'the buttons stay outside the scrolling body');
  assert.ok(env.el('mqtt-settings-modal').children[0].children.includes(footer), 'the footer belongs to the dialog frame');
  assert.equal(env.el('mqtt-settings-clear-password').hidden, false, 'clearing is offered for a saved password');
  const none = makeEnv(() => reply({...saved, password_set: false}));
  await none.open();
  assert.equal(none.el('mqtt-settings-clear-password').hidden, true, 'and hidden without one');
}

async function topicHintFollowsThePrefix() {
  const env = makeEnv(() => reply(saved));
  await env.open();
  env.el('mqtt-settings-topic-prefix').value = 'home';
  env.el('mqtt-settings-topic-prefix').listeners.input();
  assert.ok(env.el('mqtt-settings-topic-hint').textContent.includes('home/+/event'));
  env.el('mqtt-settings-topic-prefix').value = '  ';
  env.el('mqtt-settings-topic-prefix').listeners.input();
  assert.ok(env.el('mqtt-settings-topic-hint').textContent.includes('<prefix>/+/event'));
}

async function connectionLineMatchesTheState() {
  const cases = [
    [{...saved, enabled: false, connected: false}, ''],
    [saved, 'Connected to the broker.'],
    [{...saved, subscription_status: 'pending', subscribed: false}, 'Connected. Waiting for the event subscription.'],
    [{...saved, subscription_status: 'subscribed', subscribed: true}, 'Connected and subscribed to events.'],
    [{...saved, subscription_status: 'refused', subscribed: false}, 'Connected, but the broker refused the event subscription. Check topic permissions.'],
    [{...saved, subscription_status: 'failed', subscribed: false}, 'Connected, but the event subscription failed. Check the server log.'],
    [{...saved, connected: false}, 'Not connected. Check the broker address, credentials and the server log.']
  ];
  for (const [data, expected] of cases) {
    const env = makeEnv(() => reply(data));
    await env.open();
    assert.equal(env.connection(), expected);
  }
  const env = makeEnv(() => reply({...saved, password_set: false}));
  await env.open();
  assert.equal(env.el('mqtt-settings-password-state').textContent, 'No password is saved.');
}

async function failedLoadsAreShownPlainly() {
  for (const [respond, expected] of [
    [() => reply('nope', {status: 500}), 'Unable to load MQTT settings: HTTP 500'],
    [() => reply({}), 'Unable to load MQTT settings: Unexpected response from the server'],
    [() => reply({...saved, enabled: 'yes'}), 'Unable to load MQTT settings: Unexpected response from the server'],
    [() => Promise.reject(new Error('network unavailable')), 'Unable to load MQTT settings: network unavailable']
  ]) {
    const env = makeEnv(respond);
    await env.open();
    assert.equal(env.status(), expected);
    assert.equal(env.requests.length, 1, 'no retries');
    assert.equal(env.el('mqtt-settings-clear-password').disabled, true, 'nothing to clear until settings load');
  }
}

async function blankPasswordKeepsTheSavedOne() {
  const env = makeEnv(serve(saved));
  await env.open();
  await env.click('mqtt-settings-save');
  assert.equal(env.posts().length, 1);
  const post = env.posts()[0];
  assert.equal(post.url, ENDPOINT); assert.equal(post.options.headers['Content-Type'], 'application/json');
  assert.deepEqual(env.lastBody(), {enabled: true, broker: saved.broker, username: 'nvr', password: '', topic_prefix: 'camera', default_duration_seconds: 30, clear_password: false});
}

async function typedPasswordIsSentOnceAndEmptied() {
  const env = makeEnv(serve({...saved, broker: 'ssl://other:8883'}));
  await env.open();
  env.el('mqtt-settings-broker').value = '  ssl://other:8883  ';
  env.el('mqtt-settings-password').value = 'new-secret';
  await env.click('mqtt-settings-save');
  const body = env.lastBody();
  assert.equal(body.password, 'new-secret'); assert.equal(body.clear_password, false); assert.equal(body.broker, 'ssl://other:8883');
  assert.equal(env.el('mqtt-settings-password').value, '');
  assert.equal(env.el('mqtt-settings-broker').value, 'ssl://other:8883');
  assert.ok(!JSON.stringify(env.body, (key, value) => key === 'parentNode' || key === 'classList' ? undefined : value).includes('new-secret'), 'the password must not appear anywhere in the page');
}

async function clearPasswordIsATwoClickButton() {
  const env = makeEnv(serve({...saved, password_set: false}));
  await env.open();
  const button = env.el('mqtt-settings-clear-password');
  assert.equal(button.textContent, 'Clear saved password'); assert.equal(button.disabled, false);
  env.el('mqtt-settings-broker').value = 'tcp://unsaved:1883';
  env.el('mqtt-settings-password').value = 'typed';
  await env.click('mqtt-settings-clear-password');
  assert.equal(env.posts().length, 0, 'the first click only arms the button');
  assert.equal(button.textContent, 'Click again to confirm'); assert.ok(button.classes.has('confirm'));
  await env.click('mqtt-settings-clear-password');
  assert.equal(env.posts().length, 1);
  assert.deepEqual(env.lastBody(), {enabled: true, broker: saved.broker, username: 'nvr', password: '', topic_prefix: 'camera', default_duration_seconds: 30, clear_password: true}, 'it sends the saved values, not the unsaved edit');
  assert.equal(env.el('mqtt-settings-password').value, '', 'a typed password is dropped');
  assert.equal(env.el('mqtt-settings-broker').value, 'tcp://unsaved:1883', 'unsaved edits are kept');
  assert.equal(env.el('mqtt-settings-password-state').textContent, 'No password is saved.');
  assert.equal(env.status(), 'Password cleared. Checking the connection...');
  assert.equal(button.disabled, true); assert.equal(button.textContent, 'Clear saved password'); assert.ok(!button.classes.has('confirm'));
}

async function armedButtonExpiresAndNeedsASavedPassword() {
  const env = makeEnv(serve(saved));
  await env.open();
  const button = env.el('mqtt-settings-clear-password');
  await env.click('mqtt-settings-clear-password');
  assert.equal(button.textContent, 'Click again to confirm');
  env.runTimers(3000);
  assert.equal(button.textContent, 'Clear saved password'); assert.ok(!button.classes.has('confirm'));
  await env.click('mqtt-settings-clear-password');
  assert.equal(env.posts().length, 0, 'after expiry the next click arms again');
  const none = makeEnv(serve(saved, {...saved, password_set: false}));
  await none.open();
  assert.equal(none.el('mqtt-settings-clear-password').disabled, true);
  await none.click('mqtt-settings-clear-password'); await none.click('mqtt-settings-clear-password');
  assert.equal(none.posts().length, 0, 'nothing to clear');
}

async function failedClearKeepsTheSavedState() {
  const env = makeEnv((url, options) => isPost(options) ? reply('', {status: 500}) : reply(saved));
  await env.open();
  await env.click('mqtt-settings-clear-password'); await env.click('mqtt-settings-clear-password');
  assert.equal(env.posts().length, 1);
  assert.equal(env.status(), 'Not cleared: HTTP 500');
  assert.equal(env.el('mqtt-settings-password-state').textContent, 'A password is saved. Leave the box empty to keep it.');
  assert.equal(env.el('mqtt-settings-clear-password').disabled, false);
  assert.equal(env.el('mqtt-settings-save').disabled, false);
}

async function invalidInputIsNeverSent() {
  for (const value of ['', ' ', '0', '3601', '1.5', 'abc', '-1', '1e2', '+5', '3600.0']) {
    const env = makeEnv(serve(saved));
    await env.open();
    env.el('mqtt-settings-duration').value = value;
    await env.click('mqtt-settings-save');
    assert.equal(env.posts().length, 0, 'no request for ' + JSON.stringify(value));
    assert.ok(env.status().startsWith('Default duration'), env.status());
    assert.equal(env.el('mqtt-settings-save').disabled, false);
  }
  for (const value of ['1', '3600', ' 45 ']) {
    const env = makeEnv(serve(saved));
    await env.open();
    env.el('mqtt-settings-duration').value = value;
    await env.click('mqtt-settings-save');
    assert.equal(env.lastBody().default_duration_seconds, Number(value.trim()));
  }
  let env = makeEnv(serve(saved));
  await env.open();
  env.el('mqtt-settings-broker').value = '  ';
  await env.click('mqtt-settings-save');
  assert.equal(env.posts().length, 0); assert.equal(env.status(), 'Enter the broker address, or turn off Log events from MQTT.');
  env.el('mqtt-settings-enabled').checked = false;
  await env.click('mqtt-settings-save');
  assert.equal(env.posts().length, 1, 'a disabled configuration may have no broker');
  env = makeEnv(serve(saved));
  await env.open();
  env.el('mqtt-settings-topic-prefix').value = ' ';
  await env.click('mqtt-settings-save');
  assert.equal(env.posts().length, 0); assert.equal(env.status(), 'Enter a topic prefix, for example camera.');
}

async function failedSavesShowTheServerTextAndEmptyThePassword() {
  for (const [respond, expected] of [
    [() => reply('broker scheme must be tcp, ssl, tls, mqtt or mqtts', {status: 400}), 'Not saved: broker scheme must be tcp, ssl, tls, mqtt or mqtts'],
    [() => reply('', {status: 500}), 'Not saved: HTTP 500'],
    [() => Promise.reject(new Error('network unavailable')), 'Not saved: network unavailable']
  ]) {
    const env = makeEnv((url, options) => isPost(options) ? respond() : reply(saved));
    await env.open();
    env.el('mqtt-settings-password').value = 'typed';
    await env.click('mqtt-settings-save');
    assert.equal(env.status(), expected);
    assert.equal(env.el('mqtt-settings-password').value, '', 'a password that was sent is not kept');
    assert.equal(env.el('mqtt-settings-save').disabled, false);
    assert.equal(env.posts().length, 1, 'no retries');
  }
  const env = makeEnv((url, options) => isPost(options) ? reply('x'.repeat(1000), {status: 400}) : reply(saved));
  await env.open(); await env.click('mqtt-settings-save');
  assert.equal(env.status(), 'Not saved: ' + 'x'.repeat(300));
  const odd = makeEnv((url, options) => isPost(options) ? reply('ok but not json') : reply(saved));
  await odd.open(); odd.el('mqtt-settings-password').value = 'typed'; await odd.click('mqtt-settings-save');
  assert.ok(odd.status().startsWith('Saved, but the reply from the server could not be read')); assert.equal(odd.el('mqtt-settings-password').value, '');
}

async function pendingSaveBlocksASecondRequest() {
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const env = makeEnv((url, options) => isPost(options) ? pending.then(() => reply(saved)) : reply(saved));
  await env.open();
  env.el('mqtt-settings-save').listeners.click();
  env.el('mqtt-settings-save').listeners.click();
  await settle();
  assert.equal(env.posts().length, 1); assert.equal(env.el('mqtt-settings-save').disabled, true);
  assert.equal(env.el('mqtt-settings-clear-password').disabled, true, 'clear waits for the pending save');
  release(); await settle();
  assert.equal(env.posts().length, 1); assert.equal(env.el('mqtt-settings-save').disabled, false);
  assert.equal(env.el('mqtt-settings-clear-password').disabled, false);
}

async function connectingIsRecheckedOnceAfterASave() {
  let connected = false;
  const env = makeEnv((url, options) => isPost(options) ? reply({...saved, connected: false}) : reply({...saved, connected}));
  await env.open();
  await env.click('mqtt-settings-save');
  assert.equal(env.connection(), 'Connecting...'); assert.equal(env.status(), 'Saved. Checking the connection...');
  assert.equal([...env.timers.values()].filter(timer => timer.delay === 3000).length, 1);
  const reads = env.requests.length;
  connected = true;
  env.runTimers(3000); await settle();
  assert.equal(env.requests.length, reads + 1);
  assert.equal(env.connection(), 'Connected to the broker.'); assert.equal(env.status(), '');
  assert.equal(env.timers.size, 0, 'only one re-check');
}

async function closingCancelsTimersAndEmptiesTheSecrets() {
  const env = makeEnv(serve({...saved, connected: false}));
  await env.open();
  await env.click('mqtt-settings-save');
  assert.equal(env.timers.size, 1);
  env.el('mqtt-settings-password').value = 'typed';
  await env.click('mqtt-settings-clear-password');
  assert.equal(env.timers.size, 2, 'the armed button has its own timer');
  env.context.closeMQTTSettings();
  assert.equal(env.timers.size, 0);
  assert.equal(env.el('mqtt-settings-password').value, '');
  assert.equal(env.el('mqtt-settings-clear-password').textContent, 'Clear saved password');
  assert.equal(env.el('mqtt-settings-modal').style.display, 'none'); assert.ok(!env.el('mqtt-settings-modal').classes.has('active'));
  const reads = env.requests.length;
  env.runTimers(3000); await settle();
  assert.equal(env.requests.length, reads, 'no request after close');
  assert.equal(env.posts().length, 1, 'closing never sends a clear');
}

async function refreshUpdatesOnlyTheConnectionLine() {
  let connected = false;
  const env = makeEnv(() => reply({...saved, connected}));
  await env.open();
  assert.ok(env.connection().startsWith('Not connected'));
  env.el('mqtt-settings-broker').value = 'tcp://unsaved:1883';
  connected = true;
  await env.click('mqtt-settings-refresh');
  assert.equal(env.connection(), 'Connected to the broker.'); assert.equal(env.status(), 'Status refreshed.');
  assert.equal(env.el('mqtt-settings-broker').value, 'tcp://unsaved:1883', 'unsaved edits survive a refresh');
}

async function staleRepliesAreIgnored() {
  const pending = [];
  const env = makeEnv(() => new Promise(resolve => pending.push(resolve)));
  env.context.openMQTTSettings(); env.context.closeMQTTSettings(); env.context.openMQTTSettings();
  await settle();
  assert.equal(pending.length, 2);
  const ok = data => ({ok: true, status: 200, json: () => Promise.resolve(data), text: () => Promise.resolve('')});
  pending[1](ok({...saved, broker: 'tcp://new:1883'})); await settle();
  pending[0](ok({...saved, broker: 'tcp://old:1883'})); await settle();
  assert.equal(env.el('mqtt-settings-broker').value, 'tcp://new:1883');
}

async function aSaveFinishingAfterCloseChangesNothing() {
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const env = makeEnv((url, options) => isPost(options) ? pending.then(() => reply(saved)) : reply(saved));
  await env.open();
  env.el('mqtt-settings-broker').value = 'tcp://edited:1883';
  env.el('mqtt-settings-save').listeners.click(); await settle();
  env.context.closeMQTTSettings();
  release(); await settle();
  assert.equal(env.el('mqtt-settings-save').disabled, false);
  assert.equal(env.timers.size, 0, 'no re-check scheduled for a closed modal');
  assert.equal(env.el('mqtt-settings-broker').value, 'tcp://edited:1883');
}

async function hostileTextIsShownAsText() {
  const env = makeEnv((url, options) => isPost(options) ? reply(hostile, {status: 400}) : reply({...saved, broker: hostile, username: hostile, topic_prefix: hostile}));
  await env.open();
  assert.equal(env.el('mqtt-settings-broker').value, hostile);
  assert.ok(env.el('mqtt-settings-topic-hint').textContent.includes(hostile));
  await env.click('mqtt-settings-save');
  assert.equal(env.status(), 'Not saved: ' + hostile);
  const tags = [];
  (function walk(node) { tags.push(node.tagName); node.children.forEach(walk); })(env.body);
  assert.ok(!tags.includes('img')); assert.equal(env.context.pwned, undefined);
}

function pageHasTheButtonAndScriptOnce() {
  const tags = Array.from(indexHtml.matchAll(/<script src="([^"]+)"><\/script>/g)).map(match => match[1]);
  assert.equal(tags.filter(tag => tag === '/static/js/mqtt-settings.js').length, 1);
  assert.ok(tags.indexOf('/static/js/mqtt-settings.js') > tags.indexOf('/static/js/core.js'));
  assert.equal((indexHtml.match(/openMQTTSettings\(\)/g) || []).length, 1);
  assert.ok(indexHtml.includes('title="MQTT Settings"'));
}

function scriptBuildsDomWithoutHtmlStrings() {
  assert.doesNotMatch(script, /innerHTML|insertAdjacentHTML|outerHTML|document\.write|eval\(/);
}

const tests = [
  ['open loads settings and never shows a password', openLoadsSettingsAndNeverShowsAPassword],
  ['layout is compact with the buttons always visible', layoutIsCompactWithButtonsAlwaysVisible],
  ['topic hint follows the prefix', topicHintFollowsThePrefix],
  ['connection line matches the state', connectionLineMatchesTheState],
  ['failed loads are shown plainly', failedLoadsAreShownPlainly],
  ['blank password keeps the saved one', blankPasswordKeepsTheSavedOne],
  ['typed password is sent once and emptied', typedPasswordIsSentOnceAndEmptied],
  ['clear password is a two-click button', clearPasswordIsATwoClickButton],
  ['armed button expires and needs a saved password', armedButtonExpiresAndNeedsASavedPassword],
  ['failed clear keeps the saved state', failedClearKeepsTheSavedState],
  ['invalid input is never sent', invalidInputIsNeverSent],
  ['failed saves show the server text and empty the password', failedSavesShowTheServerTextAndEmptyThePassword],
  ['pending save blocks a second request', pendingSaveBlocksASecondRequest],
  ['connecting is re-checked once after a save', connectingIsRecheckedOnceAfterASave],
  ['closing cancels timers and empties the secrets', closingCancelsTimersAndEmptiesTheSecrets],
  ['refresh updates only the connection line', refreshUpdatesOnlyTheConnectionLine],
  ['stale replies are ignored', staleRepliesAreIgnored],
  ['a save finishing after close changes nothing', aSaveFinishingAfterCloseChangesNothing],
  ['hostile text is shown as text', hostileTextIsShownAsText],
  ['page has the button and the script once', pageHasTheButtonAndScriptOnce],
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
