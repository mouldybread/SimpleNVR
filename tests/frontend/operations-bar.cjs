'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');
const read = name => fs.readFileSync(name, 'utf8');
const source = read('web/static/js/operations.js');
const settle = () => new Promise(resolve => setImmediate(resolve));
const op = (delta = {}) => ({ id: 'a', title: 'Removing all cameras', state: 'running', detail: 'HALL: 12 files deleted', done: 1, total: 4, ...delta });

class Node {
    constructor(tag) { this.tag = tag; this.children = []; this.dataset = {}; this.attrs = {}; this.text = ''; this.listeners = {}; this.hidden = false; }
    set textContent(value) { this.text = String(value); }
    get textContent() { return this.text + this.children.map(child => child.textContent).join('|'); }
    set innerHTML(_) { throw new Error('HTML insertion is forbidden'); }
    append(...nodes) { for (const node of nodes) { node.parent = this; this.children.push(node); } }
    replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
    remove() { this.parent.children = this.parent.children.filter(child => child !== this); }
    setAttribute(name, value) { this.attrs[name] = value; }
    addEventListener(name, fn) { this.listeners[name] = fn; }
    find(tag) { for (const child of this.children) { const hit = child.tag === tag ? child : child.find(tag); if (hit) return hit; } return null; }
}
function harness(stored = {}) {
    const bar = new Node('div'); bar.hidden = true;
    const timers = new Map(), events = {}, state = { answer: [], fail: false, calls: 0, now: 1000 }; let next = 0;
    const document = {
        hidden: false, createElement: tag => new Node(tag), addEventListener(name, fn) { events[name] = fn; },
        getElementById: id => id === 'operations-bar' ? bar : null,
        querySelector: () => bar.children.find(row => row.className.includes('running')) || null
    };
    const c = vm.createContext({
        document, localStorage: { getItem: key => stored[key] ?? null, setItem(key, value) { if (stored.full) throw new Error('full'); stored[key] = value; } }, Date: { now: () => state.now },
        setTimeout(fn, delay) { timers.set(++next, { fn, delay }); return next; }, clearTimeout: id => timers.delete(id),
        fetch(url, init) {
            state.calls++; assert.equal(url, '/api/operations'); assert.equal(init.headers['X-SimpleNVR-Background'], '1');
            return state.fail ? Promise.reject(new Error('offline')) : Promise.resolve({ ok: true, json: async () => ({ operations: state.answer }) });
        }
    });
    vm.runInContext(source, c);
    return { bar, c, state, timers, events, document,
        delays: () => [...timers.values()].map(timer => timer.delay),
        async flush(delay) { for (const [id, timer] of [...timers]) if (timer.delay === delay) { timers.delete(id); timer.fn(); } await settle(); } };
}

