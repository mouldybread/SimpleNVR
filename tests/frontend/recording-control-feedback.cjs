'use strict';
// Start and Stop can take several seconds. The button must show that the click was taken, send one
// request, and come back if the request fails.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');

const cameras = fs.readFileSync('web/static/js/camera-sort.js', 'utf8') + fs.readFileSync('web/static/js/cameras.js', 'utf8');
const refresh = fs.readFileSync('web/static/js/camera-list-refresh.js', 'utf8');
const settle = async () => { for (let i = 0; i < 8; i++) await new Promise(resolve => setImmediate(resolve)); };

function harness() {
    const requests = [], notices = [];
    const box = (id, recording) => {
        const button = { textContent: recording ? 'Stop Recording' : 'Start Recording', disabled: false, dataset: {} };
        return { dataset: { cameraId: id }, button, querySelector: () => button };
    };
    const list = () => {
        let html = '', boxes = [box('a', true), box('b', true)];
        return {
            get innerHTML() { return html; },
            set innerHTML(value) { html = value; boxes = [box('a', !value.includes('a:off')), box('b', !value.includes('b:off'))]; },
            querySelectorAll: () => boxes, querySelector: () => null, contains: () => false,
            button: id => boxes.find(item => item.dataset.cameraId === id).button
        };
    };
    const lists = { 'camera-list': list(), 'modal-camera-list': list() };
    const context = vm.createContext({
        console: { error() {} }, setTimeout() {}, clearTimeout() {}, window: {},
        document: { hidden: false, readyState: 'complete', activeElement: null, getElementById: id => lists[id] || null, addEventListener() {}, querySelectorAll: () => [] },
        showSuccess: message => notices.push(['success', message]), showError: message => notices.push(['error', message]),
        showWarning() {}, showInfo() {},
        fetch: (url, init) => new Promise((resolve, reject) => requests.push({ url, id: JSON.parse(init.body).id, reject,
            reply: (html, ok = true) => resolve({ ok, text: () => Promise.resolve(html) }) }))
    });
    vm.runInContext(cameras, context); vm.runInContext(refresh, context);
    return { context, lists, requests, notices, busy: () => context.cameraListBusy(lists['modal-camera-list']) };
}

test('stop shows Stopping... in both lists, sends one request and holds the list still', async () => {
    const h = harness();
    assert.equal(h.busy(), false);
    h.context.stopRecording('a'); h.context.stopRecording('a');
    assert.deepEqual(h.requests.map(r => [r.url, r.id]), [['/api/record/stop', 'a']]);
    for (const list of Object.values(h.lists)) {
        assert.equal(list.button('a').textContent, 'Stopping...'); assert.equal(list.button('a').disabled, true);
        assert.equal(list.button('b').textContent, 'Stop Recording'); assert.equal(list.button('b').disabled, false);
    }
    assert.equal(h.busy(), true, 'the periodic refresh must not redraw the button');
    h.requests[0].reply('a:off'); await settle();
    assert.equal(h.lists['modal-camera-list'].button('a').textContent, 'Start Recording');
    assert.equal(h.busy(), false); assert.deepEqual(h.notices, [['success', 'Recording stopped']]);
});
test('a finished stop does not reset another one that is still running', async () => {
    const h = harness();
    h.context.stopRecording('a'); h.context.stopRecording('b');
    h.requests[0].reply('a:off'); await settle();
    assert.equal(h.lists['modal-camera-list'].button('b').textContent, 'Stopping...');
    assert.equal(h.lists['modal-camera-list'].button('b').disabled, true);
    h.requests[1].reply('a:off b:off'); await settle();
    assert.equal(h.lists['modal-camera-list'].button('b').textContent, 'Start Recording'); assert.equal(h.busy(), false);
});
for (const [name, fail] of [['refused', r => r.reply('no', false)], ['network', r => r.reject(new Error('offline'))]])
    test('a failed stop gives the button back: ' + name, async () => {
        const h = harness();
        h.context.stopRecording('a'); fail(h.requests[0]); await settle();
        assert.equal(h.lists['modal-camera-list'].button('a').textContent, 'Stop Recording');
        assert.equal(h.lists['modal-camera-list'].button('a').disabled, false);
        assert.equal(h.busy(), false); assert.equal(h.notices[0][0], 'error');
        h.context.stopRecording('a'); assert.equal(h.requests.length, 2);
    });
test('start shows Starting...', () => {
    const h = harness();
    h.context.startRecording('b');
    assert.equal(h.requests[0].url, '/api/record/start'); assert.equal(h.lists['camera-list'].button('b').textContent, 'Starting...');
});
