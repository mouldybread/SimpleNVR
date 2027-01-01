'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');
const read = file => fs.readFileSync(file, 'utf8');
const copy = value => JSON.parse(JSON.stringify(value));
const settle = () => new Promise(resolve => setImmediate(resolve));
const reply = (status, body = [], etag = null) => ({ status, ok: status >= 200 && status < 300, headers: { get: name => (String(name).toLowerCase() === 'etag' ? etag : null) }, json: async () => copy(body) });
const seg = (camera, name) => ({ camera_id: camera, camera_name: camera, start_time: '2026-11-10T12:00:00.000Z', end_time: '2026-11-10T12:10:00.000Z', file_path: `/recordings/${camera}/20261110/${name}.mp4`, size: 1 });
const path = (camera, name) => seg(camera, name).file_path;
const event = (id, time = '2026-11-10T12:00:00.000Z') => ({ id, camera_name: 'a', label: 'Person', start_time: time, duration_seconds: 30 });

function harness() {
  const timers = new Map(), calls = [], listeners = {}, eventLoads = [];
  let nextTimer = 0, renders = 0;
  const state = { visibility: 'visible', responder: () => reply(200, []) };
  const context = vm.createContext({
    console, AbortController, window: {},
    document: {
      readyState: 'complete',
      get visibilityState() { return state.visibility; },
      addEventListener(name, fn) { listeners[name] = fn; }
    },
    setTimeout(fn, delay) { const id = ++nextTimer; timers.set(id, { fn, delay }); return id; },
    clearTimeout(id) { timers.delete(id); },
    fetch(url, init) { calls.push({ url, init }); return Promise.resolve().then(() => state.responder(url, init)); },
    renderTimeline() { renders++; },
    loadTimelineEvents(day) { eventLoads.push(day); }
  });
  context.document.readyState = 'loading';
  vm.runInContext(read('web/static/js/events.js'), context);
  context.document.readyState = 'complete';
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/timeline-refresh.js']) vm.runInContext(read(file), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  run('selectedCameras = ["a"]; currentDate = new Date();');
  const entries = () => [...timers].filter(([, timer]) => timer.fn.name === 'timelineRefreshTick');
  return {
    state, calls, listeners, run, eventLoads,
    renders: () => renders,
    paths: () => JSON.parse(run('JSON.stringify(timelineSegments.map(segment => segment.file_path))')),
    eventIds: () => JSON.parse(run('JSON.stringify(allEvents.map(event => event.id))')),
    refresh: () => context.timelineRefreshOnce(),
    refreshEvents: () => context.timelineRefreshEvents(),
    delays: () => entries().map(([, timer]) => timer.delay),
    async tick() { const [id, timer] = entries()[0]; timers.delete(id); await timer.fn(); }
  };
}

