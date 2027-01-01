#!/usr/bin/env python3
"""Firefox playback acceptance for recordings that are still being written (issue 53).

Real app container, real Firefox (Playwright), a live synthetic camera recorded in the hybrid format with 60 second
files. Nothing the page does is replaced; the only injected fault is an aborted media request in the failure
scenario. A probe in the page (probe.js) records what the picture does and tests/firefox/analysis.py judges it. The
test camera burns a frame counter into the picture, which the probe reads back, so repeated or skipped footage is
found from the footage itself and not only from file names and timestamps.

Scenarios, each from something seen by hand in Firefox:
  codec      the browser can decode the recorded H.264 at all (no point going on if it cannot)
  seek       a seek into the open file lands where it was asked, soon, and keeps playing (the partial duration bug)
  sustained  playback across the swap to a newer snapshot and the rotation to the next file, without a jump,
             a long stall, an error message, or the picture ending
  closed     the file is closed just after the swap to a newer snapshot, so the rest of that snapshot is refused: playback
             goes on in the published recording, without an error message
  click      a real mouse click on the zoomed timeline, inside the block being written, lands where it was clicked
  failure    after a failed load, Play starts again from the selected time (not "select a recording time")
  empty      with a camera selected that has no recordings, a click on an event in the file being written plays the
             other camera from there
  multi      two cameras whose files end at different moments play on from file to file, together, in finished
             recordings and across the rotation of the files being written
  timeline   footage that was listed on the timeline stays listed while files open, close and are published
  controls   with real clicks: Delete All Recordings shows that it is running (also when reopened) and finishes, and
             Stop Recording shows that it is stopping and stops the camera while the deletion is still running

Needs: Docker, sudo, an RTSP stream at rtsp://host.docker.internal:8554/cam (the workflow starts mediamtx and ffmpeg),
and `pip install playwright` with Firefox installed.
"""
import argparse
import asyncio
import datetime
import json
import os
import secrets
import subprocess
import sys
import tempfile
import time
import traceback
from pathlib import Path

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import analysis as A  # noqa: E402
from warm_sync import warm_sync  # noqa: E402

CAM_ID = 'id_firefox'
SECOND_ID = 'id_second'
EMPTY_ID = 'id_empty'  # never records
CAM_NAME = 'Firefox camera'
USER = 'ci-firefox'
SEGMENT_SECONDS = 60
FRESH_MIN_MS, FRESH_MAX_MS = 38000, 46000
FPS = 15
MAX_FOOTAGE_JUMP_S = 1.0
MAX_OFFSET_SPREAD_MS = 3000
PROBE = Path(__file__).with_name('probe.js')

checks = []
measurements = {}


def check(name, ok, detail=''):
    checks.append({'name': name, 'ok': bool(ok), 'detail': str(detail)})
    print(('PASS ' if ok else 'FAIL ') + name + (' -- ' + str(detail) if detail else ''), flush=True)
    return bool(ok)


def sh(*cmd, **kw):
    return subprocess.run(cmd, check=True, **kw)


# ---------------------------------------------------------------- the rig

def pick_camera_url(image):
    explicit = os.environ.get('FF_RTSP_URL')
    candidates = [explicit] if explicit else ['rtsp://host.docker.internal:8554/cam']
    if not explicit:
        gateway = subprocess.run(['docker', 'network', 'inspect', 'bridge', '-f', '{{(index .IPAM.Config 0).Gateway}}'],
                                 capture_output=True, text=True).stdout.strip()
        if gateway:
            candidates.append('rtsp://%s:8554/cam' % gateway)
    for url in candidates:
        cmd = ['docker', 'run', '--rm', '--add-host', 'host.docker.internal:host-gateway', '--entrypoint', '/usr/bin/ffmpeg', image,
               '-nostdin', '-hide_banner', '-loglevel', 'error', '-rtsp_transport', 'tcp', '-i', url, '-t', '3',
               '-map', '0:v:0', '-c', 'copy', '-f', 'null', '-']
        try:
            r = subprocess.run(cmd, capture_output=True, text=True, timeout=90)
            ok, out = r.returncode == 0, (r.stdout + r.stderr)[-400:]
        except subprocess.TimeoutExpired:
            ok, out = False, 'timed out'
        print('camera probe %s: %s %s' % (url, 'ok' if ok else 'FAILED', out), flush=True)
        if ok:
            return url
    raise SystemExit('the camera is not reachable from a container at any of: ' + ', '.join(candidates))


