'use strict';
// Sorting the table in the Cameras dialog (web/static/js/camera-sort.js).
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm'), { test } = require('node:test');
const read = path => fs.readFileSync(path, 'utf8'), template = read('web/templates/cameras.html'), css = read('web/static/dialogs.css');

// A stand-in for the few parts of the page the script uses. A "fragment" is a list of cameras.
function page() {
    const listeners = {}, doc = { activeElement: null, addEventListener: (type, fn) => { listeners[type] = fn; } };
    const button = key => {
        const attributes = {}, heading = { attributes, setAttribute: (name, value) => { attributes[name] = value; }, removeAttribute: name => { delete attributes[name]; } };
        const self = { dataset: { sort: key }, heading, focus() { doc.activeElement = self; },
            closest: selector => selector === 'th' ? heading : selector.includes('button[data-sort]') ? self : null };
        return self;
    };
    const row = camera => {
        const parts = { '.camera-title': { textContent: camera.name }, '.btn-mode': { textContent: camera.mode ?? 'Continuous' }, '.number': { textContent: camera.disk ?? '0 B' },
            '.status-failed, .status-recording, .status-idle': { classList: camera.status === 'failed' ? ['status-failed', 'recording'] : ['status-' + (camera.status ?? 'idle')] },
            '.camera-retention input': { defaultValue: String(camera.keep ?? 7), value: camera.typed } };
        return { name: camera.name, dataset: { cameraId: camera.name }, querySelector: selector => { assert.ok(parts[selector], selector); return parts[selector]; } };
    };
    const list = { id: 'modal-camera-list', table: null, moves: 0,
        set innerHTML(cameras) {
            if (!Array.isArray(cameras)) { this.table = null; return; }
            const table = { rows: cameras.map(row), buttons: ['', 'name', 'status', 'mode', 'keep', 'disk'].map(button), classes: new Set() };
            const body = { querySelectorAll: () => table.rows, append: (...rows) => { this.moves++; table.rows = rows; } };
            this.table = Object.assign(table, { querySelector: () => body, querySelectorAll: () => table.buttons, classList: { toggle: (name, on) => on ? table.classes.add(name) : table.classes.delete(name) } });
        },
        querySelector: selector => selector === '.camera-table' ? list.table : list.table?.buttons.find(item => selector === `button[data-sort="${item.dataset.sort}"]`) };
    const main = { id: 'camera-list', innerHTML: '' };
    doc.getElementById = id => id === 'modal-camera-list' ? list : id === 'camera-list' ? main : null;
    doc.querySelector = selector => list.querySelector(selector.replace('#modal-camera-list ', ''));
    const context = vm.createContext({ document: doc });
    vm.runInContext(read('web/static/js/camera-sort.js'), context);
    const find = key => list.table.buttons.find(item => item.dataset.sort === key);
    return { context, list, main, doc, find, names: () => list.table.rows.map(item => item.name).join(' '),
        click: key => { find(key).focus(); listeners.click({ target: find(key) }); }, draw: cameras => context.setCameraLists(cameras) };
}