async function main() {
  // Eight full batches exceed the engine's function argument limit.
  {
    const h = harness();
    h.run(`
      globalThis.original = timelineSegments;
      globalThis.kept = { file_path:'p0' };
      globalThis.openEntry = { file_path:'open', in_progress:true };
      timelineSegments.push(kept,openEntry);
      globalThis.large = Array.from({length:160000}, (_,i) => ({file_path:'p'+i}));
    `);
    assert.equal(h.run('mergeRefreshedTimelineSegments(large)'),true);
    assert.equal(h.run('timelineSegments === original && timelineSegments.length === 160001 && timelineSegments[0] === kept && timelineSegments[159999] === large[159999] && timelineSegments[160000] === openEntry'),true);
    assert.equal(h.run('mergeRefreshedTimelineSegments(large)'),false);
    assert.equal(h.run('mergeRefreshedTimelineSegments([large[0]])'),true);
    assert.equal(h.run('timelineSegments === original && timelineSegments.length === 2 && timelineSegments[0] === kept && timelineSegments[1] === openEntry && large.length === 160000 && large[0] !== kept'),true);
    assert.equal(h.renders(),2);
  }
  {
    const h = harness();
    h.state.responder = () => reply(200, [event('same')], '"first"');
    await h.run('preloadEventsForTimeline()');
    h.state.responder = () => reply(304);
    assert.equal(await h.refreshEvents(), false);
    assert.equal(h.calls.at(-1).init.headers['If-None-Match'], '"first"');
    assert.equal(h.renders(), 1);
    h.state.responder = () => reply(200, [{...event('same'), label:'Changed'}], '"second"');
    assert.equal(await h.refreshEvents(), true);
    assert.equal(h.run('allEvents[0].label'), 'Changed');
    h.run('globalThis.populateFilterDropdowns = () => {}; globalThis.applyFilters = () => { globalThis.filtered = true; }');
    h.state.responder = () => reply(304);
    await h.run('loadEventsList()');
    assert.equal(h.calls.at(-1).init.headers['If-None-Match'], '"second"');
    assert.equal(h.run('filtered'), true);
    assert.equal(h.renders(), 2);
  }
  {
    const h = harness();
    h.state.responder = () => reply(200,[seg('a','1')],'"t"');
    await h.refresh();
    h.run('timelineRefreshFailures=2');
    h.state.responder = () => { h.run('selectedCameras=["b"]'); return reply(304); };
    await h.refresh();
    assert.equal(h.run('timelineRefreshFailures'),2);
    h.state.responder = () => reply(200,[seg('b','2')]);
    await h.refresh();
    assert.equal(h.calls.at(-1).init.headers['If-None-Match'],undefined);
  }
  // Polling is scheduled when the script loads.
  assert.deepEqual(harness().delays(), [15000]);

  // First poll is unconditional, carries the background header, and merges only the selected cameras.
  {
    const h = harness();
    h.state.responder = () => reply(200, [seg('a', '1'), seg('b', '1')], '"v1"');
    assert.equal(await h.refresh(), true);
    assert.deepEqual(h.paths(), [path('a', '1')]);
    assert.equal(h.renders(), 1);
    const { url, init } = h.calls[0];
    assert.match(url, /^\/api\/timeline\/recordings\?start_time=[^&]+&end_time=[^&]+$/);
    assert.equal(init.headers['X-SimpleNVR-Background'], '1');
    assert.equal(init.headers['If-None-Match'], undefined);
    assert.equal(init.credentials, 'same-origin');
    assert.equal(init.cache, 'no-store');
    assert.ok(init.signal);

    // Second poll sends the validator; 304 changes nothing and draws nothing.
    h.state.responder = (u, request) => (request.headers['If-None-Match'] === '"v1"' ? reply(304) : reply(500));
    assert.equal(await h.refresh(), false);
    assert.equal(h.renders(), 1);

    // A new segment is added in place; the segment already listed keeps its object.
    h.run('globalThis.keep = timelineSegments[0]');
    h.state.responder = () => reply(200, [seg('a', '1'), seg('a', '2'), seg('b', '1')], '"v2"');
    assert.equal(await h.refresh(), true);
    assert.deepEqual(h.paths(), [path('a', '1'), path('a', '2')]);
    assert.equal(h.run('timelineSegments[0] === keep'), true);
    assert.equal(h.renders(), 2);

    // An identical answer draws nothing; a segment that vanished is dropped.
    assert.equal(await h.refresh(), false);
    assert.equal(h.renders(), 2);
    h.state.responder = () => reply(200, [seg('a', '2')], '"v3"');
    assert.equal(await h.refresh(), true);
    assert.deepEqual(h.paths(), [path('a', '2')]);
  }

  // Nothing is requested when the page should be quiet.
  for (const [name, setup] of [
    ['hidden tab', h => { h.state.visibility = 'hidden'; }],
    ['past day', h => h.run('currentDate = new Date(2020, 0, 2)')],
    ['no cameras', h => h.run('selectedCameras = []')],
    ['normal load pending', h => h.run('loadDataTimeoutId = 7')],
    ['normal load running', h => h.run('timelineAbort = {}')]
  ]) {
    const h = harness();
    setup(h);
    assert.equal(await h.refresh(), false, name);
    assert.equal(await h.refreshEvents(), false, name);
    assert.equal(h.calls.length, 0, name);
  }

  // One request at a time, and a response that arrives after the load version changed is ignored.
  {
    const h = harness();
    h.state.responder = () => reply(200, [seg('a', '1')], '"v1"');
    await h.refresh();
    let release;
    h.state.responder = () => new Promise(resolve => { release = () => resolve(reply(200, [seg('a', '1'), seg('a', '2')], '"v2"')); });
    const pending = h.refresh();
    await settle();
    assert.equal(await h.refresh(), false);
    assert.equal(h.calls.length, 2);
    h.run('timelineRequestVersion++');
    release();
    assert.equal(await pending, false);
    assert.deepEqual(h.paths(), [path('a', '1')]);
    h.state.responder = () => reply(304);
    await h.refresh();
    assert.equal(h.calls[2].init.headers['If-None-Match'], '"v1"');
  }

  // A response for other cameras than are selected now is ignored too.
  {
    const h = harness();
    let release;
    h.state.responder = () => new Promise(resolve => { release = () => resolve(reply(200, [seg('a', '1'), seg('b', '1')], '"v1"')); });
    const pending = h.refresh();
    await settle();
    h.run('selectedCameras = ["b"]');
    release();
    assert.equal(await pending, false);
    assert.deepEqual(h.paths(), []);
    assert.equal(h.renders(), 0);
  }

  // A normal load replaces the list, so the next poll is unconditional.
  {
    const h = harness();
    h.state.responder = () => reply(200, [seg('a', '1')], '"v1"');
    await h.refresh();
    h.run('timelineSegments = []');
    await h.refresh();
    assert.equal(h.calls[1].init.headers['If-None-Match'], undefined);
    assert.deepEqual(h.paths(), [path('a', '1')]);
  }

  // No validator from the server means no If-None-Match next time.
  {
    const h = harness();
    h.state.responder = () => reply(200, [seg('a', '1')], null);
    await h.refresh();
    await h.refresh();
    assert.equal(h.calls[1].init.headers['If-None-Match'], undefined);
  }

  // Errors back off to two minutes and a success returns to fifteen seconds.
  {
    const h = harness(), delays = [];
    for (const responder of [() => reply(500), () => { throw new Error('offline'); }, () => reply(401), () => reply(200, {})]) {
      h.state.responder = responder;
      await h.tick();
      delays.push(...h.delays());
    }
    assert.deepEqual(delays, [30000, 60000, 120000, 120000]);
    assert.deepEqual(h.paths(), []);
    h.state.responder = () => reply(200, [seg('a', '1')], '"v1"');
    await h.tick();
    assert.deepEqual(h.delays(), [15000]);
    assert.deepEqual(h.paths(), [path('a', '1')]);
  }

  // Events: the list is fetched with the background header, and the markers are rebuilt and drawn only when it changed.
  {
    const h = harness();
    const first = [event('e1')];
    h.state.responder = () => reply(200, first);
    assert.equal(await h.refreshEvents(), true);
    assert.deepEqual(h.eventIds(), ['e1']);
    assert.equal(h.eventLoads.length, 1);
    assert.equal(h.eventLoads[0], h.run('localDateKey(currentDate)'));
    assert.equal(h.renders(), 1);
    const { url, init } = h.calls[0];
    assert.equal(url, '/api/events/list');
    assert.equal(init.headers['X-SimpleNVR-Background'], '1');
    assert.equal(init.credentials, 'same-origin');
    assert.equal(init.cache, 'no-store');
    assert.ok(init.signal);

    // The same list changes and draws nothing.
    assert.equal(await h.refreshEvents(), false);
    assert.equal(h.eventLoads.length, 1);
    assert.equal(h.renders(), 1);

    // A new event is taken over and drawn.
    h.state.responder = () => reply(200, [...first, event('e2', '2026-11-10T12:05:00.000Z')]);
    assert.equal(await h.refreshEvents(), true);
    assert.deepEqual(h.eventIds(), ['e1', 'e2']);
    assert.equal(h.eventLoads.length, 2);
    assert.equal(h.renders(), 2);

    // Cleared events are taken over too.
    h.state.responder = () => reply(200, []);
    assert.equal(await h.refreshEvents(), true);
    assert.deepEqual(h.eventIds(), []);
    assert.equal(h.renders(), 3);

    // Failures and unusable answers change nothing.
    h.state.responder = () => reply(200, first);
    await h.refreshEvents();
    const before = h.renders();
    for (const responder of [() => reply(500), () => reply(401), () => reply(200, {}), () => { throw new Error('offline'); }]) {
      h.state.responder = responder;
      assert.equal(await h.refreshEvents(), false);
    }
    assert.deepEqual(h.eventIds(), ['e1']);
    assert.equal(h.renders(), before);
  }

  // Events: one request at a time, and an answer that arrives after the load version changed is ignored.
  {
    const h = harness();
    let release;
    h.state.responder = () => new Promise(resolve => { release = () => resolve(reply(200, [event('e1')])); });
    const pending = h.refreshEvents();
    await settle();
    assert.equal(await h.refreshEvents(), false);
    assert.equal(h.calls.length, 1);
    h.run('timelineRequestVersion++');
    release();
    assert.equal(await pending, false);
    assert.equal(h.eventLoads.length, 0);
    assert.equal(h.renders(), 0);
  }

  // A tick asks for the recordings and then the events. A failing event list does not change the polling delay.
  {
    const h = harness();
    h.state.responder = url => (url === '/api/events/list' ? reply(200, [event('e1')]) : reply(200, [seg('a', '1')], '"v1"'));
    await h.tick();
    assert.deepEqual(h.calls.map(call => call.url.split('?')[0]), ['/api/timeline/recordings', '/api/events/list']);
    assert.deepEqual(h.delays(), [15000]);
    assert.deepEqual(h.eventIds(), ['e1']);
    h.state.responder = url => (url === '/api/events/list' ? reply(500) : reply(200, [seg('a', '1')], '"v1"'));
    await h.tick();
    assert.deepEqual(h.delays(), [15000]);
    assert.deepEqual(h.eventIds(), ['e1']);
  }

  // Becoming visible polls straight away.
  {
    const h = harness();
    h.state.visibility = 'hidden';
    assert.equal(await h.refresh(), false);
    h.state.visibility = 'visible';
    h.listeners.visibilitychange();
    assert.deepEqual(h.delays(), [0]);
  }

  // The script must never rebuild the grid or reload the day, and the page must load it.
  const source = read('web/static/js/timeline-refresh.js');
  for (const forbidden of ['updateVideoGrid', 'loadTimelineData', 'performLoadTimelineData', '/api/download']) assert.ok(!source.includes(forbidden), forbidden);
  assert.ok(source.includes('X-SimpleNVR-Background'));
  assert.ok(source.includes('/api/events/list'));
  const html = read('web/templates/index.html');
  assert.ok(html.indexOf('/static/js/timeline-refresh.js') > html.indexOf('/static/js/playback-video-controls.js'));

  console.log('Timeline refresh regressions passed in ' + process.env.TZ);
}

main().catch(error => { console.error(error); process.exit(1); });