def make_state(work, image, camera_url, password):
    state = work / 'state'
    state.mkdir()
    cameras = {}
    # The second camera is started later (start_second_camera), so that its files end at other moments.
    for ident, name, recording in ((CAM_ID, CAM_NAME, True), (SECOND_ID, 'Second camera', False), (EMPTY_ID, 'Empty camera', False)):
        (state / ident).mkdir()
        cameras[ident] = {'id': ident, 'name': name, 'rtsp_url': camera_url, 'record_dir': '/recordings/' + ident,
                          'is_recording': recording, 'retention_days': 7, 'recording_mode': 'continuous'}
    (state / 'cameras.json').write_text(json.dumps({'cameras': cameras, 'camera_order': list(cameras), 'events': []}))
    sh('docker', 'run', '--rm', '-i', '--mount', 'type=bind,src=%s,dst=/recordings' % state, image, 'auth', 'set-password', USER,
       input=password + '\n', text=True)
    sh('sudo', 'chown', '-R', '0:0', str(state))
    sh('sudo', 'chmod', '700', str(state))
    return state


def start_app(name, image, state):
    sh('docker', 'run', '-d', '--name', name, '--read-only', '--cap-drop', 'ALL', '--cap-add', 'NET_BIND_SERVICE',
       '--security-opt', 'no-new-privileges', '--tmpfs', '/certs:rw,nosuid,nodev,noexec',
       '--tmpfs', '/tmp:rw,nosuid,nodev,noexec,size=64m', '--add-host', 'host.docker.internal:host-gateway',
       '-p', '127.0.0.1::443', '--env', 'SIMPLENVR_RECORDING_FORMAT=hybrid', '--env', 'SIMPLENVR_SEGMENT_SECONDS=%d' % SEGMENT_SECONDS,
       '--mount', 'type=bind,src=%s,dst=/recordings' % state, image, stdout=subprocess.DEVNULL)
    for _ in range(120):
        probe = subprocess.run(['docker', 'exec', name, 'wget', '--no-check-certificate', '-q', '-O', '/dev/null', 'https://127.0.0.1/auth/login'], capture_output=True)
        if probe.returncode == 0:
            break
        time.sleep(0.5)
    else:
        raise RuntimeError('the app did not start')
    port = subprocess.run(['docker', 'inspect', '-f', '{{(index (index .NetworkSettings.Ports "443/tcp") 0).HostPort}}', name],
                          capture_output=True, text=True, check=True).stdout.strip()
    return 'https://127.0.0.1:' + port


