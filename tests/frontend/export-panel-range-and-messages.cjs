// Issue #26: the export range is created by a timeline selection made after the panel
// opened with no time selected, and failure text only claims "creation may be unknown"
// when no definite HTTP answer arrived.
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path'), vm = require('node:vm');
const {environment, letterId, view, response} = require('./export-ui-fixture.cjs');
const seekSource = fs.readFileSync(path.join(__dirname, '../../web/static/js/playback-seek-session.js'), 'utf8');
const UNKNOWN = 'Creation may be unknown if the response was lost; there is no automatic retry.';
const T = Date.parse('2026-11-21T12:00:00Z'), T2 = Date.parse('2026-11-21T15:00:00Z');
const list = () => Promise.resolve(response(200, {jobs: []}));
// The playback state seekToTime touches, without the video grid; the export fixture owns currentTimePosition.
const SEEK_STATE = 'var pendingEventNavigation=null,isUpdatingGrid=false,pendingSeekTime=null,lastSeekTime=null,seekGeneration=0,seekTimeoutId=null;function cancelPlaybackTasks(){seekGeneration++;}function playbackError(){}function performSeek(){}';
function withSeek(fetcher = list) {
  const env = environment(url => { if (url === '/api/exports/list') return fetcher(url); throw Error('unexpected ' + url); });
  env.run(SEEK_STATE); vm.runInContext(seekSource, env.context, {filename: 'web/static/js/playback-seek-session.js'});
  env.run('currentTimePosition=null;downloadStartTime=null;downloadEndTime=null');
  return env;
}
const range = env => JSON.parse(env.run('JSON.stringify([downloadStartTime?.getTime() ?? null, downloadEndTime?.getTime() ?? null])'));
const seek = (env, ms) => env.run(`seekToTime(new Date(${ms}))`);

