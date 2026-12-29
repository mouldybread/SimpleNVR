'use strict';
// The one list of notifications under the bell: what drops down, what stays until it is dismissed, what survives a reload.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');
const read = name => fs.readFileSync(name, 'utf8');
const KEY = 'simplenvr-notices';

class Node {
    constructor(tag) {
        this.tag = tag; this.children = []; this.attrs = {}; this.text = ''; this.listeners = {}; this.hidden = false; this.className = ''; this.offsetWidth = 400;
        this.classList = { toggle: (name, on) => { const names = new Set(this.className.split(' ').filter(Boolean)); if (on) names.add(name); else names.delete(name); this.className = [...names].join(' '); } };
    }
    set textContent(value) { this.text = String(value); }
    get textContent() { return this.text; }
    set innerHTML(_) { throw new Error('HTML insertion is forbidden'); }
    append(...nodes) { for (const node of nodes) this.insertBefore(node, null); }
    insertBefore(node, before) { node.remove(); const at = before ? this.children.indexOf(before) : this.children.length; this.children.splice(at, 0, node); node.parent = this; }
    remove() { if (this.parent) this.parent.children = this.parent.children.filter(child => child !== this); this.parent = null; }
    setAttribute(name, value) { assert.ok(!/^on/i.test(name)); this.attrs[name] = String(value); }
    removeAttribute(name) { delete this[name]; }
    addEventListener(name, fn) { this.listeners[name] = fn; }
    getBoundingClientRect() { return { right: 400, bottom: this.bottom ?? 140 }; }
    focus() { this.focused = true; }
}
function harness(stored = {}) {
    const ids = {}, timers = new Map(), events = {}, windowEvents = {}, root = {}, state = { now: new Date(2026, 10, 10, 12, 30).getTime() }; let next = 0;
    for (const id of ['notice-panel', 'notice-list', 'notice-empty', 'notice-dismiss-all', 'notice-btn', 'notice-count', 'notice-live']) ids[id] = new Node('div');
    ids['notice-panel'].hidden = true;
    const document = { hidden: false, createElement: tag => new Node(tag), getElementById: id => ids[id] || null,
        documentElement: { style: { setProperty(name, value) { root[name] = value; } } }, addEventListener(name, fn) { (events[name] ||= []).push(fn); } };
    class FixedDate extends Date { constructor(...args) { super(...(args.length ? args : [state.now])); } static now() { return state.now; } }
    const c = vm.createContext({ document, Date: FixedDate, window: { innerWidth: 1440, addEventListener(name, fn) { windowEvents[name] = fn; } },
        localStorage: { getItem: key => stored[key] ?? null, setItem(key, value) { if (stored.full) throw new Error('full'); stored[key] = value; } },
        setTimeout(fn, delay) { timers.set(++next, { fn, delay }); return next; }, clearTimeout: id => timers.delete(id),
        fetch() { throw new Error('Notifications must not make requests'); } });
    vm.runInContext(read('web/static/js/notifications.js'), c);
    events.DOMContentLoaded.forEach(fn => fn());
    const rows = () => ids['notice-list'].children, part = (row, name) => row.children.find(child => child.className === name || child.tag === name);
    return { c, ids, state, stored, document, events, windowEvents, root, rows, part,
        titles: () => rows().map(row => part(row, 'notice-title').textContent),
        dropped: () => rows().filter(row => / new$/.test(row.className)).map(row => part(row, 'notice-title').textContent),
        open: () => !ids['notice-panel'].hidden, onlyNew: () => /only-new/.test(ids['notice-panel'].className),
        delays: () => [...timers.values()].map(timer => timer.delay),
        pass(ms) { state.now += ms; for (const [id, timer] of [...timers]) if (timer.delay <= ms) { timers.delete(id); timer.fn(); } } };
}

