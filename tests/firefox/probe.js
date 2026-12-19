// Browser-side recorder for the Firefox playback acceptance run (tests/firefox/run.py).
// It changes nothing the page does. It watches the <video> elements, wraps the calls that set the source, the
// position or start playback, records the page's own messages, samples the picture being shown every 100 ms and
// the timeline every second. The Python side reads window.__probe and judges it (tests/firefox/analysis.py).
(() => {
  if (window.__probe) return;
  const P = window.__probe = { events: [], samples: [], timeline: [], t0: performance.now(), installed: false };
  const now = () => performance.now();
  const ev = (kind, data = {}) => { P.events.push({ t: now(), kind, ...data }); };
  const caller = () => (new Error().stack || '').split('\n').slice(2, 5).map(l => l.trim().slice(0, 100)).join(' < ');
  P.mark = (kind, data) => ev(kind, data);
  const segs = () => (typeof timelineSegments !== 'undefined' && Array.isArray(timelineSegments)) ? timelineSegments : [];
  const segFor = src => {
    let s = String(src || ''); try { s = decodeURIComponent(s); } catch (e) {}
    return segs().find(x => x.open_id ? s.includes('/open/' + x.open_id + '/') : (x.file_path && s.includes(x.file_path.split('/').pop()))) || null;
  };
  const absOf = v => { const s = segFor(v.currentSrc || v.getAttribute('src')); return s ? Date.parse(s.start_time) + v.currentTime * 1000 : null; };
  const ids = new WeakMap(); let nextId = 1;
  const vid = v => { if (!ids.has(v)) ids.set(v, nextId++); return ids.get(v); };
  const M = HTMLMediaElement.prototype;
  const wrap = (name, make) => { const d = Object.getOwnPropertyDescriptor(M, name); if (d) Object.defineProperty(M, name, make(d)); };
  wrap('currentTime', d => ({ ...d, set(x) { ev('SET currentTime', { v: vid(this), from: this.currentTime, to: x, by: caller() }); return d.set.call(this, x); } }));
  wrap('src', d => ({ ...d, set(x) { ev('SET src', { v: vid(this), src: String(x), by: caller() }); return d.set.call(this, x); } }));
  { const f = M.play; M.play = function () { const p = f.apply(this, arguments), id = vid(this); ev('play()', { v: id });
      if (p && p.then) p.then(() => ev('play() ok', { v: id }), e => ev('play() REJECTED', { v: id, name: e && e.name, msg: e && e.message })); return p; }; }
  const EVENTS = ['loadedmetadata', 'seeking', 'seeked', 'waiting', 'stalled', 'error', 'ended', 'emptied', 'abort', 'playing', 'pause'];
  const seen = new WeakSet();
  const attach = v => {
    if (seen.has(v)) return; seen.add(v);
    EVENTS.forEach(n => v.addEventListener(n, () => ev('video:' + n, { v: vid(v), ct: v.currentTime, dur: v.duration, err: v.error ? v.error.code + ' ' + v.error.message : null, src: v.currentSrc })));
  };
  // Needs the page's own functions, so it is called once the application is up.
  P.install = () => {
    if (P.installed) return; P.installed = true;
    if (typeof window.seekToTime === 'function') { const f = window.seekToTime; window.seekToTime = function (time) { ev('seekToTime', { ms: time && time.getTime ? time.getTime() : null, by: caller() }); return f.apply(this, arguments); }; }
    ['showError', 'showWarning', 'showInfo', 'playbackError'].forEach(n => { const f = window[n]; if (typeof f !== 'function') return;
      window[n] = function () { ev('MESSAGE ' + n, { text: arguments[0] }); return f.apply(this, arguments); }; });
  };
  const snapshotOf = v => ({ v: vid(v), src: v.currentSrc || v.getAttribute('src') || '', ct: v.currentTime, dur: v.duration, abs: absOf(v), paused: v.paused, ended: v.ended,
    seeking: v.seeking, ready: v.readyState, err: v.error ? v.error.code : null });
  setInterval(() => {
    document.querySelectorAll('video').forEach(attach);
    const shown = [...document.querySelectorAll('video')].filter(v => v.style.display !== 'none' && (v.currentSrc || v.getAttribute('src')));
    const v = shown[0];
    P.samples.push({ t: now(), playing: typeof isPlaying !== 'undefined' ? isPlaying : null, video: v ? snapshotOf(v) : null });
    if (P.samples.length > 60000) P.samples.shift();
  }, 100);
  setInterval(() => {
    P.timeline.push({ t: now(), segments: segs().map(s => ({ camera: s.camera_id, start: Date.parse(s.start_time), end: Date.parse(s.end_time), open: !!s.in_progress, closing: !!s.closing, file: s.file_path })) });
    if (P.timeline.length > 5000) P.timeline.shift();
  }, 1000);
})();
