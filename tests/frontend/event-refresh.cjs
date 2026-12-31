'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm'), { test } = require('node:test');
const settle = () => new Promise(resolve => setImmediate(resolve));
const event = (id, day) => ({ id, start_time: new Date(2020, 0, day, 12).toISOString() });
function page() {
    const requests = [], draws = [];
    const context = vm.createContext({
        console, window: {}, AbortController, setTimeout, clearTimeout,
        document: { readyState: 'loading', visibilityState: 'visible', addEventListener() {}, getElementById() { return null; } },
        fetch: () => new Promise(resolve => requests.push(events => resolve({ ok: true, json: async () => events }))),
        renderTimeline() { draws.push([...run('timelineEvents.map(e => e.id)')]); }
    });
    const run = code => vm.runInContext(code, context);
    for (const name of ['events', 'playback-state', 'playback-camera-date', 'timeline-refresh']) run(fs.readFileSync('web/static/js/' + name + '.js', 'utf8'));
    run('currentDate = new Date(2020, 0, 2); selectedCameras = ["a"]');
    return { requests, draws, run, context };
}
test('slow preload rebuilds historical markers after navigation', async () => {
    const p = page();
    p.context.preloadEventsForTimeline();
    p.run('currentDate = new Date(2020, 0, 3); timelineRequestVersion++');
    p.requests[0]([event('old', 2), event('new', 3)]); await settle();
    assert.deepEqual(p.draws, [['new']]);
    assert.equal(p.run('localDateKey(currentDate)'), '2020-01-03');
});
test('manual refresh waits for events, honors the displayed day and ignores late completions', async () => {
    const p = page();
    p.context.preloadEventsForTimeline(); p.context.loadEventsList(); p.context.refreshEventsList();
    assert.deepEqual(p.draws, []);
    p.requests[2]([event('chosen', 2), event('other', 3)]); await settle();
    p.requests[1]([]); p.requests[0]([]); await settle();
    assert.deepEqual(p.draws, [['chosen']]);
    assert.equal(p.run('allEvents === window.allEvents && filteredEvents.length === 2'), true);
    p.context.refreshEventsList();
    p.run('currentDate = new Date(2020, 0, 3); timelineRequestVersion++');
    p.requests[3]([event('chosen', 2), event('other', 3)]); await settle();
    assert.deepEqual(p.draws, [['chosen'], ['other']]);
});
test('a delayed background poll cannot overwrite a newer manual response', async () => {
    const p = page();
    p.run('currentDate = new Date()');
    const poll = p.context.timelineRefreshEvents();
    p.context.refreshEventsList();
    p.requests[1]([]); await settle();
    p.requests[0]([event('stale', 2)]);
    assert.equal(await poll, false);
    assert.equal(p.run('allEvents.length'), 0);
});