class Ctx:
    def __init__(self, page, request, origin, evidence):
        self.page, self.request, self.origin, self.evidence = page, request, origin, evidence

    async def now(self):
        return await self.page.evaluate('performance.now()')

    async def open_state(self):
        r = await self.request.get(self.origin + '/api/recordings/open/state?camera_id=' + CAM_ID)
        if r.status != 200:
            return None
        state = await r.json()
        return state if state.get('available') else None

    async def wait_fresh_file(self, timeout=180):
        """An open file that is between FRESH_MIN_MS and FRESH_MAX_MS long, so a scenario has most of a file ahead."""
        deadline = time.time() + timeout
        while time.time() < deadline:
            state = await self.open_state()
            if state and FRESH_MIN_MS <= state['duration_ms'] <= FRESH_MAX_MS:
                return state
            await asyncio.sleep(1)
        raise AssertionError('no open file of %d to %d seconds appeared in %d s' % (FRESH_MIN_MS // 1000, FRESH_MAX_MS // 1000, timeout))

    async def data(self, since):
        return await self.page.evaluate('t => ({samples: __probe.samples.filter(s => s.t >= t), events: __probe.events.filter(e => e.t >= t), frames: __probe.frames.filter(f => f.t >= t)})', since)

    async def page_value(self, expression):
        return await self.page.evaluate(expression)

    async def seek(self, ms):
        t = await self.now()
        await self.page.evaluate('ms => { __probe.mark("user:seek", {ms}); seekToTime(new Date(ms)); }', ms)
        return t

    async def settle(self, seek_t, target_ms, tolerance_ms=2500, timeout_ms=20000):
        deadline = time.time() + timeout_ms / 1000 + 2
        while time.time() < deadline:
            d = await self.data(seek_t)
            # Until the seek takes effect the old picture plays on, and it may be close to the target by chance.
            took_effect = next((e['t'] for e in d['events'] if e['kind'] in ('SET src', 'SET currentTime')), float('inf'))
            found = A.settle_time([s for s in d['samples'] if s['t'] >= took_effect], seek_t, target_ms, tolerance_ms, timeout_ms)
            if found is not None:
                return found
            await asyncio.sleep(0.5)
        return None


def started_ms(state):
    return int(datetime.datetime.fromisoformat(state['started_at'].replace('Z', '+00:00')).timestamp() * 1000)


def judge_run(label, d, t_from, t_to, max_stall_ms, max_jump_s=2.0, min_ratio=0.9):
    """The checks every stretch of playback must pass."""
    samples, events = d['samples'], d['events']
    span = [s for s in samples if t_from <= s['t'] <= t_to]
    jumps = A.detect_jumps(span, events)
    unexplained = [j for j in jumps if not j['explained']]
    big = [j for j in jumps if abs(j['seconds']) > max_jump_s]
    long_stalls = [s for s in A.stalls(span) if s['ms'] > max_stall_ms]
    media, clock = A.advanced(samples, t_from, t_to)
    ratio = media / clock if clock else 0
    check(label + ': no jump without a cause', not unexplained, unexplained[:3])
    check(label + ': no jump over %.1f s' % max_jump_s, not big, big[:3])
    check(label + ': no stall over %d ms' % max_stall_ms, not long_stalls, long_stalls[:3])
    check(label + ': picture advanced with the clock (%.2f, at least %.2f)' % (ratio, min_ratio), ratio >= min_ratio, '%d ms of picture in %d ms' % (media, clock))
    check(label + ': no play() rejection', not A.rejected_plays(events), A.rejected_plays(events)[:2])
    check(label + ': no error message shown', not A.messages(events), [m.get('text') for m in A.messages(events)][:3])
    frames = [f for f in d['frames'] if t_from <= f['t'] <= t_to and f['n'] is not None]
    expected = (t_to - t_from) / 250
    check(label + ': the frame counter was read from the picture (%d of about %d)' % (len(frames), expected), len(frames) >= 0.5 * expected)
    footage = A.frame_jumps(frames, events, FPS)
    check(label + ': no footage repeated or skipped without a cause', not [j for j in footage if not j['explained']], [j for j in footage if not j['explained']][:3])
    check(label + ': no footage repeated or skipped over %.1f s' % MAX_FOOTAGE_JUMP_S, not [j for j in footage if abs(j['seconds']) > MAX_FOOTAGE_JUMP_S], [j for j in footage if abs(j['seconds']) > MAX_FOOTAGE_JUMP_S][:3])
    spread = A.content_offset_spread(frames, FPS)
    check(label + ': file timestamps agree with the footage within %d ms (spread %s)' % (MAX_OFFSET_SPREAD_MS, None if spread is None else round(spread)), spread is not None and spread <= MAX_OFFSET_SPREAD_MS)
    return {'jumps': jumps, 'footage_jumps': footage, 'stalls': A.stalls(span), 'ratio': round(ratio, 3)}


# ---------------------------------------------------------------- scenarios

async def scenario_codec(ctx):
    support = await ctx.page.evaluate("() => { const v = document.createElement('video'); return {h264: v.canPlayType('video/mp4; codecs=\"avc1.64001f\"'), baseline: v.canPlayType('video/mp4; codecs=\"avc1.42E01E\"')}; }")
    measurements['codec_support'] = support
    return check('codec: Firefox reports H.264 support (%s)' % support, bool(support['h264'] or support['baseline']))


async def scenario_seek(ctx):
    state = await ctx.wait_fresh_file()
    target = started_ms(state) + 20000
    t0 = await ctx.seek(target)
    settled = await ctx.settle(t0, target)
    check('seek: lands within 2.5 s of the requested time and plays within 4 s (settled in %s ms)' % (None if settled is None else round(settled)), settled is not None and settled <= 4000)
    await asyncio.sleep(12)
    t1 = await ctx.now()
    d = await ctx.data(t0)
    if settled is not None:
        judge_run('seek', d, t0 + settled, t1, max_stall_ms=2500)
    meta = [e for e in d['events'] if e['kind'] == 'video:loadedmetadata' and '/open/' in (e.get('src') or '')]
    final = [s['video']['dur'] for s in d['samples'] if s.get('video') and s['video']['dur'] and '/open/' in s['video']['src']]
    # The page may still ask for the snapshot of its last poll, a few seconds shorter than the file is by now.
    check('seek: the whole length of the file was known at once', bool(meta) and meta[0]['dur'] * 1000 >= state['duration_ms'] - 5000, [round(e['dur'], 1) for e in meta])
    measurements['seek_metadata_durations_s'] = [round(e['dur'], 1) for e in meta]
    measurements['seek_final_duration_s'] = round(final[-1], 1) if final else None
    quality = await ctx.page.evaluate('() => { const v = [...document.querySelectorAll("video")].find(x => x.style.display !== "none"); const q = v && v.getVideoPlaybackQuality ? v.getVideoPlaybackQuality() : null; return q ? {total: q.totalVideoFrames, dropped: q.droppedVideoFrames} : null; }')
    measurements['seek_frames'] = quality
    check('seek: Firefox decoded frames', bool(quality and quality['total'] > 0), quality)
    check('seek: ended on a playing page', await ctx.page_value('isPlaying') is True)


async def scenario_sustained(ctx):
    state = await ctx.wait_fresh_file()
    start = started_ms(state)
    target = start + max(0, state['duration_ms'] - 22000)
    t0 = await ctx.seek(target)
    settled = await ctx.settle(t0, target)
    if not check('sustained: playback started where asked', settled is not None):
        return
    first_id = state['id']
    old_end = start + state['duration_ms']
    rotated_at = None
    deadline = time.time() + 85
    while time.time() < deadline:
        await asyncio.sleep(1)
        current = await ctx.open_state()
        if current and current['id'] != first_id and rotated_at is None:
            rotated_at = await ctx.now()
        if rotated_at is not None and time.time() > deadline - 70 and (await ctx.now()) - rotated_at > 25000:
            break
        # the end of the old file is what its state said last
        if current and current['id'] == first_id:
            old_end = start + current['duration_ms']
    t1 = await ctx.now()
    d = await ctx.data(t0)
    check('sustained: the open file rotated during the watch', rotated_at is not None)
    result = judge_run('sustained', d, t0 + settled, t1, max_stall_ms=6000, max_jump_s=2.0, min_ratio=0.8)
    reached = max((s['video']['abs'] for s in d['samples'] if s.get('video') and s['video'].get('abs')), default=0)
    check('sustained: playback went past the end of the first file (%.1f s past)' % ((reached - old_end) / 1000), reached >= old_end + 3000)
    check('sustained: the page is still playing', await ctx.page_value('isPlaying') is True)
    measurements['sustained'] = {'stalls_ms': [s['ms'] for s in result['stalls']], 'jumps': [(j['seconds'], j['causes']) for j in result['jumps']], 'ratio': result['ratio']}


async def scenario_closed(ctx):
    state = await ctx.wait_fresh_file()
    start = started_ms(state)
    target = start + 15000
    if not check('closed: playback started where asked', await ctx.settle(await ctx.seek(target), target) is not None):
        return
    swapped, refused = [], []

    # Every piece of the newer snapshot is slowed down a little, so some are still missing when it takes over.
    async def snapshot(route):
        if swapped:
            refused.append(route.request.url)
            await route.fulfill(status=404, body='')
            return
        await asyncio.sleep(0.3)
        await route.continue_()

    async def answer(route):
        if refused:
            await route.fulfill(status=200, content_type='application/json', body='{"available": false, "generation": 0}')
        else:
            await route.continue_()
    for _ in range(40):
        current = await ctx.open_state()
        if not current or current['id'] != state['id'] or current['duration_ms'] >= 50000:
            break
        await asyncio.sleep(0.5)
    await ctx.page.route('**/api/recordings/open/*/snapshot.mp4*', snapshot)
    await ctx.page.route('**/api/recordings/open/state*', answer)
    t0 = await ctx.now()
    took_over = await ctx.page.evaluate('async () => { const old = videoPlayers[0]; await openRecSwap(old, 0, openRecSourceOf(old)); return videoPlayers[0] !== old; }')
    swapped.append(True)
    check('closed: the newer snapshot took over', took_over)
    for _ in range(80):
        await asyncio.sleep(0.5)
        if await ctx.page_value('!!videoPlayers[0] && videoPlayers[0].currentSrc.includes("/recordings/%s/") && videoPlayers[0].currentTime > 0 && !videoPlayers[0].seeking' % CAM_ID):
            break
    await ctx.page.unroute('**/api/recordings/open/*/snapshot.mp4*', snapshot)
    await ctx.page.unroute('**/api/recordings/open/state*', answer)
    t1 = await ctx.now()
    await asyncio.sleep(4)
    d = await ctx.data(t0)
    failed = [e for e in d['events'] if e['kind'] == 'video:error']
    check('closed: Firefox reported the refused snapshot (%d refused)' % len(refused), bool(refused) and bool(failed), failed[:1])
    check('closed: no error message shown', not A.messages(d['events']), [m.get('text') for m in A.messages(d['events'])][:3])
    media, clock = A.advanced(d['samples'], t1, t1 + 4000)
    check('closed: playback goes on in the published recording (%d ms of picture in %d ms)' % (media, clock), clock > 0 and media >= 0.7 * clock)
    places = [s['video']['abs'] for s in d['samples'] if s.get('video') and s['video'].get('abs')]
    jumps = [round((b - a) / 1000, 1) for a, b in zip(places, places[1:]) if abs(b - a) > 2000]
    check('closed: it goes on from the same position', bool(places) and not jumps, jumps[:3])
    check('closed: the page is still playing', await ctx.page_value('isPlaying') is True)


async def scenario_failure(ctx):
    state = await ctx.wait_fresh_file()
    start = started_ms(state)
    t0 = await ctx.seek(start + 10000)
    if not check('failure: playback started before the fault', await ctx.settle(t0, start + 10000) is not None):
        return
    broken = []

    async def abort(route):
        broken.append(route.request.url)
        await route.abort()
    await ctx.page.route('**/api/recordings/open/**', abort)
    t1 = await ctx.now()
    await ctx.seek(start + 15000)
    stopped = False
    for _ in range(40):
        await asyncio.sleep(0.5)
        if await ctx.page_value('isPlaying') is False:
            stopped = True
            break
    await ctx.page.unroute('**/api/recordings/open/**', abort)
    check('failure: the aborted load stopped playback (%d requests aborted)' % len(broken), stopped and len(broken) > 0)
    d = await ctx.data(t1)
    check('failure: the page said so', bool(A.messages(d['events'])), [m.get('text') for m in A.messages(d['events'])][:3])
    selected = await ctx.page_value('currentTimePosition')
    t2 = await ctx.now()
    await ctx.page.locator('#play-pause').click()
    settled = await ctx.settle(t2, selected, tolerance_ms=3500, timeout_ms=20000)
    d = await ctx.data(t2)
    texts = [m.get('text') or '' for m in A.messages(d['events'])]
    check('failure: Play did not ask to select a time', not any('Select a recording time' in t for t in texts), texts[:3])
    check('failure: Play started again from the selected time (settled in %s ms)' % (None if settled is None else round(settled)), settled is not None)
    check('failure: the page is playing again', await ctx.page_value('isPlaying') is True)


async def scenario_click(ctx):
    """The whole way a viewer does it: wheel over the timeline to zoom in on the open block, then click in it."""
    state = await ctx.wait_fresh_file()
    target = started_ms(state) + 20000
    where = '''ms => { const r = document.getElementById('timeline-canvas').getBoundingClientRect(); const v = timelineViewport();
        return {x: r.left + TimelineGeometry.fractionAt(ms, v) * r.width, y: r.top + r.height * 0.8, zoom: timelineZoomLevel, left: r.left, right: r.right,
                secondsPerPixel: (v.end - v.start) / 1000 / r.width}; }'''
    point = await ctx.page.evaluate(where, target)
    for _ in range(20):
        if point['zoom'] >= 24:
            break
        await ctx.page.mouse.move(point['x'], point['y'])
        await ctx.page.mouse.wheel(0, -120)
        await asyncio.sleep(0.05)
        point = await ctx.page.evaluate(where, target)
    measurements['click_seconds_per_pixel'] = round(point['secondsPerPixel'], 2)
    check('click: the wheel zoomed the timeline in (zoom %s, %.1f s per pixel)' % (point['zoom'], point['secondsPerPixel']), point['zoom'] >= 24)
    check('click: the target is inside the canvas', point['left'] < point['x'] < point['right'], point)
    t0 = await ctx.now()
    await ctx.page.mouse.move(point['x'], point['y'])
    await ctx.page.mouse.click(point['x'], point['y'])
    requested = None
    for _ in range(20):
        await asyncio.sleep(0.25)
        found = [e for e in (await ctx.data(t0))['events'] if e['kind'] == 'seekToTime']
        if found:
            requested = found[0]
            break
    if not check('click: the click asked the page to seek', requested is not None):
        return
    allowed = max(4000, 2.5 * point['secondsPerPixel'] * 1000)
    check('click: the time asked for is within %d ms of the point clicked (off by %d ms)' % (allowed, abs(requested['ms'] - target)), abs(requested['ms'] - target) <= allowed)
    settled = await ctx.settle(requested['t'], requested['ms'])
    check('click: playback started where the click was within 4 s (settled in %s ms)' % (None if settled is None else round(settled)), settled is not None and settled <= 4000)
    await asyncio.sleep(8)
    t1 = await ctx.now()
    if settled is not None:
        judge_run('click', await ctx.data(t0), requested['t'] + settled, t1, max_stall_ms=2500)


async def scenario_empty(ctx):
    page = ctx.page
    ready = 'n => videoPlayers.length === n && !isUpdatingGrid && loadDataTimeoutId === null && timelineAbort === null'
    await page.evaluate('id => toggleCamera(id)', EMPTY_ID)
    await page.wait_for_function(ready, arg=2)
    state = await ctx.wait_fresh_file()
    target = started_ms(state) + 20000
    t0 = await ctx.now()
    await page.evaluate('([name, ms]) => navigateToEvent(name, new Date(ms).toISOString())', [CAM_NAME, target])
    settled = await ctx.settle(t0, target)
    check('empty: playback started at the event (settled in %s ms)' % (None if settled is None else round(settled)), settled is not None and settled <= 6000)
    await asyncio.sleep(6)
    check('empty: the page is still playing', await ctx.page_value('isPlaying') is True)
    moved = await ctx.page_value('currentTimePosition') - target
    check('empty: the position moved on from the event (%.1f s)' % (moved / 1000), 3000 <= moved <= 15000)
    texts = [m.get('text') for m in A.messages((await ctx.data(t0))['events'])]
    check('empty: no error message shown', not texts, texts[:3])
    await page.evaluate('id => toggleCamera(id)', EMPTY_ID)
    await page.wait_for_function(ready, arg=1)


async def start_second_camera(page):
    await page.click('button[title="Cameras"]')
    await page.click('#modal-camera-list [data-camera-id="%s"] .btn-start' % SECOND_ID)
    await page.wait_for_selector('#modal-camera-list [data-camera-id="%s"] .btn-stop' % SECOND_ID)
    await page.reload(wait_until='load')


async def scenario_multi(ctx):
    page = ctx.page
    await page.evaluate('id => toggleCamera(id)', SECOND_ID)
    await page.wait_for_function('videoPlayers.length === 2 && !isUpdatingGrid && loadDataTimeoutId === null && timelineAbort === null')
    listed = "id => timelineSegments.filter(s => s.camera_id === id && !s.in_progress).map(s => Date.parse(s.end_time)).sort()"

    async def watch(label, target, seconds, open_file):
        t0 = await ctx.seek(target)
        await asyncio.sleep(5)  # both cameras have started, and an open file has reached its position
        samples = []
        deadline = time.time() + seconds
        while time.time() < deadline:
            samples.append(await page.evaluate('__probe.cells()'))
            await asyncio.sleep(0.25)
        result = A.judge_cells(samples, FPS)
        measurements['multi_' + label] = result
        check('multi %s: two cameras were compared (%d times)' % (label, result['compared']), result['compared'] >= seconds)
        for index, cell in enumerate(result['cells']):
            name = 'multi %s: camera %d ' % (label, index + 1)
            check(name + 'went on to its next file (%d files)' % len(cell['files']), len(cell['files']) >= 2, cell['files'])
            check(name + 'advanced with the clock (%.2f)' % cell['ratio'], cell['ratio'] >= 0.9)
            check(name + 'repeated no more than 1 s (%.1f s)' % cell['back_s'], cell['back_s'] <= 1)
            limit = 12000 if open_file else 3000
            check(name + 'was not away for more than %d ms (%d ms)' % (limit, cell['longest_gap_ms']), cell['longest_gap_ms'] <= limit)
            check(name + 'was still playing at the end', cell['last_t'] is not None and samples[-1]['t'] - cell['last_t'] < 3000)
        check('multi %s: the cameras stayed within 3 s of each other (%.1f s)' % (label, result['apart_s']), result['apart_s'] <= 3)
        check('multi %s: the page is still playing' % label, samples[-1]['playing'] is True)
        texts = [m.get('text') for m in A.messages((await ctx.data(t0))['events'])]
        check('multi %s: no error message shown' % label, not texts, texts[:3])

    state = await ctx.wait_fresh_file()
    await watch('being written', started_ms(state) + max(0, state['duration_ms'] - 20000), 75, True)
    # The page lists new recordings by itself. How many there are by now depends on how fast the run was.
    deadline = time.time() + 240
    while True:
        ends = [await page.evaluate(listed, ident) for ident in (CAM_ID, SECOND_ID)]
        if all(len(e) >= 3 for e in ends) or time.time() > deadline:
            break
        await asyncio.sleep(2)
    if check('multi: both cameras have finished recordings (%s)' % [len(e) for e in ends], all(len(e) >= 3 for e in ends)):
        # Both cameras cross the end of a file in one minute, at different moments.
        await watch('finished', max(ends[0][-3], ends[1][-3]) - 10000, 70, False)
    await page.evaluate('id => toggleCamera(id)', SECOND_ID)
    await page.wait_for_function('videoPlayers.length === 1 && !isUpdatingGrid && loadDataTimeoutId === null && timelineAbort === null')


async def scenario_controls(ctx, hold_s=6):
    """Runs last: it deletes the recordings and stops the camera. The delete request is held back, as slow storage does."""
    page = ctx.page
    text = lambda selector: page.evaluate('s => (document.querySelector(s) || {}).textContent', selector)

    async def wait_notice(part, timeout=30):
        for _ in range(timeout * 4):
            if part in (await text('#notice-list') or ''):
                return True
            await asyncio.sleep(0.25)
        return False

    async def hold(route):
        await asyncio.sleep(hold_s)
        await route.continue_()

    await page.route('**/api/recordings/delete-all', hold)
    await page.click('button[title="Cameras"]')
    row = '#modal-camera-list [data-camera-id="%s"] ' % CAM_ID
    await page.wait_for_selector(row + '.btn-stop')
    open_dialog = page.locator('#camera-settings-modal button', has_text='Delete All Recordings')
    await open_dialog.click()
    await page.fill('#delete-code-input', await text('#delete-code'))
    await page.click('#delete-recordings-btn')
    await page.click('#delete-recordings-btn')
    status = await text('#delete-code')
    check('controls: a confirmed deletion says it is running', status.startswith('Deleting.'), status)
    await page.click('#delete-recordings-modal .close')
    await open_dialog.click()
    status = await text('#delete-code')
    check('controls: reopening the dialog shows the running deletion', await page.is_visible('#delete-recordings-btn') and status.startswith('Deleting.'), status)
    await page.click('#delete-recordings-modal .close')
    await page.click(row + '.btn-stop')
    status = await text(row + '.btn-stop, ' + row + '.btn-start')
    check('controls: Stop Recording reacts at once', status in ('Stopping...', 'Start Recording'), status)
    check('controls: the camera stopped', await wait_notice('Recording stopped'), await text('#notice-list'))
    check('controls: the deletion was still running then', await ctx.page_value('deleteRecordingsPending') is True)
    check('controls: the deletion finished without failures', await wait_notice(', 0 failure(s)'), await text('#notice-list'))
    check('controls: the list shows the camera as stopped', await page.is_visible(row + '.btn-start'))


def scenario_timeline(timeline):
    lost = A.coverage_lost(timeline)
    check('timeline: listed footage stayed listed (%d snapshots)' % len(timeline), not lost, lost[:3])


# ---------------------------------------------------------------- run

async def run(args):
    from playwright.async_api import async_playwright
    evidence = Path(args.evidence)
    evidence.mkdir(parents=True, exist_ok=True)
    work = Path(tempfile.mkdtemp(prefix='simplenvr-firefox.'))
    work.chmod(0o755)
    name = 'simplenvr-firefox-%d' % os.getpid()
    password = secrets.token_urlsafe(32)
    camera_url = pick_camera_url(args.image)
    state = make_state(work, args.image, camera_url, password)
    origin = start_app(name, args.image, state)
    errors = []
    ctx = None
    try:
        async with async_playwright() as p:
            browser = await p.firefox.launch(headless=True, firefox_user_prefs={
                'media.autoplay.default': 0, 'media.autoplay.blocking_policy': 0, 'media.hardware-video-decoding.enabled': False})
            measurements['browser'] = 'firefox ' + browser.version
            context = await browser.new_context(ignore_https_errors=True, timezone_id='UTC', viewport={'width': 1280, 'height': 900})
            context.set_default_timeout(30000)
            await context.add_init_script(path=str(PROBE))
            # The other scenarios watch one camera; scenario_multi adds the second.
            await context.add_init_script("if (!localStorage.getItem('selectedCameras')) localStorage.setItem('selectedCameras', '[\"%s\"]')" % CAM_ID)
            page = await context.new_page()
            page.on('pageerror', lambda e: errors.append(str(e)[:500]) if len(errors) < 30 else None)
            await page.goto(origin + '/auth/login')
            await page.locator('[name="username"]').fill(USER)
            await page.locator('[name="password"]').fill(password)
            await page.locator('[name="password"]').press('Enter')
            await page.wait_for_url(origin + '/', wait_until='load')
            await page.wait_for_function('typeof allCameras !== "undefined" && allCameras.some(c => c.id === "%s")' % CAM_ID)
            await page.wait_for_function('typeof videoPlayers !== "undefined" && videoPlayers.length === 1 && !isUpdatingGrid')
            await page.wait_for_function('timelineSegments.some(s => s.in_progress)', timeout=150000)
            await asyncio.sleep(20)
            await start_second_camera(page)
            await page.wait_for_function('typeof videoPlayers !== "undefined" && videoPlayers.length === 1 && !isUpdatingGrid')
            await page.wait_for_function('timelineSegments.some(s => s.in_progress)', timeout=150000)
            await page.evaluate('__probe.install()')
            ctx = Ctx(page, context.request, origin, evidence)
            if await scenario_codec(ctx):
                for scenario in (scenario_seek, scenario_sustained, scenario_closed, scenario_failure, scenario_click):
                    try:
                        await scenario(ctx)
                    except BaseException as error:  # a scenario that breaks is a failure, and the others still run
                        check(scenario.__name__ + ' ran to the end', False, type(error).__name__ + ': ' + str(error)[:400])
                        traceback.print_exc()
                        await page.screenshot(path=str(evidence / (scenario.__name__ + '-failure.png')))
                dump = await page.evaluate('({events: __probe.events, samples: __probe.samples, timeline: __probe.timeline, frames: __probe.frames})')
                scenario_timeline(dump['timeline'])
                (evidence / 'probe-events.json').write_text(json.dumps(dump['events']))
                (evidence / 'probe-samples.json').write_text(json.dumps(dump['samples'][::2]))
                (evidence / 'probe-frames.json').write_text(json.dumps(dump['frames']))
                # These change which cameras and recordings are listed, so the timeline is judged before them.
                for scenario in (scenario_empty, scenario_multi, scenario_controls):
                    try:
                        await scenario(ctx)
                    except BaseException as error:
                        check(scenario.__name__ + ' ran to the end', False, type(error).__name__ + ': ' + str(error)[:400])
                        traceback.print_exc()
                try:
                    measurements['warm_sync'] = await warm_sync(browser)
                    check('warm snapshots: delayed camera joined within 0.5 s', True, measurements['warm_sync'])
                except Exception as error:
                    check('warm snapshots: delayed camera joined within 0.5 s', False, str(error)[:400])
                    traceback.print_exc()
            else:
                check('the remaining scenarios were skipped because the browser cannot decode H.264', False)
            check('no page error', not errors, errors[:3])
            await page.screenshot(path=str(evidence / 'final.png'))
            await browser.close()
    finally:
        log = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        (evidence / 'app-container.log').write_text(log.stdout + log.stderr)
        subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
        subprocess.run(['sudo', 'rm', '-rf', '--', str(work)])
    write_report(evidence)
    return 0 if all(c['ok'] for c in checks) else 1


def write_report(evidence):
    failed = [c for c in checks if not c['ok']]
    lines = ['## Firefox playback acceptance', '', 'Browser: %s' % measurements.get('browser', 'unknown'), '',
             '%d checks, %d failed.' % (len(checks), len(failed)), '', '| Result | Check | Detail |', '| --- | --- | --- |']
    for c in checks:
        lines.append('| %s | %s | %s |' % ('pass' if c['ok'] else '**FAIL**', c['name'].replace('|', '/'), c['detail'].replace('|', '/').replace('\n', ' ')[:300]))
    lines += ['', '### Measurements', '', '```json', json.dumps(measurements, indent=1, default=str), '```']
    (evidence / 'report.md').write_text('\n'.join(lines) + '\n')
    (evidence / 'report.json').write_text(json.dumps({'checks': checks, 'measurements': measurements}, indent=1, default=str))
    print('\n'.join(lines), flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--image', required=True)
    parser.add_argument('--evidence', required=True)
    sys.exit(asyncio.run(run(parser.parse_args())))


if __name__ == '__main__':
    main()
