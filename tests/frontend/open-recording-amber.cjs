'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// The part of an open block that cannot be played yet (issue 53): the last ten seconds of the latest snapshot, or the
// whole block of a file that has just been closed. The timeline draws it amber (open-recording-amber-canvas.cjs) and a
// click inside it is ignored.
const STARTED = '2026-11-10T12:00:00.000Z', base = Date.parse(STARTED);

function harness(cameras = ['a']) {
  const context = vm.createContext({
    console, Promise, AbortController, Date, Math, Number,
    document: { readyState: 'complete', visibilityState: 'visible', addEventListener() {} },
    setTimeout() { return 0; }, clearTimeout() {}, setInterval() { return 0; },
    fetch: () => Promise.resolve({ ok: false }),
    performSeek() {}, togglePlayPause() {}, renderTimeline() {}
  });
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/playback-seek-session.js', 'web/static/js/timeline-refresh.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  run('allCameras = [{id:"a",name:"Front"},{id:"b",name:"Back"}]; selectedCameras = ' + JSON.stringify(cameras) + '; currentDate = new Date();');
  const entry = (extra = {}) => ({ camera_id: 'a', camera_name: 'Front', start_time: STARTED, end_time: new Date(base + 52000).toISOString(), file_path: '/api/recordings/open/id1/snapshot.mp4?frags=20', size: 0, in_progress: true, open_id: 'id1', open_fragments: 20, open_duration_ms: 40000, ...extra });
  const set = list => run('timelineSegments.length = 0; timelineSegments.push(...' + JSON.stringify(list) + ')');
  const spans = () => JSON.parse(run('JSON.stringify(openRecUnplayableSpans())'));
  const at = seconds => run('openRecUnplayableAt(new Date(' + (base + seconds * 1000) + '))');
  return { run, entry, set, spans, at };
}

{
  // A running file: the last ten seconds of the snapshot up to now.
  const h = harness();
  h.set([h.entry()]);
  assert.deepEqual(h.spans(), [{ camera_id: 'a', start: base + 30000, end: base + 52000 }]);
  assert.equal(h.at(29.9), false);
  assert.equal(h.at(30), true);
  assert.equal(h.at(51.9), true);
  assert.equal(h.at(52), false, 'the end of the block is not in it');
  assert.equal(h.at(5), false);
  assert.equal(h.run('openRecUnplayableAt(null)'), false);
  assert.equal(h.run('openRecUnplayableAt(new Date(NaN))'), false);
}

{
  // A file shorter than ten seconds is amber from its start; a block with no length or no valid time draws nothing.
  const h = harness();
  h.set([h.entry({ open_duration_ms: 6000 })]);
  assert.deepEqual(h.spans(), [{ camera_id: 'a', start: base, end: base + 52000 }]);
  h.set([h.entry({ end_time: STARTED })]);
  assert.deepEqual(h.spans(), []);
  h.set([h.entry({ start_time: 'invalid' })]);
  assert.deepEqual(h.spans(), []);
}

{
  // A file that has just been closed: all of it, until its published recording replaces it.
  const h = harness();
  h.set([h.entry({ closing: true })]);
  assert.deepEqual(h.spans(), [{ camera_id: 'a', start: base, end: base + 52000 }]);
  assert.equal(h.at(10), true);
}

{
  // Published recordings are never amber.
  const h = harness();
  h.set([{ camera_id: 'a', start_time: STARTED, end_time: new Date(base + 60000).toISOString(), file_path: '/recordings/a/20261110/x.mp4', size: 1 }]);
  assert.deepEqual(h.spans(), []);
  assert.equal(h.at(30), false);
}

{
  // Cameras: only selected cameras count, and published footage of another selected camera at that time keeps the click.
  const h = harness(['b']);
  h.set([h.entry()]);
  assert.equal(h.at(40), false, 'camera a is not selected');
  const g = harness(['a', 'b']);
  g.set([g.entry()]);
  assert.equal(g.at(40), true);
  g.set([g.entry(), { camera_id: 'b', start_time: STARTED, end_time: new Date(base + 60000).toISOString(), file_path: '/recordings/b/20261110/y.mp4', size: 1 }]);
  assert.equal(g.at(40), false, 'camera b has published footage there');
  assert.equal(g.at(61), false);
}

console.log('Open recording unplayable span regressions passed in ' + process.env.TZ);
