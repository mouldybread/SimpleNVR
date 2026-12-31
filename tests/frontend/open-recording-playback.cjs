'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');
const read = file => fs.readFileSync(file, 'utf8');
const settle = () => new Promise(resolve => setImmediate(resolve));
const settleN = async count => { for (let i = 0; i < count; i++) await settle(); };
const adopt = async h => { h.context.openRecTick(); await settleN(2); };
const copy = value => JSON.parse(JSON.stringify(value));
const reply = (status, body = {}) => ({ status, ok: status >= 200 && status < 300, headers: { get: () => null }, json: async () => copy(body) });
const STARTED = '2026-11-10T12:00:00.000Z';
const open = (id, fragments, extra = {}) => ({ available: true, id, generation: 7, fragments, duration_ms: fragments * 2000, snapshot_bytes: 1000, started_at: STARTED, ...extra });
const snapshot = (id, fragments) => `/api/recordings/open/${id}/snapshot.mp4` + (fragments ? `?frags=${fragments}` : '');

class Cell {
  constructor() { this.children = []; }
  insertBefore(node, reference) {
    const index = reference ? this.children.indexOf(reference) : -1;
    if (index < 0) this.children.push(node); else this.children.splice(index, 0, node);
    node.parentElement = this;
  }
  querySelector() { return null; }
}
class FakeVideo {
  constructor(page) {
    this.page = page; this.attrs = {}; this.listeners = {}; this.style = { cssText: '', display: '' }; this.className = '';
    this.muted = true; this.controls = false; this.preload = ''; this.paused = true; this.seeking = false; this.ended = false;
    this.duration = NaN; this._time = 0; this.playbackRate = 1; this.parentElement = null; this.playCalls = 0;
  }
  get nextSibling() { const parent = this.parentElement; if (!parent) return null; return parent.children[parent.children.indexOf(this) + 1] || null; }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  removeAttribute(name) { delete this.attrs[name]; }
  set src(value) { this.attrs.src = String(value); this.page.onSource(this); }
  get src() { return this.attrs.src || ''; }
  load() {}
  pause() { this.paused = true; }
  play() { this.playCalls++; this.paused = false; return this.page.playResult(this); }
  get currentTime() { return this._time; }
  set currentTime(value) { this.seeking = true; this._time = value; setImmediate(() => { this.seeking = false; this.emit('seeked'); }); }
  addEventListener(name, fn) { (this.listeners[name] = this.listeners[name] || []).push(fn); }
  removeEventListener(name, fn) { this.listeners[name] = (this.listeners[name] || []).filter(item => item !== fn); }
  emit(name) { [...(this.listeners[name] || [])].forEach(fn => fn({})); }
  remove() { const parent = this.parentElement; if (parent) { parent.children = parent.children.filter(child => child !== this); this.parentElement = null; } }
}

