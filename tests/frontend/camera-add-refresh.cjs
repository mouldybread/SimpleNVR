'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');

// Issue 114: a camera added in the web interface appears in every camera list that is on the page, and in the
// timeline selector, selected when fewer than four cameras are. The real cameras.js and playback-camera-date.js run
// against a small page stub.
const listHtml = ids => ids.map(id => '<div class="camera-box" data-camera-id="' + id + '"><span class="camera-title">Cam ' + id + '</span></div>').join('');
const settle = async () => { for (let i = 0; i < 12; i++) await new Promise(resolve => setImmediate(resolve)); };

function harness({ main = true, modal = true, known = ['a', 'b'], selected = ['a', 'b'], saved = null } = {}) {
  const list = () => ({ innerHTML: '', querySelectorAll: () => [] });
  const lists = { 'camera-list': main ? list() : null, 'modal-camera-list': modal ? list() : null };
  const forms = { 'add-camera-form': { onsubmit: null, reset() {} }, 'go2rtc-form': { onsubmit: null, reset() {} } };
  const messages = [], stored = {}, requests = [];
  stored.selectedCameras = JSON.stringify(saved === null ? selected : saved);
  const answer = listHtml([...known, 'c']);
  const sandbox = {
    console: { error() {}, warn() {} },
    document: {
      hidden: false,
      addEventListener() {},
      querySelectorAll: () => [],
      getElementById: id => (id in forms ? forms[id] : id in lists ? lists[id] : null)
    },
    FormData: class {},
    fetch: url => { requests.push(url); return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(answer) }); },
    DOMParser: class {
      parseFromString(text) {
        const boxes = [...text.matchAll(/data-camera-id="([^"]+)"><span class="camera-title">([^<]*)</g)]
          .map(match => ({ getAttribute: () => match[1], querySelector: () => ({ textContent: match[2] }) }));
        return { querySelectorAll: () => boxes };
      }
    },
    localStorage: { getItem: key => (key in stored ? stored[key] : null), setItem: (key, value) => { stored[key] = value; } },
    showSuccess: text => messages.push(['success', text]),
    showError: text => messages.push(['error', text]),
    playbackError: text => messages.push(['playback', text]),
    updateSectionHeight() {},
    invalidateTimelineLoad() {},
    loadTimelineData() {},
    updateVideoGrid() {}
  };
  const context = vm.createContext(sandbox);
  const run = code => vm.runInContext(code, context);
  // Arrays made inside the context have its own Array.prototype, which strict deepEqual rejects: read them as JSON.
  const read = expression => JSON.parse(run('JSON.stringify(' + expression + ')'));
  run('var cameraLoadVersion = 0, allCameras = [], selectedCameras = [], gridLayout = 0;');
  for (const file of ['web/static/js/camera-sort.js', 'web/static/js/cameras.js', 'web/static/js/playback-camera-date.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  run('allCameras = ' + JSON.stringify(known.map(id => ({ id, name: 'Cam ' + id }))) + '; selectedCameras = ' + JSON.stringify(selected) + ';');
  context.setupForms();
  return {
    lists, forms, messages, stored, requests, answer, run, read,
    errors: () => messages.filter(message => message[0] === 'error' || message[0] === 'playback'),
    submit: async name => { forms[name].onsubmit({ preventDefault() {} }); await settle(); },
    selected: () => read('selectedCameras'),
    saved: () => JSON.parse(stored.selectedCameras)
  };
}

for (const [name, form] of [['the add-camera form', 'add-camera-form'], ['the go2rtc import form', 'go2rtc-form']]) {
  test(name + ' writes the new list to the page list and the dialog list', async () => {
    const h = harness();
    await h.submit(form);
    assert.equal(h.lists['camera-list'].innerHTML, h.answer);
    assert.equal(h.lists['modal-camera-list'].innerHTML, h.answer);
    assert.deepEqual(h.errors(), []);
    assert.ok(h.requests.includes('/api/cameras'), 'the timeline selector is reloaded');
  });

  test(name + ' works with only the dialog list on the page', async () => {
    const h = harness({ main: false });
    await h.submit(form);
    assert.equal(h.lists['modal-camera-list'].innerHTML, h.answer);
    assert.deepEqual(h.errors(), []);
    assert.ok(h.messages.some(message => message[0] === 'success'));
  });

  test(name + ' works with only the page list', async () => {
    const h = harness({ modal: false });
    await h.submit(form);
    assert.equal(h.lists['camera-list'].innerHTML, h.answer);
    assert.deepEqual(h.errors(), []);
  });

  test(name + ' does not fail when neither list is on the page', async () => {
    const h = harness({ main: false, modal: false });
    await h.submit(form);
    assert.deepEqual(h.errors(), []);
    assert.ok(h.messages.some(message => message[0] === 'success'));
    assert.ok(h.requests.includes('/api/cameras'));
  });

  test(name + ' selects the new camera while fewer than four are selected', async () => {
    const h = harness();
    await h.submit(form);
    assert.deepEqual(h.selected(), ['a', 'b', 'c']);
    assert.deepEqual(h.saved(), ['a', 'b', 'c']);
    assert.equal(h.run('gridLayout'), 3);
  });

  test(name + ' selects the new camera as the fourth, but not as the fifth', async () => {
    const three = harness({ known: ['a', 'b', 'd'], selected: ['a', 'b', 'd'] });
    await three.submit(form);
    assert.deepEqual(three.selected(), ['a', 'b', 'd', 'c']);
    const four = harness({ known: ['a', 'b', 'd', 'e'], selected: ['a', 'b', 'd', 'e'] });
    await four.submit(form);
    assert.deepEqual(four.selected(), ['a', 'b', 'd', 'e']);
    assert.deepEqual(four.saved(), ['a', 'b', 'd', 'e']);
  });
}

test('a new camera is selected even when another camera was deselected earlier', async () => {
  const h = harness({ known: ['a', 'b'], selected: ['a'], saved: ['a'] });
  await h.submit('add-camera-form');
  assert.deepEqual(h.selected(), ['a', 'c']);
});

test('loading the timeline cameras without the option keeps the saved selection', async () => {
  const h = harness();
  h.run('loadTimelineCameras()');
  await settle();
  assert.deepEqual(h.selected(), ['a', 'b']);
  assert.deepEqual(h.read('allCameras.map(cam => cam.id)'), ['a', 'b', 'c']);
});
