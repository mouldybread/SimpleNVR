'use strict';
// Changing one or several cameras (cameras.js, camera-select.js): the recording mode menu, the checkboxes and the bar above
// the table, one request after the other, and what is reported.
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm'), { test } = require('node:test');
const read = file => fs.readFileSync(file, 'utf8'), settle = async () => { for (let i = 0; i < 8; i++) await new Promise(resolve => setImmediate(resolve)); };

function page(ids = ['a', 'b', 'c']) {
    const listeners = {}, requests = [], messages = [], notices = [], elements = {};
    class Node {
        constructor(tag, text = '', className = '') { Object.assign(this, { tag, textContent: text, className, dataset: {}, children: [], attributes: {}, disabled: false }); }
        append(...nodes) { this.children.push(...nodes); }
        replaceChildren(...nodes) { this.children = nodes; }
        setAttribute(name, value) { this.attributes[name] = value; }
        addEventListener(type, fn) { this['on' + type] = fn; }
    }
    const row = id => {
        const parts = { '.camera-title': new Node('div', 'Cam ' + id), '.btn-start, .btn-stop': new Node('button', 'Stop Recording'), '.btn-mode span': new Node('span', 'Continuous'), '.btn-update': new Node('button', 'Save') };
        const self = { dataset: { cameraId: id, mode: 'continuous' }, parts, querySelector: selector => parts[selector] || null };
        parts['.camera-select'] = { checked: false, matches: selector => selector === '#modal-camera-list .camera-select', closest: () => self };
        self.menu = menu(self);
        return self;
    };
    const menu = owner => { const panel = new Node('div'); return { open: true, panel, matches: selector => selector === '.mode-menu', closest: () => owner, querySelector: () => panel }; };
    const list = { rows: ids.map(row), querySelectorAll: () => list.rows };
    elements['modal-camera-list'] = list;
    for (const id of ['camera-bulk', 'bulk-all', 'bulk-count', 'bulk-actions']) elements[id] = { id, hidden: true, checked: false, indeterminate: false, textContent: '' };
    const context = vm.createContext({
        console: { error() {} }, setTimeout() {}, clearTimeout() {},
        document: { addEventListener: (type, fn) => { (listeners[type] = listeners[type] || []).push(fn); }, getElementById: id => elements[id] || null, querySelectorAll: selector => selector === '#modal-camera-list .camera-box' ? list.rows : [] },
        uiNode: (...args) => new Node(...args), hintMarkup: () => '', iconSvgMarkup: () => '',
        showSuccess: text => messages.push(['success', text]), showError: text => messages.push(['error', text]), putNotice: notice => notices.push(notice),
        fetch: (url, init) => new Promise((resolve, reject) => requests.push({ url, body: JSON.parse(init.body), reject, reply: (ok = true) => resolve({ ok, status: ok ? 200 : 409, text: async () => 'html' }) })),
        setCameraLists() { list.rows = list.rows.map(old => row(old.dataset.cameraId)); context.showCameraSelection(); }
    });
    context.window = context;
    for (const file of ['cameras', 'camera-select', 'retention-days']) vm.runInContext(read(`web/static/js/${file}.js`), context);
    const fire = (type, target) => listeners[type].forEach(fn => fn({ target }));
    context.showCameraSelection();
    return { context, list, elements, requests, messages, notices, menu, fire, last: () => notices.at(-1),
        row: id => list.rows.find(item => item.dataset.cameraId === id),
        select: (id, on = true) => { const box = list.rows.find(item => item.dataset.cameraId === id).parts['.camera-select']; box.checked = on; fire('change', box); },
        all: on => { elements['bulk-all'].checked = on; fire('change', elements['bulk-all']); },
        choices: target => { target.open = true; fire('toggle', target); return target.panel.children; } };
}