function harness() {
  const calls = [], created = [], timers = new Map(), listeners = {}, performed = [], toggles = [];
  let nextTimer = 0, renders = 0;
  const page = {
    visibility: 'visible', honour: true, snapBack: false, hold: null, states: {},
    onSource(video) {
      const raw = video.attrs.src, match = /#t=([0-9.]+)/.exec(raw), frags = /frags=(\d+)/.exec(raw);
      setImmediate(() => {
        video.duration = (frags ? Number(frags[1]) : 0) * 2;
        video._time = page.honour && match ? Number(match[1]) : 0;
        video.emit('canplay');
      });
    },
    playResult(video) {
      if (page.hold) return page.hold.then(() => { if (page.snapBack) video._time = 0; });
      if (page.snapBack) video._time = 0;
      return Promise.resolve();
    }
  };
  const context = vm.createContext({
    console, AbortController, Promise,
    document: {
      readyState: 'complete',
      get visibilityState() { return page.visibility; },
      addEventListener(name, fn) { listeners[name] = fn; },
      getElementById: () => null,
      createElement(tag) { assert.equal(tag, 'video'); const video = new FakeVideo(page); created.push(video); return video; }
    },
    setTimeout(fn, delay) { const id = ++nextTimer; timers.set(id, { fn, delay }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval(fn, delay) { const id = ++nextTimer; timers.set(id, { fn, delay, interval: true }); return id; },
    fetch(url, init) {
      calls.push({ url, init });
      const camera = new URL(url, 'https://nvr.test').searchParams.get('camera_id');
      return Promise.resolve().then(() => { const answer = page.states[camera]; return typeof answer === 'function' ? answer() : answer || reply(200, { available: false }); });
    },
    performSeek(time, generation) { performed.push([time.getTime(), generation]); },
    togglePlayPause() { toggles.push(1); },
    renderTimeline() { renders++; }
  });
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/playback-seek-session.js', 'web/static/js/timeline-refresh.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(read(file), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  const seeks = [];
  context.__seek = time => { seeks.push(time.getTime()); return true; };
  context.__perform = (time, generation, preferred) => { performed.push(preferred === undefined ? [time.getTime(), generation] : [time.getTime(), generation, preferred]); };
  context.__toggle = () => { toggles.push(1); };
  run('openRecOriginalPerformSeek = __perform; openRecOriginalToggle = __toggle; openRecOriginalSeekToTime = __seek');
  run('selectedCameras = ["a"]; allCameras = [{id:"a",name:"Front"}]; currentDate = new Date();');
  const cell = new Cell();
  const watch = (video, { frags = 50, current = 98, playing = true } = {}) => {
    video.attrs.src = snapshot('id_open1', frags); video.duration = frags * 2; video._time = current; video.paused = false; video.style.display = 'block';
    video.style.cssText = 'width:100%;'; video.className = 'timeline-video';
    cell.insertBefore(video, null);
    context.__video = video; run('videoPlayers = [__video]; isPlaying = ' + playing);
    context.attachPlaybackSession(video, 0, run('seekGeneration'));
    return video;
  };
  return {
    context, run, page, calls, created, cell, watch, timers, listeners, seeks, performed, toggles,
    renders: () => renders,
    segments: () => JSON.parse(run('JSON.stringify(timelineSegments)')),
    stateCalls: () => calls.filter(call => call.url.startsWith('/api/recordings/open/state')).length,
    poll: () => context.openRecPollOnce(),
    suppressPolling: () => run('openRecLastState = Date.now() + 1e9; openRecLastEnd = Date.now() + 1e9; openRecList = timelineSegments;')
  };
}

async function main() {
  // The tick is scheduled when the script loads.
  { const h = harness(); assert.ok([...h.timers.values()].some(timer => timer.interval && timer.fn.name === 'openRecTick' && timer.delay === 250)); }

  // State polling: one request per selected camera, shaped like a page request that is not a login renewal.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    assert.equal(await h.poll(), true);
    const { url, init } = h.calls[0];
    assert.equal(url, '/api/recordings/open/state?camera_id=a');
    assert.equal(init.credentials, 'same-origin');
    assert.equal(init.cache, 'no-store');
    assert.ok(init.signal);
    assert.equal(init.headers, undefined);
    const [entry] = h.segments();
    assert.deepEqual(entry, { camera_id: 'a', camera_name: 'Front', start_time: STARTED, end_time: entry.end_time, file_path: snapshot('id_open1', 50), size: 0, in_progress: true, open_id: 'id_open1', open_fragments: 50, open_duration_ms: 100000 });
    assert.ok(Number.isFinite(Date.parse(entry.end_time)));
    assert.equal(h.renders(), 1);

    // The same answer changes nothing; a newer fragment count moves the snapshot but keeps the object.
    h.run('globalThis.keep = timelineSegments[0]');
    assert.equal(await h.poll(), false);
    assert.equal(h.renders(), 1);
    h.page.states.a = () => reply(200, open('id_open1', 53));
    assert.equal(await h.poll(), true);
    assert.equal(h.run('timelineSegments[0] === keep'), true);
    assert.equal(h.segments()[0].file_path, snapshot('id_open1', 53));
    assert.equal(h.segments()[0].open_duration_ms, 106000);

    // A new open file (the muxer closed the old one) replaces the entry; published entries are left alone.
    h.run('timelineSegments.push({camera_id:"a",start_time:"2026-11-10T11:00:00.000Z",end_time:"2026-11-10T11:10:00.000Z",file_path:"/recordings/a/20261110/x.mp4",size:1})');
    h.page.states.a = () => reply(200, open('id_open2', 4));
    assert.equal(await h.poll(), true);
    assert.deepEqual(h.segments().map(segment => segment.file_path), [snapshot('id_open1', 53), '/recordings/a/20261110/x.mp4', snapshot('id_open2', 4)]);
    assert.deepEqual(h.segments().map(segment => !!segment.closing), [true, false, false]);

    // A transient failure keeps the entry; an answer that says nothing can be played removes it.
    for (const bad of [() => reply(500), () => reply(401), () => { throw new Error('offline'); }, () => reply(200, [])]) {
      h.page.states.a = bad;
      assert.equal(await h.poll(), false);
      assert.equal(h.segments().filter(segment => segment.in_progress).length, 2);
    }
    h.page.states.a = () => reply(200, { available: false, generation: 9 });
    assert.equal(await h.poll(), true);
    assert.deepEqual(h.segments().map(segment => !!segment.closing), [true, false, true]);
  }

  // A load of the day's list brings the open recordings with it; another day has none.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    const states = await h.run('openRecLoadStates(localDateKey(new Date()), ["a"])');
    h.context.__states = states;
    h.run('timelineSegments = []; openRecUseList(__states)');
    assert.deepEqual(h.segments().map(segment => segment.file_path), [snapshot('id_open1', 50)]);
    h.run('globalThis.keep = timelineSegments[0]');
    h.context.openRecTick(); await settleN(4);
    assert.equal(h.run('timelineSegments.length === 1 && timelineSegments[0] === keep'), true, 'the next poll keeps the entry');
    const asked = h.calls.length;
    assert.equal(await h.run('openRecLoadStates("2020-01-02", ["a"])'), null);
    assert.equal(h.calls.length, asked);
  }

  // Nothing is requested when the page should be quiet.
  for (const [name, setup] of [
    ['hidden tab', h => { h.page.visibility = 'hidden'; }],
    ['past day', h => h.run('currentDate = new Date(2020, 0, 2)')],
    ['no cameras', h => h.run('selectedCameras = []')],
    ['normal load pending', h => h.run('loadDataTimeoutId = 7')],
    ['normal load running', h => h.run('timelineAbort = {}')]
  ]) {
    const h = harness();
    setup(h);
    assert.equal(await h.poll(), false, name);
    assert.equal(h.calls.length, 0, name);
  }

  // An answer that arrives after the page changed day, cameras or load version is ignored.
  {
    const h = harness();
    let release;
    h.page.states.a = () => new Promise(resolve => { release = () => resolve(reply(200, open('id_open1', 50))); });
    const pending = h.poll();
    await settle();
    h.run('timelineRequestVersion++');
    release();
    assert.equal(await pending, false);
    assert.deepEqual(h.segments(), []);
  }

  // A normal load replaces the list: the entries are forgotten and polled again at once.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    h.run('timelineSegments = []');
    h.context.openRecTick();
    assert.equal(h.run('openRecEntries.size'), 0);
    await settleN(4);
    assert.equal(h.segments().length, 1);
  }

  // The block is drawn in whole ten second units from the start of the file and does not follow the clock: it ends at the
  // end of the unit that holds the end of the snapshot, and moves on only when the duration crosses a unit boundary.
  {
    const h = harness();
    const base = Date.parse(STARTED), endOf = () => Date.parse(h.segments()[0].end_time);
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    assert.equal(endOf(), base + 110000, '100 s of snapshot: the unit from 100 s to 110 s');
    const renders = h.renders();
    await new Promise(resolve => setTimeout(resolve, 5));
    h.suppressPolling();
    h.context.openRecTick();
    assert.equal(endOf(), base + 110000, 'time passing changes nothing');
    assert.equal(h.renders(), renders);
    h.page.states.a = () => reply(200, open('id_open1', 54));
    await h.poll();
    assert.equal(endOf(), base + 110000, '108 s: still the same unit');
    h.page.states.a = () => reply(200, open('id_open1', 55));
    await h.poll();
    assert.equal(endOf(), base + 120000, '110 s: the next unit');
    h.page.states.a = () => reply(200, open('id_open1', 1));
    h.run('timelineSegments = []; openRecEntries.clear()');
    await h.poll();
    assert.equal(endOf(), base + 10000, '2 s: the first unit');
  }

  // A click on the block of a file that has just been closed is held and made when the published recording is listed.
  {
    const h = harness();
    const base = Date.parse(STARTED);
    h.page.states.a = () => reply(200, open('id_open1', 20));
    await h.poll(); h.suppressPolling();
    h.page.states.a = () => reply(200, open('id_open2', 3));
    await h.poll();
    assert.deepEqual(h.segments().map(segment => !!segment.closing), [true, false]);
    h.run('lastSeekTime = 1');
    assert.equal(h.context.seekToTime(new Date(base + 20000)), true);
    assert.deepEqual(h.seeks, [], 'not made yet');
    assert.equal(h.run('openRecResume.time'), base + 20000);
    h.context.openRecTick();
    assert.deepEqual(h.seeks, [], 'the recording is not listed yet');
    h.run('timelineSegments.push({camera_id:\"a\",camera_name:\"Front\",start_time:\"' + STARTED + '\",end_time:\"' + new Date(base + 60000).toISOString() + '\",file_path:\"/recordings/a/20261110/x.mp4\",size:1})');
    h.context.openRecTick();
    assert.deepEqual(h.seeks, [base + 20000], 'made when it is listed');
    // The viewer seeks elsewhere first: the held click is dropped.
    h.seeks.length = 0;
    h.run('timelineSegments = timelineSegments.filter(segment => segment.in_progress); openRecResume = null');
    h.context.seekToTime(new Date(base + 30000));
    h.run('lastSeekTime = 2');
    h.context.openRecTick();
    assert.equal(h.run('openRecResume'), null);
  }

  // The published-segment refresh keeps the entries it did not ask for.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    const published = { camera_id: 'a', start_time: '2026-11-10T11:00:00.000Z', end_time: '2026-11-10T11:10:00.000Z', file_path: '/recordings/a/20261110/x.mp4', size: 1 };
    h.context.__next = [published];
    assert.equal(h.run('mergeRefreshedTimelineSegments(__next)'), true);
    assert.deepEqual(h.segments().map(segment => segment.file_path), ['/recordings/a/20261110/x.mp4', snapshot('id_open1', 50)]);
    h.context.__next = [published];
    assert.equal(h.run('mergeRefreshedTimelineSegments(__next)'), false);
    h.context.__next = [];
    assert.equal(h.run('mergeRefreshedTimelineSegments(__next)'), true);
    assert.deepEqual(h.segments().map(segment => segment.file_path), [snapshot('id_open1', 50)]);
  }

  // Playback starts at least ten seconds behind the end of the snapshot, once per source.
  {
    const h = harness(); h.suppressPolling();
    const video = h.watch(new FakeVideo(h.page), { frags: 50, current: 98, playing: false });
    h.context.openRecTick();
    assert.equal(video.currentTime, 90);
    video._time = 99;
    h.context.openRecTick();
    assert.equal(video.currentTime, 99, 'the same source is adopted once');
    // A new playback session on the same source (a second click at the live edge) is adopted again.
    video._time = 98; h.context.__video = video; h.run('seekGeneration++; videoPlayers = [__video]');
    h.context.attachPlaybackSession(video, 0, h.run('seekGeneration'));
    h.context.openRecTick();
    assert.equal(video.currentTime, 90);
    const early = h.watch(new FakeVideo(h.page), { frags: 50, current: 20, playing: false });
    h.context.openRecTick();
    assert.equal(early.currentTime, 20);
    const short = h.watch(new FakeVideo(h.page), { frags: 3, current: 5, playing: false });
    h.context.openRecTick();
    assert.equal(short.currentTime, 0);
    const published = h.watch(new FakeVideo(h.page), { current: 98, playing: false });
    published.attrs.src = '/recordings/a/20261110/x.mp4';
    h.context.openRecTick();
    assert.equal(published.currentTime, 98, 'a published recording is left alone');
  }

  // Near the end of a snapshot, a newer one is loaded into a second element and takes over where it plays.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h);                                  // adopts the source: 98 is within ten seconds of the end, so it moves to 90
    from._time = 98;
    h.page.states.a = () => reply(200, open('id_open1', 60));
    h.context.openRecTick();
    await settleN(8);
    assert.equal(h.created.length, 1);
    const to = h.created[0];
    assert.equal(to.attrs.src, snapshot('id_open1', 60) + '#t=98.25');
    assert.equal(to.playCalls, 1);
    assert.equal(to.className, 'timeline-video');
    assert.equal(to.style.cssText, 'width:100%;');
    assert.equal(to.style.display, 'block');
    assert.equal(to.muted, from.muted);
    assert.equal(h.run('videoPlayers[0] === __video'), false);
    h.context.__to = to;
    assert.equal(h.run('videoPlayers[0] === __to'), true);
    assert.equal(h.run('playbackSessions.get(__to).valid()'), true);
    assert.equal(from.getAttribute('src'), null);
    assert.equal(from.parentElement, null);
    assert.equal(to.parentElement, h.cell);
    assert.equal(h.cell.children.length, 1);
    assert.equal(h.run('playbackIntentVersion'), 0);
    // The new element is not moved back to ten seconds behind.
    to._time = 118;
    h.context.openRecTick();
    assert.equal(to.currentTime, 118);
  }

  // The leading camera moves on while the replacement starts decoding.
  for (const duration of [120, 99, Infinity]) {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 60));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page));
    await adopt(h); from._time = 98;
    h.run(`allCameras.push({id:'b'}); selectedCameras.push('b');
      videoPlayers.push({paused:false,currentTime:86});
      playbackSessions.set(videoPlayers[1], {video:videoPlayers[1],valid:()=>true,
        position:()=>Date.parse('${STARTED}')+12000+videoPlayers[1].currentTime*1000})`);
    h.page.playResult = video => {
      video.duration = duration;
      h.run('videoPlayers[1].currentTime = 87.5');
      return Promise.resolve();
    };
    await h.run('openRecSwap(__video,0,openRecSourceOf(__video))');
    if (duration !== 120) {
      assert.equal(h.run('videoPlayers[0]'), from, 'keep the old video when the new one cannot catch up');
      assert.equal(h.created[0].currentTime, 98.25, 'never seek into unread data');
      continue;
    }
    assert.equal(h.run('videoPlayers[0].currentTime'), 99.5);
    assert.notEqual(h.run('videoPlayers[0]'), from);
  }

  // Nothing newer yet: no second element, and the next tick does not ask again at once.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h); from._time = 98;
    const before = h.stateCalls();
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), before + 1);
    assert.equal(h.created.length, 0);
    h.context.openRecTick();
    await settleN(2);
    assert.equal(h.stateCalls(), before + 1, 'backs off');
    h.context.__from = from;
    h.run('openRecRetryAt.delete(__from)');
    h.page.states.a = () => reply(200, open('id_open1', 55));
    h.context.openRecTick();
    await settleN(8);
    assert.equal(h.created.length, 1);
  }

  // The muxer closed the file (another id): the old snapshot is played out, no swap is tried.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h); from._time = 98;
    h.page.states.a = () => reply(200, open('id_other', 3));
    h.context.openRecTick();
    await settleN(4);
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.created.length, 0);
    assert.equal(h.stateCalls(), 2);
  }

  // A browser that cannot seek into the file (Firefox) keeps the old element and does not try again.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h); from._time = 98;
    h.page.honour = false; h.page.snapBack = true;
    h.page.states.a = () => reply(200, open('id_open1', 60));
    h.context.openRecTick();
    await settleN(8);
    assert.equal(h.created.length, 1);
    assert.equal(h.created[0].parentElement, null);
    assert.equal(h.created[0].getAttribute('src'), null);
    assert.equal(h.run('videoPlayers[0] === __video'), true);
    assert.equal(from.getAttribute('src'), snapshot('id_open1', 50));
    for (let i = 0; i < 3; i++) { h.context.openRecTick(); await settleN(4); }
    assert.equal(h.created.length, 1);
  }

  // The user seeks while the swap is in progress: the new element is dropped and nothing is rebound.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h); from._time = 98;
    let release;
    h.page.hold = new Promise(resolve => { release = resolve; });
    h.page.states.a = () => reply(200, open('id_open1', 60));
    h.context.openRecTick();
    await settleN(8);
    assert.equal(h.created.length, 1);
    h.run('seekGeneration++');
    release();
    await settleN(4);
    assert.equal(h.created[0].parentElement, null);
    assert.equal(h.run('videoPlayers[0] === __video'), true);
  }

  // The muxer closes the file right after the swap, so the server no longer has the snapshot and the new element fails before
  // the page has seen it playing. Playback continues in the published recording from the same position, without a message.
  for (const seen of ['error first', 'closing first', 'not closed', 'paused']) {
    const h = harness(), errors = [];
    h.context.playbackError = message => errors.push(message);
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    const old = h.watch(new FakeVideo(h.page));
    h.suppressPolling();
    await adopt(h); old._time = 98;
    h.page.states.a = () => reply(200, open('id_open1', 60));
    h.context.openRecTick();
    await settleN(8);
    const video = h.created[0];
    assert.equal(h.run('videoPlayers[0]') === video && video !== old, true, 'swapped');
    const at = Date.parse(STARTED) + video.currentTime * 1000;
    if (seen !== 'not closed') h.page.states.a = () => reply(200, open('id_open2', 1, { started_at: '2026-11-10T12:02:00.000Z' }));
    if (seen === 'closing first') await h.poll();
    if (seen === 'paused') h.run('isPlaying = false');
    video.emit('error');
    if (seen === 'paused') { assert.equal(errors.length, 1, 'nothing to continue: the message is shown at once'); continue; }
    assert.deepEqual(errors, [], seen + ': no message yet');
    assert.equal(h.run('isPlaying'), true, seen + ': the viewer still wants to play');
    if (seen !== 'closing first') await h.poll();
    [...h.timers.values()].filter(timer => timer.delay === 3000).forEach(timer => timer.fn());
    if (seen === 'not closed') { assert.equal(errors.length, 1, 'a real failure is still reported'); assert.equal(h.run('isPlaying'), false); continue; }
    assert.deepEqual(errors, [], seen + ': no message');
    h.run(`timelineSegments.push({camera_id:"a",camera_name:"Front",start_time:"${STARTED}",end_time:"2026-11-10T12:02:00.000Z",file_path:"/recordings/a/20261110/x.mp4",size:1})`);
    h.context.openRecTick();
    assert.deepEqual(h.seeks, [at], seen + ': continues in the published recording');
  }

  // No swap when playback is paused, or when the snapshot is not close to its end.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 98 });
    await adopt(h); from._time = 98;
    h.run('isPlaying = false');
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), 1);
    h.run('isPlaying = true'); from._time = 60;
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), 1);
    from.paused = true; from._time = 98;
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), 1);
  }

  // The muxer closes the file while the viewer is playing it: playback moves on to the published recording at the
  // same moment once the timeline lists it, and gives up if the viewer seeks elsewhere or the day is reloaded.
  {
    const published = { camera_id: 'a', camera_name: 'Front', start_time: STARTED, end_time: '2026-11-10T12:10:00.000Z', file_path: '/recordings/a/20261110/y.mp4', size: 1 };
    const rotate = async (h, answer) => {
      h.page.states.a = () => reply(200, open('id_open1', 50));
      await h.poll(); h.suppressPolling();
      const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 40 });
      await adopt(h);
      h.page.states.a = answer;
      await h.poll();
      return from;
    };
    const atTime = Date.parse(STARTED) + 40000;
    const resume = h => h.run('openRecResume');
    const step = h => { h.context.openRecTick(); };

    // Another open file: wait for the published one, ask for a timeline refresh, then seek to the same moment.
    {
      const h = harness();
      await rotate(h, () => reply(200, open('id_open2', 3)));
      assert.equal(resume(h).camera, 'a');
      assert.equal(resume(h).time, atTime);
      step(h);
      assert.deepEqual(h.seeks, []);
      h.run('openRecResume.nudgeAt = 0');
      step(h);
      assert.ok([...h.timers.values()].some(timer => timer.fn.name === 'timelineRefreshTick' && timer.delay === 0));
      assert.ok(resume(h).nudgeAt > Date.now());
      h.run('timelineSegments.push(' + JSON.stringify(published) + ')');
      step(h);
      assert.deepEqual(h.seeks, [atTime]);
      assert.equal(resume(h), null);
      step(h);
      assert.deepEqual(h.seeks, [atTime], 'one seek only');
    }

    // The session ended: same hand-off.
    { const h = harness(); await rotate(h, () => reply(200, { available: false })); assert.equal(resume(h).time, atTime); }

    // Playback had already stopped on the media error of the unreadable snapshot: still handed on.
    {
      const h = harness();
      h.page.states.a = () => reply(200, open('id_open1', 50));
      await h.poll(); h.suppressPolling();
      const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 40 });
      await adopt(h);
      from.paused = true; from.error = { code: 4 }; h.run('isPlaying = false');
      step(h);
      h.page.states.a = () => reply(200, open('id_open2', 3));
      await h.poll();
      assert.equal(resume(h).time, atTime);
    }

    // Not playing (paused by the viewer): nothing is resumed.
    {
      const h = harness();
      h.page.states.a = () => reply(200, open('id_open1', 50));
      await h.poll(); h.suppressPolling();
      const from = h.watch(new FakeVideo(h.page), { frags: 50, current: 40 });
      await adopt(h);
      from.paused = true; h.run('isPlaying = false');
      step(h);
      h.page.states.a = () => reply(200, open('id_open2', 3));
      await h.poll();
      assert.equal(resume(h), null);
    }

    // A seek elsewhere, a reloaded day or a minute without the recording ends the wait.
    for (const cancel of [h => h.run('lastSeekTime = 123'), h => h.run('timelineSegments = []'), h => h.run('openRecResume.until = 0')]) {
      const h = harness();
      await rotate(h, () => reply(200, open('id_open2', 3)));
      cancel(h);
      h.run('timelineSegments.push(' + JSON.stringify(published) + ')');
      step(h);
      assert.deepEqual(h.seeks, []);
      assert.equal(resume(h), null);
    }
  }

  // The block of a file the muxer just closed stays until the published recording is listed, so it does not vanish.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    h.page.states.a = () => reply(200, open('id_open2', 3, { started_at: '2026-11-10T12:10:00.000Z' }));
    await h.poll();
    assert.deepEqual(h.segments().map(segment => segment.file_path), [snapshot('id_open1', 50), snapshot('id_open2', 3)]);
    assert.deepEqual(h.segments().map(segment => !!segment.closing), [true, false]);
    assert.equal(h.run('openRecEntries.size'), 1);
    h.context.__next = [];
    assert.equal(h.run('mergeRefreshedTimelineSegments(__next)'), false, 'a refresh keeps both blocks');
    assert.equal(h.segments().length, 2);
    h.context.openRecTick();
    assert.ok(![...h.timers.values()].some(timer => timer.fn.name === 'timelineRefreshTick' && timer.delay === 0), 'no nudge yet');
    h.run('openRecClosing[0].nudgeAt = 0');
    h.context.openRecTick();
    assert.ok([...h.timers.values()].some(timer => timer.fn.name === 'timelineRefreshTick' && timer.delay === 0));
    const published = { camera_id: 'a', camera_name: 'Front', start_time: '2026-11-10T12:00:01.000Z', end_time: '2026-11-10T12:10:00.000Z', file_path: '/recordings/a/20261110/y.mp4', size: 1 };
    h.run('timelineSegments.push(' + JSON.stringify(published) + ')');
    h.context.openRecTick();
    assert.deepEqual(h.segments().map(segment => segment.file_path), [snapshot('id_open2', 3), '/recordings/a/20261110/y.mp4']);
    assert.equal(h.run('openRecClosing.length'), 0);
    assert.ok(h.renders() > 0);
  }
  for (const [name, end] of [['a minute passes', h => h.run('openRecClosing[0].until = 0')], ['the list is replaced', h => h.run('timelineSegments = []')]]) {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    h.page.states.a = () => reply(200, { available: false });
    await h.poll();
    assert.equal(h.run('openRecClosing.length'), 1, name);
    end(h);
    h.context.openRecTick();
    assert.equal(h.run('openRecClosing.length'), 0, name);
    assert.equal(h.segments().filter(segment => segment.closing).length, 0, name);
  }

  // A seek into the last ten seconds of the open snapshot starts ten seconds before its end; nothing else is moved.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    const base = Date.parse(STARTED);
    const seekAt = seconds => { h.context.performSeek(new Date(base + seconds * 1000)); return h.performed.pop(); };
    assert.deepEqual(seekAt(98), [base + 90000, 0]);
    assert.equal(h.run('currentTimePosition'), base + 90000);
    h.run('currentTimePosition = null');
    assert.deepEqual(seekAt(90), [base + 90000, 0]);
    assert.deepEqual(seekAt(50), [base + 50000, 0]);
    assert.deepEqual(seekAt(-5), [base - 5000, 0]);
    assert.equal(h.run('currentTimePosition'), null);
    h.context.performSeek(new Date(base + 98000), 7);
    assert.deepEqual(h.performed.pop(), [base + 90000, 7]);
    h.context.performSeek(new Date(base + 98000), 5, '/recordings/a/20261110/next.mp4');
    assert.deepEqual(h.performed.pop(), [base + 90000, 5, '/recordings/a/20261110/next.mp4'], 'the chunk the continuation named is passed on');
    h.run('timelineSegments[0].end_time = new Date(' + (base + 95000) + ').toISOString()');
    assert.deepEqual(seekAt(98), [base + 98000, 0], 'a time after the block is left alone');
    h.run('timelineSegments[0].end_time = new Date().toISOString(); allCameras = [{id:"a",name:"Front"},{id:"b",name:"Back"}]; selectedCameras = ["a","b"]');
    assert.deepEqual(seekAt(98), [base + 90000, 0], 'a missing camera does not prevent backing off');
    h.run(`timelineSegments.push({camera_id:'b',file_path:'/recordings/b.mp4',
      start_time:'${STARTED}',end_time:new Date(${base + 120000}).toISOString()})`);
    assert.deepEqual(seekAt(102), [base + 102000, 0], 'only published footage covers this amber unit');
  }

  // Play after playback ran dry inside the open block starts again from the selected position.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll(); h.suppressPolling();
    const base = Date.parse(STARTED);
    h.run('isPlaying = false; currentTimePosition = ' + (base + 50000));
    h.context.togglePlayPause();
    assert.deepEqual(h.seeks, [base + 50000]);
    assert.equal(h.toggles.length, 0);
    const original = [
      ['a position outside the open block', h => h.run('currentTimePosition = ' + (base - 60000))],
      ['no position', h => h.run('currentTimePosition = null')],
      ['playing', h => h.run('isPlaying = true')],
      ['a seek about to start', h => h.run('seekTimeoutId = 5')],
      ['a load in progress', h => h.run('mediaCleanups.push(() => {})')]
    ];
    for (const [name, setup] of original) {
      const g = harness();
      g.page.states.a = () => reply(200, open('id_open1', 50));
      await g.poll(); g.suppressPolling();
      g.run('isPlaying = false; currentTimePosition = ' + (base + 50000));
      setup(g);
      g.context.togglePlayPause();
      assert.equal(g.toggles.length, 1, name);
      assert.deepEqual(g.seeks, [], name);
    }
    const g = harness();
    g.page.states.a = () => reply(200, open('id_open1', 50));
    await g.poll(); g.suppressPolling();
    g.watch(new FakeVideo(g.page), { frags: 50, current: 20, playing: false });
    g.run('currentTimePosition = ' + (base + 50000));
    g.context.togglePlayPause();
    assert.equal(g.toggles.length, 1, 'a valid session');
    assert.deepEqual(g.seeks, []);
  }

  // While an open snapshot plays, the state is asked for every second; otherwise every five.
  {
    const h = harness();
    h.page.states.a = () => reply(200, open('id_open1', 50));
    await h.poll();
    h.run('openRecList = timelineSegments');
    const video = h.watch(new FakeVideo(h.page), { frags: 50, current: 20 });
    const before = h.stateCalls();
    h.run('openRecLastState = Date.now() - 1500; openRecLastEnd = Date.now() + 1e9');
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), before + 1);
    video.paused = true; h.run('isPlaying = false; openRecLastState = Date.now() - 1500');
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), before + 1);
    h.run('openRecLastState = Date.now() - 5500');
    h.context.openRecTick();
    await settleN(4);
    assert.equal(h.stateCalls(), before + 2);
  }

  // The script must not renew the login session, reload the day or rebuild the grid, and the page must load it.
  const source = read('web/static/js/playback-open-recording.js');
  for (const forbidden of ['updateVideoGrid', 'loadTimelineData', 'performLoadTimelineData', '/api/download', 'innerHTML', 'X-SimpleNVR-Background']) assert.ok(!source.includes(forbidden), forbidden);
  assert.ok(source.includes('/api/recordings/open/'));
  const html = read('web/templates/index.html');
  assert.ok(html.indexOf('/static/js/playback-open-recording.js') > html.indexOf('/static/js/playback-seek-session.js'));
  assert.ok(html.indexOf('/static/js/playback-open-recording.js') > html.indexOf('/static/js/timeline-refresh.js'));

  console.log('Open recording playback regressions passed in ' + process.env.TZ);
}

main().catch(error => { console.error(error); process.exit(1); });
