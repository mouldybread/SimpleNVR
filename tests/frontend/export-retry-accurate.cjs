// Issue #55: a Copy refusal with no safe cut offers Retry as Accurate; no other failure does.
const assert = require('node:assert/strict');
const {environment, view, response} = require('./export-ui-fixture.cjs');
const list = () => Promise.resolve(response(200, {jobs: []}));
const RETRY = n => n.text === 'Retry as Accurate';
const SAVE = n => n.text === 'Download prepared video';
const refuse = planStatus => () => response(422, 'refused', planStatus ? {'X-Export-Plan-Status': planStatus} : {});

async function session(replies, mode) {
  const bodies = [];
  const env = environment((url, options) => {
    if (url !== '/api/exports/create') return list();
    bodies.push(JSON.parse(options.body));
    return Promise.resolve(replies[Math.min(bodies.length, replies.length) - 1]());
  });
  if (mode) env.run(`exportSetMode('${mode}')`);
  const done = env.run('startExportDownloads()'); await env.flush(); await done;
  return {env, bodies};
}

(async () => {
  // 1. unsafe-cut in Copy: one button; one click re-sends the same range as Accurate; a second refusal offers no more retries.
  {
    const {env, bodies} = await session([refuse('unsafe-cut'), refuse('profile')]);
    const j = env.jobs()[0];
    assert.equal(j.state, 'failed'); assert.equal(env.all(RETRY).length, 1, 'one retry button after an unsafe-cut Copy refusal');
    const button = env.all(RETRY)[0];
    button.click(); button.click(); await env.flush();
    assert.equal(bodies.length, 2, 'a double click sends one retry');
    assert.equal(bodies[0].mode, 'copy'); assert.equal(bodies[1].mode, 'accurate');
    for (const key of ['camera_id', 'start_time', 'end_time']) assert.equal(bodies[1][key], bodies[0][key], `${key} is unchanged`);
    assert.equal(j.mode, 'accurate'); assert.equal(j.state, 'failed'); assert.equal(env.all(RETRY).length, 0, 'no second retry');
  }
  // 2. A successful retry ends as a normal ready download with no retry button.
  {
    const {env, bodies} = await session([refuse('unsafe-cut'), () => response(202, view('a', 'ready'))]);
    env.all(RETRY)[0].click(); await env.flush();
    const j = env.jobs()[0];
    assert.equal(bodies[1].mode, 'accurate'); assert.equal(j.state, 'ready');
    assert.equal(env.all(SAVE).length, 1); assert.equal(env.all(RETRY).length, 0);
  }
  // 3. No retry for a profile refusal, a refusal with no plan status, or an Accurate request.
  for (const [name, replies, mode] of [
    ['profile', [refuse('profile')], null],
    ['no plan status', [refuse('')], null],
    ['unsafe-cut in Accurate', [refuse('unsafe-cut')], 'accurate'],
  ]) {
    const {env, bodies} = await session(replies, mode);
    assert.equal(env.jobs()[0].state, 'failed', name); assert.equal(env.all(RETRY).length, 0, `${name}: no retry button`); assert.equal(bodies.length, 1, name);
  }
  console.log('PASS retry as Accurate: offered only for a Copy unsafe-cut refusal, re-sends the same camera and range once, never for profile, missing status or Accurate');
})().catch(error => { console.error(error); process.exit(1); });