(async () => {
  // 1. Opened with no time selected: toast kept, no box; the next selected point creates the default range.
  {
    const env = withSeek();
    env.run('openExportPanel()'); await env.flush();
    assert.deepEqual(env.notices, [['error', 'Select a time on the timeline first']]);
    assert.equal(env.find('timeline-range-overlay').hidden, true); assert.deepEqual(range(env), [null, null]);
    seek(env, T);
    assert.deepEqual(range(env), [T - 600000, T + 600000], 'a selected point creates the default range');
    assert.equal(env.run("JSON.stringify(exportInitialRange)"), JSON.stringify({start: T - 600000, end: T + 600000}));
    assert.equal(env.find('timeline-range-overlay').hidden, false, 'the range box appears without reopening');
    assert.match(env.find('download-start-display').textContent, /2026/);
    env.run('adjustDownloadBoundary("start",-1)'); env.run('resetDownloadTimeRange()');
    assert.deepEqual(range(env), [T - 600000, T + 600000], 'Reset range returns to the range made by the seek');

    // An existing range is never changed by a later seek.
    env.run('adjustDownloadBoundary("end",1)'); const moved = range(env);
    seek(env, T2); assert.deepEqual(range(env), moved, 'an existing range is untouched by a later seek');

    // Close and reopen still re-centres on the playhead, with no new toast.
    env.run('closeExportPanel()'); assert.equal(env.find('timeline-range-overlay').hidden, true);
    env.run('openExportPanel()'); await env.flush();
    assert.deepEqual(range(env), [T2 - 600000, T2 + 600000], 'reopen still centres on the playhead'); assert.equal(env.notices.length, 1);
    assert.equal(env.find('timeline-range-overlay').hidden, false);
  }
  // 2. No change while an export batch is running, or while the panel is closed.
  {
    const env = withSeek();
    env.run('openExportPanel()'); await env.flush();
    env.run('exportUiBatch={running:true,jobs:[]}'); seek(env, T);
    assert.deepEqual(range(env), [null, null], 'a running export is never changed by a seek');
    assert.equal(env.run('exportInitialRange'), null);
    env.run('exportUiBatch=null;closeExportPanel()'); seek(env, T);
    assert.deepEqual(range(env), [null, null], 'a seek with the panel closed sets no range');
  }
  // 3. seekToTime still works when export-ui.js is not loaded.
  {
    const context = vm.createContext({setTimeout: () => 1, clearTimeout() {}});
    vm.runInContext(SEEK_STATE + ';var currentTimePosition=null;', context); vm.runInContext(seekSource, context);
    assert.equal(vm.runInContext(`seekToTime(new Date(${T}))`, context), true);
    assert.equal(vm.runInContext('currentTimePosition', context), T);
  }

  // 4. Failure text: a definite HTTP refusal shows only its plain-language reason.
  const failure = async (fetcher, timers) => {
    const env = environment((url, options) => url === '/api/exports/create' ? fetcher(options) : list());
    const done = env.run('startExportDownloads()'); await env.flush();
    if (timers) await env.fire(timers);
    await done; return env.jobs()[0];
  };
  for (const [status, headers, reason] of [[503, {}, 'Prepared exports are unavailable; check NVR_EXPORT_SCRATCH_DIR, recording metadata, or a server restart.'],
    [429, {}, 'Every retained export is ready or still preparing. Download and release one, or wait for one to expire.'],
    [422, {'X-Export-Plan-Status': 'profile'}, 'These recordings differ in resolution or audio settings, so they cannot be joined in either mode. Choose a range within one set of settings.'],
    [422, {}, 'Copy cannot cut this range safely: the nearest keyframe is too far away. Choose Accurate or a wider range.'],
    [422, {'X-Export-Plan-Status': 'gap'}, 'The start or end of the range has no recording; choose a range that begins and ends inside recorded footage.']]) {
    const j = await failure(() => Promise.resolve(response(status, 'refused', headers)));
    assert.equal(j.state, 'failed'); assert.equal(j.status.textContent, reason, `HTTP ${status} shows only the plain reason`);
    assert.ok(!j.status.textContent.includes('Creation may be unknown'), `HTTP ${status} has no unknown-creation sentence`);
    assert.equal(j.cancel.disabled, true);
  }
  // Network error, timeout and unreadable response keep it.
  {
    const network = await failure(() => Promise.reject(new TypeError('Failed to fetch')));
    assert.equal(network.status.textContent, `Failed to fetch ${UNKNOWN}`, 'a network error keeps the sentence');
    const timeout = await failure(options => new Promise((_, reject) => options.signal.addEventListener('abort', () => reject(Error('The operation was aborted.')))), 45000);
    assert.equal(timeout.status.textContent, `The operation was aborted. ${UNKNOWN}`, 'a timeout keeps the sentence');
    const invalid = await failure(() => Promise.resolve(response(202, 'not json')));
    assert.equal(invalid.status.textContent, `Invalid export JSON ${UNKNOWN}`, 'an unreadable response keeps the sentence');
  }
  // A failure after the server job exists still offers cancellation.
  {
    const env = environment(url => {
      if (url === '/api/exports/create') return Promise.resolve(response(202, view('a', 'queued')));
      if (url === `/api/exports/status?id=${letterId('a')}`) return Promise.resolve(response(503, 'stopping'));
      return list();
    });
    const done = env.run('startExportDownloads()'); await env.flush(); await env.fire(1500); await done;
    const j = env.jobs()[0];
    assert.match(j.status.textContent, /Use the button below to cancel the server job/); assert.ok(!j.status.textContent.includes('Creation may be unknown'));
    assert.equal(j.cancel.disabled, false); assert.equal(j.cancel.textContent, 'Cancel server job');
  }

  // 5. The queue read on open already learns that prepared exports are disabled (503): Queue is disabled with a reason.
  {
    let disabled = true;
    const env = withSeek(() => Promise.resolve(disabled ? response(503, 'Prepared exports unavailable') : response(200, {jobs: []})));
    env.run('currentTimePosition=' + T); env.run('openExportPanel()'); await env.flush();
    assert.equal(env.find('export-start-btn').disabled, true, 'Queue is disabled when the server reports exports unavailable');
    assert.match(env.find('export-queue-list').textContent, /Queueing is disabled/);
    env.run('updateDownloadTimeDisplay()'); assert.equal(env.find('export-start-btn').disabled, true, 'range edits do not re-enable Queue');
    disabled = false; await env.run('refreshExportQueue()');
    assert.equal(env.find('export-start-btn').disabled, false, 'a successful refresh re-enables Queue');
    const other = withSeek(() => Promise.resolve(response(401, 'no')));
    other.run('openExportPanel()'); await other.flush();
    assert.equal(other.find('export-start-btn').disabled, false, 'only 503 disables Queue');
  }
  console.log('PASS export panel: seek creates the default range only when open, empty and idle; reset, reopen and no-export-script seeks; definite HTTP refusals without the unknown-creation sentence; network, timeout and invalid responses keep it; 503 queue read disables Queue');
})().catch(e => { console.error(e); process.exitCode = 1; });
