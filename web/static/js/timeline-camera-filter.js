// Shared by initial day loads and background refreshes, for timeline requests only.
//
// 1. Plan v2 step 8: scan only the cameras selected for playback. playback.js builds the
//    request without camera_id, so one camera_id is added per selected camera.
// 2. The server leaves an unreadable in-window recording out of the timeline and reports
//    how many in X-Timeline-Unreadable-Count. Without a notice that would look like a gap
//    in the footage, so a warning is shown when the count is above zero.
(function () {
  const TIMELINE_PATH = '/api/timeline/recordings';
  const originalFetch = window.fetch.bind(window);
  let lastNotice = '';
  let plan = null, sequence = 0;

  // One exact URL owns a bounded split tree. Remember rejected nodes even
  // when a later batch fails, but commit new validator/body pairs together.
  // Three levels mean at most 15 calls on discovery and 8 leaves thereafter.
  async function selectedTimeline(input, init, viewKey, ids) {
    if (plan?.key !== input) plan = { key:input, split:new Set(), leaves:new Map() };
    const active = plan, pending = new Map();
    const version = typeof timelineRequestVersion === 'undefined' ? null : timelineRequestVersion;
    function check() {
      init?.signal?.throwIfAborted?.();
      if (init?.signal?.aborted || plan !== active || (version !== null && version !== timelineRequestVersion) ||
          JSON.stringify(selectedCameras) !== JSON.stringify(ids)) throw new Error('Timeline view changed');
    }
    async function visit(group, key) {
      check();
      if (!active.split.has(key)) {
        let url = input, options = init;
        const old = active.leaves.get(key);
        if (key) {
          const part = new URL(input, window.location.href);
          part.searchParams.delete('camera_id');
          group.forEach(id => part.searchParams.append('camera_id',id));
          url = part.pathname + part.search;
          const headers = { ...init?.headers };
          delete headers['If-None-Match'];
          if (old?.tag) headers['If-None-Match'] = old.tag;
          options = { ...init, headers };
        }
        const response = await originalFetch(url, options);
        check();
        if (response.status === 503 && response.headers.get('X-Timeline-Scan-Limit') === '1' && group.length > 1 && key.length < 3) {
          active.split.add(key);
        } else {
          if (!key) return response;
          if (response.status === 304) {
            if (!old?.tag) throw new Error('Timeline batch has no snapshot');
            pending.set(key,old);
          } else {
            if (!response.ok) return response;
            const rows = await response.json();
            check();
            if (!Array.isArray(rows) || !rows.every(row => row && group.includes(row.camera_id) && Number.isFinite(Date.parse(row.start_time)))) throw new Error('Invalid timeline batch');
            pending.set(key,{ rows, tag:response.headers.get('ETag'), unreadable:Number(response.headers.get('X-Timeline-Unreadable-Count')) || 0 });
          }
          return null;
        }
      }
      const mid = Math.ceil(group.length / 2);
      return await visit(group.slice(0,mid),key+'0') || await visit(group.slice(mid),key+'1');
    }
    const direct = await visit([...new Set(ids)],'');
    check();
    if (direct) {
      if (direct.ok) notifyUnreadable(direct,viewKey);
      return direct;
    }
    const parts = [...pending.values()];
    const unchanged = [...pending].every(([key,part]) => active.leaves.get(key) === part);
    if (unchanged && active.tag && init?.headers?.['If-None-Match'] === active.tag) {
      return new Response(null,{status:304,headers:{ETag:active.tag}});
    }
    const rows = parts.flatMap(part => part.rows);
    rows.sort((a,b) => a.start_time < b.start_time ? -1 : a.start_time > b.start_time ? 1 :
      a.file_path < b.file_path ? -1 : a.file_path > b.file_path ? 1 : 0);
    const headers = { 'Content-Type':'application/json', 'X-Timeline-Unreadable-Count':String(parts.reduce((n,part) => n+part.unreadable,0)) };
    if (parts.every(part => part.tag)) headers.ETag = unchanged ? active.tag : '"split-' + (++sequence) + '"';
    const response = new Response(JSON.stringify(rows),{headers});
    active.leaves = pending;
    active.tag = headers.ETag;
    notifyUnreadable(response,viewKey);
    return response;
  }

  function notifyUnreadable(response, viewKey) {
    try {
      const count = Number(response.headers.get('X-Timeline-Unreadable-Count'));
      if (!(Number.isInteger(count) && count > 0)) { lastNotice = ''; return; }
      // The same view with the same count is reported once; a clean load resets this.
      const notice = viewKey + '|' + count;
      if (notice === lastNotice) return;
      lastNotice = notice;
      const message = count + (count === 1 ? ' recording' : ' recordings') +
        ' in this view could not be read and ' + (count === 1 ? 'is' : 'are') +
        ' missing from the timeline.';
      if (typeof showWarning === 'function') showWarning(message); else console.warn(message);
    } catch (_) {
      // A notice must never break the timeline.
    }
  }

  window.fetch = function (input, init) {
    let viewKey = null, selected = null;
    try {
      if (typeof input === 'string') {
        const url = new URL(input, window.location.href);
        if (url.origin === window.location.origin && url.pathname === TIMELINE_PATH) {
          if (!url.searchParams.has('camera_id')) {
            const ids = typeof selectedCameras !== 'undefined' && Array.isArray(selectedCameras) ? selectedCameras : null;
            if (ids && !ids.length) {
              // Nothing selected: the page would discard every segment, so skip the scan.
              return Promise.resolve(new Response('[]', {status: 200, headers: {'Content-Type': 'application/json'}}));
            }
            if (ids) {
              selected = [...ids];
              ids.forEach(id => url.searchParams.append('camera_id', id));
              input = url.pathname + url.search;
            }
          }
          viewKey = url.searchParams.get('start_time') + '|' + url.searchParams.getAll('camera_id').join(',');
        }
      }
    } catch (_) {
      // Leave the request unchanged if anything above fails.
    }
    if (selected) return selectedTimeline(input,init,viewKey,selected);
    const result = originalFetch(input, init);
    if (viewKey === null) return result;
    return result.then(response => { if (response.ok) notifyUnreadable(response, viewKey); return response; });
  };
})();