for (const [name, level, ms] of [['showSuccess', 'success', 4000], ['showInfo', 'info', 4000], ['showHint', 'hint', 4000], ['showWarning', 'warning', 7000], ['showError', 'error', 10000]]) {
    test(name + ' drops down for its time and stays in the list', () => {
        const h = harness(), message = '<img src=x onerror="bad()"> & "quotes"'; assert.equal(h.open(), false);
        h.c[name](message);
        assert.equal(h.open(), true); assert.equal(h.onlyNew(), true); assert.deepEqual(h.dropped(), [message]);
        assert.equal(h.rows()[0].className, `notice notice-${level} new`, 'a plain "hint" class would be hidden together with the help buttons'); assert.equal(h.part(h.rows()[0], 'notice-detail').textContent, '12:30');
        assert.equal(h.ids['notice-live'].textContent, message); assert.deepEqual(h.delays(), [ms]);
        const problem = level === 'warning' || level === 'error';
        assert.equal(h.part(h.rows()[0], 'notice-dismiss').hidden, !problem);
        h.pass(ms); assert.equal(h.open(), false); assert.deepEqual(h.titles(), [message]);
        assert.equal(h.ids['notice-btn'].attrs['data-level'], problem ? level : ''); assert.equal(h.ids['notice-count'].hidden, !problem);
        assert.equal(h.ids['notice-count'].textContent, problem ? '1' : '');
    });
}
test('only what is new drops down, and the longest time counts', () => {
    const h = harness(); h.c.showSuccess('old'); h.pass(4000);
    h.c.showError('one'); h.pass(1000); h.c.showSuccess('two');
    assert.deepEqual(h.dropped(), ['two', 'one']); assert.deepEqual(h.delays(), [9000]);
    assert.equal(h.ids['notice-panel'].attrs['data-level'], 'error');
    h.pass(9000); h.c.showSuccess('three'); assert.deepEqual(h.dropped(), ['three']);
    assert.equal(h.ids['notice-panel'].attrs['data-level'], '', 'it glows for what it shows'); assert.equal(h.ids['notice-btn'].attrs['data-level'], 'error');
});
test('the pointer and a hidden page hold the drop-down', () => {
    const h = harness(), panel = h.ids['notice-panel']; h.c.showError('x');
    panel.listeners.pointerenter(); assert.deepEqual(h.delays(), []); h.pass(20000); assert.equal(h.open(), true);
    panel.listeners.pointerleave(); assert.deepEqual(h.delays(), [2000]); h.pass(2000); assert.equal(h.open(), false);
    h.document.hidden = true; h.c.showWarning('y'); assert.deepEqual(h.delays(), []); h.pass(60000); assert.equal(h.open(), true);
    h.document.hidden = false; h.events.visibilitychange.forEach(fn => fn()); assert.deepEqual(h.delays(), [4000]);
});
test('the bell opens the whole list; bell, a click outside and Escape close it', () => {
    const h = harness(); assert.equal(h.ids['notice-empty'].hidden, false); h.c.showSuccess('a'); h.pass(4000);
    const click = path => h.events.click.forEach(fn => fn({ composedPath: () => path })), panel = h.ids['notice-panel'], bell = h.ids['notice-btn'];
    h.c.toggleNotices(); assert.equal(h.open(), true); assert.equal(h.onlyNew(), false); assert.equal(bell.attrs['aria-expanded'], 'true'); assert.equal(panel.focused, true); assert.deepEqual(h.delays(), []);
    h.c.showSuccess('b'); assert.equal(h.onlyNew(), false); assert.deepEqual(h.delays(), [], 'an open list does not close by itself');
    click([bell]); click([{}, panel]); assert.equal(h.open(), true); click([{}]); assert.equal(h.open(), false);
    h.c.toggleNotices(); h.c.toggleNotices(); assert.equal(h.open(), false);
    let stopped = 0; const escape = { key: 'Escape', preventDefault() { stopped++; }, stopPropagation() { stopped++; } };
    h.events.keydown.forEach(fn => fn(escape)); assert.equal(stopped, 0, 'a closed list leaves Escape to the dialogs');
    h.c.toggleNotices(); h.events.keydown.forEach(fn => fn(escape)); assert.equal(h.open(), false); assert.equal(stopped, 2); assert.equal(bell.focused, true);
});
test('it is placed under the bell and stays inside the window', () => {
    const h = harness(); h.c.toggleNotices(); assert.deepEqual(h.root, { '--notice-top': '150px', '--notice-left': '40px' });
    h.ids['notice-btn'].bottom = -80; h.windowEvents.scroll(); assert.equal(h.root['--notice-top'], '10px');
    h.c.window.innerWidth = 390; h.ids['notice-panel'].offsetWidth = 366; h.windowEvents.resize(); assert.equal(h.root['--notice-left'], '12px');
});
test('problems stay until they are dismissed, others make room', () => {
    const h = harness(); h.c.showError('bad'); h.c.showWarning('careful'); for (let i = 0; i < 15; i++) h.c.showSuccess('ok ' + i);
    assert.equal(h.titles().length, 12); assert.deepEqual(h.titles().slice(-3), ['ok 5', 'careful', 'bad']);
    h.part(h.rows().at(-1), 'notice-dismiss').listeners.click(); assert.equal(h.titles().includes('bad'), false); assert.equal(h.ids['notice-btn'].attrs['data-level'], 'warning');
    h.c.putNotice({ id: 'op-1', level: 'running', title: 'work' }); h.c.dismissAllNotices(); assert.deepEqual(h.titles(), ['work']);
    assert.equal(h.ids['notice-dismiss-all'].hidden, true); assert.equal(h.ids['notice-btn'].attrs['data-level'], 'running'); assert.equal(h.ids['notice-count'].textContent, '');
});
test('dismissing the only new message closes the drop-down', () => {
    const h = harness(); h.c.showError('x'); h.part(h.rows()[0], 'notice-dismiss').listeners.click(); assert.equal(h.open(), false);
});
test('the same message again counts up in one row', () => {
    const h = harness(); h.c.showError('x'); h.c.showError('y'); h.pass(10000); h.state.now += 60000; h.c.showError('x');
    assert.deepEqual(h.titles(), ['x', 'y']); assert.equal(h.part(h.rows()[0], 'notice-detail').textContent, '2 times, last at 12:31'); assert.deepEqual(h.dropped(), ['x']);
});
test('work in progress keeps its row, so nothing being clicked is replaced', () => {
    const h = harness(), op = delta => h.c.putNotice({ id: 'op-1', level: 'running', title: 'Removing', detail: '1', progress: null, ...delta });
    op({}); const row = h.rows()[0], bar = h.part(row, 'progress'); assert.equal(bar.hidden, false); assert.equal(bar.value, undefined);
    h.pass(4000); assert.equal(h.open(), false);
    op({ detail: '2', progress: { max: 4, value: 2 } }); assert.equal(h.rows()[0], row); assert.equal(bar.value, 2); assert.equal(bar.max, 4); assert.equal(h.open(), false, 'progress does not drop down again');
    op({ level: 'success', detail: 'Done.' }); assert.equal(h.open(), true); assert.equal(h.rows()[0], row); assert.equal(bar.hidden, true); assert.equal(h.part(row, 'notice-detail').textContent, 'Done. · 12:30');
});
test('a reload keeps open problems, quietly', () => {
    const stored = {}, first = harness(stored); first.c.showSuccess('fine'); first.c.showWarning('careful'); first.c.showError('bad'); first.c.showError('gone');
    first.part(first.rows()[0], 'notice-dismiss').listeners.click();
    const h = harness(stored); assert.deepEqual(h.titles(), ['bad', 'careful']); assert.equal(h.open(), false); assert.equal(h.ids['notice-count'].textContent, '2');
    h.state.now += 86400000; h.c.toggleNotices(); assert.equal(h.part(h.rows()[0], 'notice-detail').textContent, '2026-11-10 12:30');
});
test('another tab dismissed a problem', () => {
    const h = harness(); h.c.showError('one'); h.c.showError('two'); h.c.showSuccess('fine');
    h.stored[KEY] = JSON.stringify(JSON.parse(h.stored[KEY]).filter(item => item.title === 'one')); h.windowEvents.storage({ key: KEY });
    assert.deepEqual(h.titles().sort(), ['fine', 'one']);
});
test('damaged or full storage does not stop the list', () => {
    for (const stored of [{ [KEY]: '{oops' }, { [KEY]: '5' }, { [KEY]: '[null,{"id":1},{"id":"a","level":"success","time":1}]' }, { full: true }]) {
        const h = harness(stored); assert.deepEqual(h.titles(), []); h.c.showError('x'); assert.deepEqual(h.titles(), ['x']);
    }
});
// The error of a failed Remove All Cameras was once drawn behind its own dialog.
test('messages are drawn above every dialog', () => {
    const html = read('web/templates/index.html'), css = read('web/static/style.css');
    const own = Number(css.match(/#notice-panel \{[^}]*z-index: (\d+);/)[1]);
    const layers = [...(html + css + read('web/static/js/modals.js')).matchAll(/z-index:\s*(\d+)/g)].map(match => Number(match[1])).filter(layer => layer !== own);
    assert.ok(own > Math.max(...layers), `${own} against ${Math.max(...layers)}`);
});
test('signing out with an export running asks first', () => {
    let submitted = 0, busy = true, now = 20000; const hints = [];
    const c = vm.createContext({ document: { getElementById: id => { assert.equal(id, 'logout-form'); return { submit() { submitted++; } }; } }, Date: { now: () => now }, exportUiBusy: () => busy, showHint: text => hints.push(text) });
    vm.runInContext(read('web/static/js/session-settings.js'), c);
    c.signOut(); assert.equal(submitted, 0); assert.equal(hints.length, 1); c.signOut(); assert.equal(submitted, 1);
    now += 20000; busy = false; c.signOut(); assert.equal(submitted, 2); assert.equal(hints.length, 1);
    assert.match(read('web/templates/index.html'), /<form id="logout-form" method="post" action="\/auth\/logout" hidden>/);
});