test('one click sorts, the second reverses, the third returns to the saved order', () => {
    const p = page(); p.draw([{ name: 'cam 10' }, { name: 'Cam 2' }, { name: 'attic' }]);
    assert.equal(p.names(), 'cam 10 Cam 2 attic'); assert.equal(p.list.moves, 0); assert.ok(!p.list.table.classes.has('sorted'));
    p.click('name'); assert.equal(p.names(), 'attic Cam 2 cam 10'); assert.equal(p.find('name').heading.attributes['aria-sort'], 'ascending'); assert.ok(p.list.table.classes.has('sorted'));
    p.click('name'); assert.equal(p.names(), 'cam 10 Cam 2 attic'); assert.equal(p.find('name').heading.attributes['aria-sort'], 'descending');
    p.click('name'); assert.equal(p.names(), 'cam 10 Cam 2 attic'); assert.deepEqual(p.find('name').heading.attributes, {}); assert.ok(!p.list.table.classes.has('sorted'));
});
test('disk use compares sizes, starts with the largest and keeps unknown sizes at the end', () => {
    const p = page(); p.draw([{ name: 'a', disk: '900.0 MB' }, { name: 'b', disk: 'Unavailable' }, { name: 'c', disk: '1.5 GB' }, { name: 'd', disk: '12 B' }, { name: 'e', disk: '2.0 KB' }]);
    p.click('disk'); assert.equal(p.names(), 'c a e d b');
    p.click('disk'); assert.equal(p.names(), 'd e a c b');
    p.click('disk'); assert.equal(p.names(), 'a b c d e');
});
test('days to keep: 0 is the longest, and a number being typed does not count', () => {
    const p = page(); p.draw([{ name: 'a', keep: 0 }, { name: 'b', keep: 30, typed: '1' }, { name: 'c', keep: 7 }]);
    p.click('keep'); assert.equal(p.names(), 'c b a');
});
test('status puts failed cameras first; equal rows keep the saved order in both directions', () => {
    const p = page(); p.draw([{ name: 'a' }, { name: 'b', status: 'recording' }, { name: 'c' }, { name: 'd', status: 'failed' }]);
    p.click('status'); assert.equal(p.names(), 'd b a c'); p.click('status'); assert.equal(p.names(), 'a c b d');
    p.click('mode'); assert.equal(p.names(), 'a b c d'); assert.deepEqual(p.find('status').heading.attributes, {});
});
test('a redraw keeps the sort and the keyboard focus, and learns a new saved order', () => {
    const p = page(); p.draw([{ name: 'b' }, { name: 'a' }]); p.click('name');
    p.draw([{ name: 'c' }, { name: 'b' }, { name: 'a' }]); assert.equal(p.names(), 'a b c'); assert.equal(p.doc.activeElement, p.find('name'));
    assert.deepEqual(p.main.innerHTML.map(camera => camera.name), ['c', 'b', 'a'], 'the list outside the dialog is not sorted');
    p.click(''); assert.equal(p.names(), 'c b a'); assert.equal(p.doc.activeElement, p.find('name'));
    p.click('name'); p.draw('<p>No cameras</p>'); p.draw([{ name: 'b' }, { name: 'a' }]); assert.equal(p.names(), 'a b');
});
test('a changed value does not move its row; a click or opening the dialog sorts again', () => {
    const p = page(); p.draw([{ name: 'a', status: 'recording' }, { name: 'b', status: 'recording' }, { name: 'c' }]);
    p.click('status'); assert.equal(p.names(), 'a b c');
    const changed = [{ name: 'a', status: 'idle', mode: 'No Recording' }, { name: 'b', status: 'recording' }, { name: 'c', status: 'recording' }];
    p.draw(changed); assert.equal(p.names(), 'a b c', 'the recording mode of a changed, and its status with it');
    assert.equal(p.find('status').heading.attributes['aria-sort'], 'ascending');
    p.draw([{ name: 'new' }, ...changed]); assert.equal(p.names(), 'a b c new', 'a new camera comes last');
    p.click('status'); assert.equal(p.names(), 'new a b c'); p.click('status'); p.click('status'); assert.equal(p.names(), 'b c new a');
    vm.runInContext('cameraSortedIds = null', p.context); p.draw(changed.map(camera => ({ ...camera, status: camera.name === 'c' ? 'failed' : 'idle' }))); assert.equal(p.names(), 'c a b');
    assert.match(read('web/static/js/modals.js'), /function openCameraSettings\(\)[\s\S]*?cameraSortedIds = null;[\s\S]*?drawCameraList/);
});
test('every column that can be sorted has a heading, and dragging is off while sorted', () => {
    const p = page(), keys = [...template.matchAll(/data-sort="(\w+)"/g)].map(match => match[1]);
    assert.deepEqual(keys, JSON.parse(vm.runInContext('JSON.stringify(Object.keys(CAMERA_SORT_VALUES))', p.context)));
    assert.match(template, /data-sort="" aria-label="Back to your own order"/);
    assert.match(css, /\.camera-table\.sorted \.drag-handle \{ visibility: hidden; \}/);
});
test('no script writes the dialog list directly, so no redraw loses the sort', () => {
    for (const file of ['cameras', 'modals', 'retention-days', 'camera-list-refresh']) assert.doesNotMatch(read(`web/static/js/${file}.js`), /(?:[mM]odal(?:List)?|\blist|'modal-camera-list'\))\.innerHTML = (?:html|text)/, file);
});