test('the mode is chosen in the row and applied at once; the current one is marked and changes nothing', async () => {
    const p = page(), choices = p.choices(p.row('b').menu);
    assert.deepEqual(choices.map(item => item.children[0].textContent), ['Continuous', 'Event Based', 'No Recording']);
    assert.deepEqual(choices.map(item => item.attributes['aria-current']), ['true', undefined, undefined]);
    choices[0].onclick(); assert.equal(p.requests.length, 0); assert.equal(p.row('b').menu.open, false);
    choices[1].onclick();
    assert.deepEqual([p.requests[0].url, p.requests[0].body], ['/api/cameras/update-mode', { id: 'b', mode: 'event_based' }]);
    assert.equal(p.row('b').parts['.btn-mode span'].textContent, 'Changing...');
    const again = p.row('b').menu; again.open = true; p.fire('toggle', again); assert.equal(again.open, false, 'no second change while one is running');
    p.requests[0].reply(); await settle();
    assert.equal(p.row('b').parts['.btn-mode span'].textContent, 'Continuous'); assert.deepEqual(p.messages, [['success', 'Recording mode changed']]); assert.equal(p.notices.length, 0);
});
test('the bar follows the checkboxes, survives a redraw and forgets cameras that are gone', () => {
    const p = page(), bar = () => [p.elements['bulk-count'].textContent, p.elements['bulk-all'].checked, p.elements['bulk-all'].indeterminate, p.elements['bulk-actions'].hidden];
    assert.deepEqual(bar(), ['Select all', false, false, true]); assert.equal(p.elements['camera-bulk'].hidden, false);
    p.select('c'); p.select('a'); assert.deepEqual(bar(), ['2 selected', false, true, false]);
    assert.equal(JSON.stringify(p.context.selectedCameraIds()), '["a","c"]', 'in the order shown');
    p.context.setCameraLists(); assert.equal(p.row('a').parts['.camera-select'].checked, true); assert.equal(p.row('b').parts['.camera-select'].checked, false);
    p.list.rows = p.list.rows.filter(row => row.dataset.cameraId !== 'c'); p.context.showCameraSelection(); assert.deepEqual(bar(), ['1 selected', false, true, false]);
    p.all(true); assert.deepEqual(bar(), ['2 selected', true, false, false]); p.all(false); assert.deepEqual(bar(), ['Select all', false, false, true]);
    p.list.rows = []; p.context.showCameraSelection(); assert.equal(p.elements['camera-bulk'].hidden, true);
});
test('several cameras are changed one after the other with progress and one result', async () => {
    const p = page(); p.all(true);
    p.choices(p.menu(null))[2].onclick();
    for (const id of ['a', 'b', 'c']) assert.equal(p.row(id).parts['.btn-mode span'].textContent, 'Changing...');
    for (const [index, id] of ['a', 'b', 'c'].entries()) {
        assert.equal(p.requests.length, index + 1, 'one request at a time'); assert.deepEqual(p.requests[index].body, { id, mode: 'no_recording' });
        assert.equal(p.last().title, `Changing the recording mode (${index + 1} of 3)`); assert.equal(p.last().level, 'running');
        p.requests[index].reply(); await settle();
    }
    assert.deepEqual([p.last().level, p.last().title], ['success', 'Recording mode changed (3 cameras)']); assert.equal(new Set(p.notices.map(item => item.id)).size, 1); assert.deepEqual(p.messages, []);
    assert.equal(p.context.selectedCameraIds().length, 3, 'still selected for the next change');
});
test('a camera that fails does not stop the others and is named', async () => {
    const p = page(); p.context.startRecording('a', 'b', 'c');
    p.requests[0].reply(); await settle(); p.requests[1].reply(false); await settle();
    assert.equal(p.row('b').parts['.btn-start, .btn-stop'].disabled, false); p.requests[2].reject(new Error('offline')); await settle();
    assert.deepEqual([p.last().level, p.last().title, p.last().detail], ['error', 'Failed to start recording for 2 of 3 cameras', 'Cam b: HTTP 409. Cam c: offline']);
});
test('a conflicting stop sends nothing, but a disjoint change can proceed', async () => {
    const p = page(); p.select('a'); p.select('b');
    p.context.startRecording(...p.context.selectedCameraIds());
    p.requests[0].reply(); await settle();
    p.context.stopRecording(...p.context.selectedCameraIds());
    assert.deepEqual(p.requests.map(r => r.body.id), ['a', 'b']);
    assert.equal(p.messages.at(-1)?.[0], 'error');
    assert.deepEqual([...p.context.selectedCameraIds()], ['a', 'b']);
    p.context.stopRecording('c');
    assert.deepEqual(p.requests[2].body, { id: 'c' });
    p.requests[2].reply(); p.requests[1].reply(); await settle();
    p.context.stopRecording(...p.context.selectedCameraIds());
    assert.equal(p.requests[3].body.id, 'a'); p.requests[3].reply(false); await settle();
    assert.equal(p.requests[4].body.id, 'b'); p.requests[4].reply(); await settle();
    assert.match(p.last().detail, /Cam a: HTTP 409/);
});
test('all-pending mode and retention report conflicts and keep edits', async () => {
    const p = page(['a', 'b']); p.all(true);
    let changed = true;
    const input = p.elements['bulk-retention'] = { value: '17', closest: () => ({ classList: { remove() { changed = false; } } }) };
    p.context.startRecording('a', 'b');
    p.choices(p.menu(null))[1].onclick();
    p.context.updateSelectedRetention();
    assert.equal(input.value, '17'); assert.equal(changed, true);
    assert.deepEqual(p.messages.map(m => m[0]), ['error', 'error']);
    assert.deepEqual([...p.context.selectedCameraIds()], ['a', 'b']);
    assert.equal(p.requests.length, 1);
    p.requests[0].reply(); await settle(); p.requests[1].reply(); await settle();
    p.context.updateSelectedRetention();
    assert.equal(input.value, ''); assert.equal(changed, false);
    assert.deepEqual(p.requests[2].body, { id: 'a', retention_days: 17 });
    p.requests[2].reply(); await settle(); p.requests[3].reply(); await settle();
});
test('days to keep go to every selected camera', async () => {
    const p = page(); p.context.changeRetention(0, 'a', 'c'); p.requests[0].reply(); await settle(); p.requests[1].reply(); await settle();
    assert.deepEqual(p.requests.map(item => [item.url, item.body]), [['/api/cameras/update-retention', { id: 'a', retention_days: 0 }], ['/api/cameras/update-retention', { id: 'c', retention_days: 0 }]]);
    assert.equal(p.last().title, 'Days to keep changed (2 cameras)');
});
test('the modes in the menu are the ones the server knows, and the dialog is gone', () => {
    const p = page(), server = [...read('cmd/simplenvr/main.go').matchAll(/Mode\w+\s+RecordingMode\s*=\s*"(\w+)"/g)].map(match => match[1]).sort();
    assert.ok(server.length); assert.deepEqual(JSON.parse(vm.runInContext('JSON.stringify(RECORDING_MODES.map(mode => mode[0]).sort())', p.context)), server);
    assert.doesNotMatch(read('web/static/js/modals.js') + read('web/templates/cameras.html'), /mode-modal|showModeModal/);
});