test('idle page asks once and does not keep asking', async () => {
    const h = harness(); h.events.DOMContentLoaded(); await settle();
    assert.equal(h.state.calls, 1); assert.equal(h.bar.hidden, true); assert.deepEqual(h.delays(), []);
});
test('running operation is shown with its progress and followed until it ends', async () => {
    const h = harness(); h.state.answer = [op()]; h.events.DOMContentLoaded(); await settle();
    assert.equal(h.bar.hidden, false); assert.equal(h.bar.children[0].textContent, 'Removing all cameras (2 of 4)|HALL: 12 files deleted|');
    const progress = h.bar.find('progress'); assert.equal(progress.max, 4); assert.equal(progress.value, 1); assert.equal(h.bar.find('button'), null);
    h.state.answer = [op({ state: 'done', detail: 'Removed 4 cameras.' })]; await h.flush(1000);
    assert.equal(h.bar.find('progress'), null); assert.deepEqual(h.delays(), [10000]);
    await h.flush(10000); assert.equal(h.bar.hidden, true);
});
for (const total of [0, 4]) test('nothing finished yet shows an open-ended bar, total ' + total, async () => {
    const h = harness(); h.state.answer = [op({ total, done: 0 })]; h.events.DOMContentLoaded(); await settle();
    assert.equal(h.bar.find('progress').value, undefined);
});
test('a new operation replaces earlier successes but not problems', async () => {
    const h = harness(); h.state.answer = [op({ id: 'x', state: 'done' }), op({ id: 'y', state: 'warning' }), op()]; h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(h.bar.children.map(row => row.dataset.id), ['y', 'a']);
});
for (const state of ['warning', 'error']) test(state + ' stays until it is closed and does not return', async () => {
    const h = harness(); h.state.answer = [op({ state, detail: '<img src=x>' })]; h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(h.delays(), []); assert.equal(h.bar.children[0].className, 'operation ' + state);
    h.bar.find('button').listeners.click(); assert.equal(h.bar.hidden, true);
    h.events.visibilitychange(); await settle(); assert.equal(h.bar.hidden, true);
});
test('a reload does not bring back what was shown or closed, but shows new outcomes', async () => {
    const stored = {}, first = harness(stored), list = [op({ id: 'p', state: 'warning' }), op({ id: 'q', state: 'error' }), op({ id: 'd', state: 'done' })];
    first.state.answer = list; first.events.DOMContentLoaded(); await settle();
    first.bar.children[0].find('button').listeners.click();
    const second = harness(stored); second.state.answer = [...list, op({ id: 'n', state: 'done' })]; second.events.DOMContentLoaded(); await settle();
    assert.deepEqual(second.bar.children.map(row => row.dataset.id), ['q', 'n'], 'an open problem stays, the new outcome appears');
});
test('a browser that saw none of them shows only the newest success', async () => {
    const h = harness(); h.state.answer = ['1', '2', '3'].map(id => op({ id, state: 'done' })); h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(h.bar.children.map(row => row.dataset.id), ['3']);
});
test('an outcome that arrives while the page is hidden waits until it is seen', async () => {
    const stored = {}, h = harness(stored); h.document.hidden = true; h.state.answer = [op({ state: 'done' })]; h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(stored, {}); assert.deepEqual(h.delays(), []);
    h.document.hidden = false; h.events.visibilitychange(); await settle(); assert.deepEqual(h.delays(), [10000]); assert.equal(h.bar.hidden, false);
});
test('damaged or full storage does not stop the bar', async () => {
    for (const stored of [{ 'simplenvr-operations-seen': '{oops' }, { 'simplenvr-operations-seen': '5' }, { full: true }]) {
        const h = harness(stored); h.state.answer = [op({ state: 'error' })]; h.events.DOMContentLoaded(); await settle();
        assert.equal(h.bar.hidden, false); h.bar.find('button').listeners.click(); assert.equal(h.bar.hidden, true);
    }
});
test('an open page reloads once when an operation it saw has ended', async () => {
    const h = harness(); let reloads = 0; h.c.reloadCameraListsOnce = () => { reloads++; };
    h.state.answer = [op()]; h.events.DOMContentLoaded(); await settle(); assert.equal(reloads, 0);
    h.state.answer = []; await h.flush(1000); assert.equal(reloads, 1);
    h.events.visibilitychange(); await settle(); assert.equal(reloads, 1);
});
test('a new request is looked for during a few seconds', async () => {
    const h = harness(); h.c.watchOperations(); await settle(); assert.deepEqual(h.delays(), [1000]);
    h.state.now += 5000; await h.flush(1000); assert.deepEqual(h.delays(), []);
});
test('a lost connection keeps the running operation on screen and tries again', async () => {
    const h = harness(); h.state.answer = [op()]; h.events.DOMContentLoaded(); await settle();
    h.state.fail = true; await h.flush(1000); assert.equal(h.bar.hidden, false); assert.deepEqual(h.delays(), [1000]);
});
test('a hidden page stops asking and catches up when it is shown', async () => {
    const h = harness(); h.state.answer = [op()]; h.document.hidden = true; h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(h.delays(), []); h.document.hidden = false; h.events.visibilitychange(); await settle(); assert.deepEqual(h.delays(), [1000]);
});
// The error of a failed Remove All Cameras was drawn behind its own dialog.
test('messages are drawn above every dialog', () => {
    const html = read('web/templates/index.html'), css = read('web/static/style.css');
    const notices = Number(css.match(/#notices \{[^}]*z-index: (\d+);/)[1]);
    const layers = [...(html + css + read('web/static/js/modals.js')).matchAll(/z-index:\s*(\d+)/g)].map(match => Number(match[1])).filter(layer => layer !== notices);
    assert.ok(notices > Math.max(...layers), `${notices} against ${Math.max(...layers)}`);
    assert.match(html, /<div id="notices"><div id="operations-bar"[^>]*><\/div><div id="toast-container"><\/div><\/div>/);
});
