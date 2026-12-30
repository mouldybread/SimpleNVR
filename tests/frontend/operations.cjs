'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');
const read = name => fs.readFileSync(name, 'utf8');
const source = read('web/static/js/operations.js');
const settle = () => new Promise(resolve => setImmediate(resolve));
const op = (delta = {}) => ({ id: 'a', title: 'Removing all cameras', state: 'running', detail: 'HALL: 12 files deleted', done: 1, total: 4, ...delta });

function harness(stored = {}) {
    const notices = new Map(), timers = new Map(), events = {}, state = { answer: [], fail: false, calls: 0, now: 1000 }; let next = 0;
    const document = { hidden: false, addEventListener(name, fn) { events[name] = fn; } };
    const c = vm.createContext({
        document, localStorage: { getItem: key => stored[key] ?? null, setItem(key, value) { if (stored.full) throw new Error('full'); stored[key] = value; } }, Date: { now: () => state.now },
        putNotice: notice => notices.set(notice.id, notice), removeNotice: id => notices.delete(id),
        setTimeout(fn, delay) { timers.set(++next, { fn, delay }); return next; }, clearTimeout: id => timers.delete(id),
        fetch(url, init) {
            state.calls++; assert.equal(url, '/api/operations'); assert.equal(init.headers['X-SimpleNVR-Background'], '1');
            return state.fail ? Promise.reject(new Error('offline')) : Promise.resolve({ ok: true, json: async () => ({ operations: state.answer }) });
        }
    });
    vm.runInContext(source, c);
    return { c, state, timers, events, document, notices, ids: () => [...notices.keys()],
        delays: () => [...timers.values()].map(timer => timer.delay),
        async load(answer) { state.answer = answer; events.DOMContentLoaded(); await settle(); },
        async flush(delay) { for (const [id, timer] of [...timers]) if (timer.delay === delay) { timers.delete(id); timer.fn(); } await settle(); } };
}

test('idle page asks once and does not keep asking', async () => {
    const h = harness(); await h.load([]);
    assert.equal(h.state.calls, 1); assert.deepEqual(h.ids(), []); assert.deepEqual(h.delays(), []);
});
test('running operation is shown with its progress and followed until it ends', async () => {
    const h = harness(); await h.load([op()]);
    assert.deepEqual({ ...h.notices.get('op-a'), progress: { ...h.notices.get('op-a').progress } }, { id: 'op-a', level: 'running', title: 'Removing all cameras (2 of 4)', detail: 'HALL: 12 files deleted', progress: { max: 4, value: 1 } });
    h.state.answer = [op({ state: 'done', detail: 'Removed 4 cameras.' })]; await h.flush(1000);
    assert.deepEqual({ ...h.notices.get('op-a') }, { id: 'op-a', level: 'success', title: 'Removing all cameras', detail: 'Removed 4 cameras.' }); assert.deepEqual(h.delays(), []);
});
for (const total of [0, 4]) test('nothing finished yet shows an open-ended bar, total ' + total, async () => {
    const h = harness(); await h.load([op({ total, done: 0 })]); assert.equal(h.notices.get('op-a').progress, null);
});
test('an operation that vanishes was reported by its own request', async () => {
    const h = harness(); await h.load([op()]); h.state.answer = []; await h.flush(1000); assert.deepEqual(h.ids(), []);
});
test('a reload does not bring back what was shown, but shows new outcomes', async () => {
    const stored = {}, list = [op({ id: 'p', state: 'warning' }), op({ id: 'q', state: 'error' }), op({ id: 'd', state: 'done' })];
    const first = harness(stored); await first.load(list);
    assert.deepEqual([...first.notices.values()].map(notice => notice.level), ['warning', 'error', 'success']);
    const second = harness(stored); await second.load([...list, op({ id: 'n', state: 'done' })]); assert.deepEqual(second.ids(), ['op-n'], 'open problems are kept by the list itself');
});
test('a page that has just been opened shows of the successes only the newest', async () => {
    const h = harness(); await h.load(['1', '2', '3'].map(id => op({ id, state: 'done' }))); assert.deepEqual(h.ids(), ['op-3']);
    h.notices.clear(); h.events.visibilitychange(); await settle(); assert.deepEqual(h.ids(), []);
});
test('an outcome another tab has already shown still ends the running one here', async () => {
    const stored = {}, h = harness(stored); await h.load([op()]); stored['simplenvr-operations-seen'] = '["a"]';
    h.state.answer = [op({ state: 'error' })]; await h.flush(1000); assert.equal(h.notices.get('op-a').level, 'error');
});
test('an outcome that arrives while the page is hidden waits until it is seen', async () => {
    const stored = {}, h = harness(stored); h.document.hidden = true; await h.load([op({ state: 'done' })]); assert.deepEqual(stored, {});
    h.document.hidden = false; h.events.visibilitychange(); await settle(); assert.deepEqual(JSON.parse(stored['simplenvr-operations-seen']), ['a']);
});
test('damaged or full storage does not stop it', async () => {
    for (const stored of [{ 'simplenvr-operations-seen': '{oops' }, { 'simplenvr-operations-seen': '5' }, { full: true }]) {
        const h = harness(stored); await h.load([op({ state: 'error' })]); assert.deepEqual(h.ids(), ['op-a']);
        h.notices.clear(); h.events.visibilitychange(); await settle(); assert.deepEqual(h.ids(), []);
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
    h.state.fail = true; await h.flush(1000); assert.deepEqual(h.ids(), ['op-a']); assert.deepEqual(h.delays(), [1000]);
});
test('a hidden page stops asking and catches up when it is shown', async () => {
    const h = harness(); h.state.answer = [op()]; h.document.hidden = true; h.events.DOMContentLoaded(); await settle();
    assert.deepEqual(h.delays(), []); h.document.hidden = false; h.events.visibilitychange(); await settle(); assert.deepEqual(h.delays(), [1000]);
});
