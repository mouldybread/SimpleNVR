'use strict';
// Regression tests for web/static/js/camera-list-refresh.js: the camera list in the camera settings
// dialog follows the server while the dialog is open, and never redraws under the user.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');

const source = fs.readFileSync('web/static/js/camera-list-refresh.js', 'utf8');
const OFF = '<div class="camera-box">front: not recording</div>';
const ON = '<div class="camera-box">front: recording</div>';

function harness({ open = true, readyState = 'complete', drag = true } = {}) {
    const timers = [], requests = [], listeners = [], errors = [];
    let active = open, drags = 0, writes = 0, html = '';
    const state = { hidden: false, activeTag: null, armed: false, dragging: false, selected: false };
    const list = {
        get innerHTML() { return html; },
        set innerHTML(value) { html = value; writes++; },
        contains: node => node === 'inside' || (!!node && node.node === 'inside'),
        querySelector: () => (state.armed || state.dragging ? {} : null)
    };
    const modal = { classList: { contains: name => name === 'active' && active } };
    const doc = {
        readyState,
        get hidden() { return state.hidden; },
        get activeElement() { return state.activeTag ? { tagName: state.activeTag, node: 'inside' } : null; },
        getElementById: id => (id === 'camera-settings-modal' ? modal : id === 'modal-camera-list' ? list : null),
        addEventListener: (name, fn) => listeners.push({ name, fn })
    };
    const sandbox = {
        document: doc,
        window: { getSelection: () => ({ isCollapsed: !state.selected, anchorNode: 'inside' }) },
        console: { error: error => errors.push(error) },
        setTimeout: (fn, delay) => { timers.push({ fn, delay }); return timers.length; },
        fetch: (url, init) => new Promise((resolve, reject) => requests.push({ url, init, resolve, reject })),
        initializeDragAndDrop: () => { drags++; }
    };
    if (!drag) delete sandbox.initializeDragAndDrop;
    const context = vm.createContext(sandbox);
    vm.runInContext(source, context, { filename: 'web/static/js/camera-list-refresh.js' });
    const reply = (index, body, status = 200) => requests[index].resolve({ ok: status >= 200 && status < 300, status, text: () => Promise.resolve(body) });
    const settle = () => new Promise(resolve => setImmediate(resolve));
    return {
        state, timers, requests, listeners, errors, reply, settle,
        get writes() { return writes; }, get drags() { return drags; }, get html() { return html; },
        setHtml: value => { html = value; },
        setOpen: value => { active = value; },
        async tick() { const next = timers.shift(); assert.ok(next, 'a check is scheduled'); await next.fn(); },
        async tickAndReply(body, status) {
            const before = requests.length;
            const running = this.tick();
            await this.settle();
            if (requests.length > before) this.reply(before, body, status);
            await running;
        }
    };
}

test('schedules a check every three seconds, one at a time', async () => {
    const h = harness();
    assert.equal(h.timers.length, 1);
    assert.equal(h.timers[0].delay, 3000);
    await h.tickAndReply(ON);
    assert.equal(h.timers.length, 1);
    assert.equal(h.timers[0].delay, 3000);
});

test('waits for the page to load before the first check', () => {
    const h = harness({ readyState: 'loading' });
    assert.equal(h.timers.length, 0);
    assert.equal(h.listeners.length, 1);
    assert.equal(h.listeners[0].name, 'DOMContentLoaded');
    h.listeners[0].fn();
    assert.equal(h.timers.length, 1);
    h.listeners[0].fn();
    assert.equal(h.timers.length, 1);
});

test('shows a change made elsewhere while the dialog is open', async () => {
    const h = harness();
    h.setHtml(OFF);
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
    assert.equal(h.requests[0].url, '/api/cameras');
    assert.equal(h.requests[0].init.credentials, 'same-origin');
    assert.equal(h.requests[0].init.cache, 'no-store');
    assert.equal(h.drags, 1);
});

test('makes no request while the dialog is closed, and keeps checking', async () => {
    const h = harness({ open: false });
    await h.tick();
    assert.equal(h.requests.length, 0);
    assert.equal(h.timers.length, 1);
    h.setOpen(true);
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
});

test('does not redraw when the server list is unchanged', async () => {
    const h = harness();
    await h.tickAndReply(ON);
    const writes = h.writes;
    await h.tickAndReply(ON);
    await h.tickAndReply(ON);
    assert.equal(h.writes, writes);
    assert.equal(h.drags, 1);
});

test('redraws again when something else changed the list since the last redraw', async () => {
    const h = harness();
    await h.tickAndReply(ON);
    h.setHtml(OFF);
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
    assert.equal(h.drags, 2);
});

for (const [name, change] of [
    ['hidden tab', s => { s.hidden = true; }],
    ['typing in an input', s => { s.activeTag = 'INPUT'; }],
    ['an open select', s => { s.activeTag = 'SELECT'; }],
    ['an armed confirmation', s => { s.armed = true; }],
    ['a drag in progress', s => { s.dragging = true; }],
    ['selected text', s => { s.selected = true; }]
]) {
    test('leaves the list alone during ' + name, async () => {
        const h = harness();
        h.setHtml(OFF);
        change(h.state);
        await h.tick();
        assert.equal(h.requests.length, 0);
        assert.equal(h.html, OFF);
        assert.equal(h.timers.length, 1);
    });
}

test('a focused button does not block the redraw', async () => {
    const h = harness();
    h.setHtml(OFF);
    h.state.activeTag = 'BUTTON';
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
});

test('drops a reply when the user starts typing while the request runs', async () => {
    const h = harness();
    h.setHtml(OFF);
    const running = h.tick();
    await h.settle();
    h.state.activeTag = 'INPUT';
    h.reply(0, ON);
    await running;
    assert.equal(h.html, OFF);
});

test('drops a reply when the list was redrawn by someone else during the request', async () => {
    const h = harness();
    h.setHtml(OFF);
    const running = h.tick();
    await h.settle();
    h.setHtml('<div class="camera-box">newer</div>');
    h.reply(0, ON);
    await running;
    assert.equal(h.html, '<div class="camera-box">newer</div>');
});

test('drops a reply that arrives after the dialog closed', async () => {
    const h = harness();
    h.setHtml(OFF);
    const running = h.tick();
    await h.settle();
    h.setOpen(false);
    h.reply(0, ON);
    await running;
    assert.equal(h.html, OFF);
});

for (const [name, body, status] of [
    ['an error status', ON, 500],
    ['an expired-session status', ON, 401],
    ['an empty reply', '   ', 200],
    ['a full login page', '<!DOCTYPE html><html><body>Sign in</body></html>', 200],
    ['a page with a body tag', '<body>x</body>', 200]
]) {
    test('keeps the current list on ' + name, async () => {
        const h = harness();
        h.setHtml(OFF);
        await h.tickAndReply(body, status);
        assert.equal(h.html, OFF);
        assert.equal(h.timers.length, 1);
    });
}

test('keeps checking after a network failure', async () => {
    const h = harness();
    h.setHtml(OFF);
    const running = h.tick();
    await h.settle();
    h.requests[0].reject(new Error('offline'));
    await running;
    assert.equal(h.html, OFF);
    assert.equal(h.timers.length, 1);
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
});

test('a missing drag helper does not break the redraw', async () => {
    const h = harness({ drag: false });
    await h.tickAndReply(ON);
    assert.equal(h.html, ON);
    assert.equal(h.drags, 0);
});
