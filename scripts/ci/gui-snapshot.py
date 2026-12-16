#!/usr/bin/env python3
'''Draws the web interface with example cameras and saves docs/images/web-interface.png.

The cameras are made from the pictures in docs/fixtures: each one is turned into a 30 minute clip
with the FFmpeg inside the app image, then copied to several times of day. Recordings are written
for today (UTC) because the disk clean-up never deletes the current UTC day. Needs Docker, sudo,
Google Chrome and Playwright 1.56.0 (see .github/workflows/gui-snapshot.yml).
'''
import datetime
import json
import os
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from playwright.sync_api import sync_playwright

IMAGE = os.environ.get('SNAPSHOT_IMAGE', 'simplenvr-snapshot')
OUT = Path('docs/images/web-interface.png')
FIXTURES = Path('docs/fixtures').resolve()
USER = 'snapshot'
SEGMENT = datetime.timedelta(minutes=30)
SEEK = datetime.time(12, 15)
VIEWPORT = {'width': 1600, 'height': 900}

# Camera id, name, picture, and the UTC start times (HHMM) of its 30 minute clips.
# Every camera has footage at 12:15, where the snapshot seeks to.
CAMERAS = [
    ('id_driveway', 'Driveway', 'driveway.png',
     ['0600', '0630', '0700', '0830', '1200', '1230', '1300', '1730', '1800', '1830']),
    ('id_front_door', 'Front Door', 'front-door.png',
     ['0730', '0800', '1130', '1200', '1230', '1500', '1730', '1800', '1830', '1900']),
    ('id_garden', 'Garden', 'garden.png',
     ['0000', '0030', '0100', '1200', '1230', '2000', '2030', '2100']),
]


def sh(*cmd, **kw):
    return subprocess.run(cmd, check=True, **kw)


def build_state(work, day):
    stamp = day.strftime('%Y%m%d')
    state, masters, scratch = work / 'state', work / 'masters', work / 'exports'
    for folder in (state, masters, scratch):
        folder.mkdir()
    masters.chmod(0o777)
    cameras = {}
    for cam_id, title, picture, starts in CAMERAS:
        sh('docker', 'run', '--rm', '--network', 'none', '--entrypoint', '/usr/bin/ffmpeg',
           '--mount', 'type=bind,src=%s,dst=/fixtures,readonly' % FIXTURES,
           '--mount', 'type=bind,src=%s,dst=/out' % masters, IMAGE,
           '-nostdin', '-v', 'error', '-loop', '1', '-framerate', '1', '-i', '/fixtures/' + picture,
           '-t', str(int(SEGMENT.total_seconds())),
           '-vf', 'scale=960:540:flags=lanczos,noise=alls=6:allf=t,format=yuv420p',
           '-r', '1', '-c:v', 'libx264', '-preset', 'ultrafast', '-g', '10', '-bf', '0',
           '-sc_threshold', '0', '-an', '-movflags', '+faststart', '-y', '/out/%s.mp4' % cam_id)
        folder = state / cam_id / stamp
        folder.mkdir(parents=True)
        for hhmm in starts:
            begin = datetime.datetime.combine(day, datetime.time(int(hhmm[:2]), int(hhmm[2:])))
            end = begin + SEGMENT
            clip = '%s_%s00_E%s_%s00_scene.mp4' % (stamp, hhmm, end.strftime('%Y%m%d'), end.strftime('%H%M'))
            shutil.copyfile(masters / (cam_id + '.mp4'), folder / clip)
        cameras[cam_id] = {'id': cam_id, 'name': title, 'rtsp_url': 'rtsp://example.invalid/' + cam_id,
                           'record_dir': '/recordings/' + cam_id, 'is_recording': False,
                           'retention_days': 7, 'recording_mode': 'no_recording'}
    (state / 'cameras.json').write_text(json.dumps(
        {'cameras': cameras, 'camera_order': [c[0] for c in CAMERAS], 'events': []}))
    return state, scratch


def start_app(work, name, state, scratch):
    password = secrets.token_urlsafe(32)
    sh('docker', 'run', '--rm', '-i', '--mount', 'type=bind,src=%s,dst=/recordings' % state,
       IMAGE, 'auth', 'set-password', USER, input=password + '\n', text=True)
    sh('sudo', 'chown', '-R', '0:0', str(state), str(scratch))
    sh('sudo', 'chmod', '700', str(state), str(scratch))
    sh('docker', 'run', '-d', '--name', name, '--read-only', '--cap-drop', 'ALL',
       '--cap-add', 'NET_BIND_SERVICE', '--security-opt', 'no-new-privileges',
       '--tmpfs', '/certs:rw,nosuid,nodev,noexec', '--tmpfs', '/tmp:rw,nosuid,nodev,noexec,size=64m',
       '-p', '127.0.0.1::443', '--env', 'NVR_EXPORT_SCRATCH_DIR=/exports',
       '--env', 'NVR_EXPORT_MAX_BYTES=33554432', '--env', 'NVR_EXPORT_TOTAL_BYTES=67108864',
       '--env', 'NVR_EXPORT_MAX_JOBS=8', '--env', 'NVR_EXPORT_PARALLEL=1',
       '--mount', 'type=bind,src=%s,dst=/exports' % scratch,
       '--mount', 'type=bind,src=%s,dst=/recordings' % state, IMAGE, stdout=subprocess.DEVNULL)
    for _ in range(60):
        probe = subprocess.run(['docker', 'exec', name, 'wget', '--no-check-certificate', '-q', '-O',
                                '/dev/null', 'https://127.0.0.1/auth/login'], capture_output=True)
        if probe.returncode == 0:
            break
        time.sleep(0.5)
    else:
        raise RuntimeError('The app did not start')
    mapping = sh('docker', 'port', name, '443/tcp', capture_output=True, text=True).stdout.splitlines()[0]
    return 'https://127.0.0.1:' + mapping.rsplit(':', 1)[1], password


def draw(origin, password, day):
    errors = []
    with sync_playwright() as p:
        browser = p.chromium.launch(channel='chrome', headless=True)
        context = browser.new_context(ignore_https_errors=True, timezone_id='UTC', viewport=VIEWPORT,
                                      color_scheme='dark', device_scale_factor=1)
        context.set_default_timeout(30000)
        page = context.new_page()
        page.on('pageerror', lambda error: errors.append(str(error)[:300]))
        page.goto(origin + '/auth/login')
        page.fill('[name=username]', USER)
        page.fill('[name=password]', password)
        page.press('[name=password]', 'Enter')
        try:
            page.wait_for_url(origin + '/', wait_until='load')
        except Exception:
            page.goto(origin + '/', wait_until='load')
        page.wait_for_function('typeof allCameras !== "undefined" && allCameras.length === %d' % len(CAMERAS))
        picker = page.locator('#timeline-date-picker')
        picker.fill(day.isoformat())
        picker.dispatch_event('change')
        page.wait_for_function('timelineSegments.length > 0')
        page.wait_for_function('!isUpdatingGrid && timelineAbort === null && loadDataTimeoutId === null'
                               ' && videoPlayers.length === %d' % len(CAMERAS))
        seek = datetime.datetime.combine(day, SEEK).strftime('%Y-%m-%dT%H:%M:%SZ')
        page.evaluate('t => { videoPlayers.forEach(v => { if (v) v.muted = true; }); seekToTime(new Date(t)); }', seek)
        page.wait_for_function('videoPlayers.length === %d && videoPlayers.every(v => v && !v.error && v.readyState >= 2)'
                               % len(CAMERAS))
        page.evaluate('() => { if (isPlaying) togglePlayPause(); }')
        page.evaluate('() => document.fonts.ready')
        page.wait_for_timeout(1000)
        OUT.parent.mkdir(parents=True, exist_ok=True)
        page.screenshot(path=str(OUT))
        browser.close()
    if errors:
        sys.stderr.write('Page errors: %s\n' % errors)


def main():
    day = datetime.datetime.now(datetime.timezone.utc).date()
    work = Path(tempfile.mkdtemp(prefix='simplenvr-snapshot.'))
    work.chmod(0o755)
    name = 'simplenvr-snapshot-%d' % os.getpid()
    try:
        state, scratch = build_state(work, day)
        origin, password = start_app(work, name, state, scratch)
        draw(origin, password, day)
    finally:
        log = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        sys.stderr.write((log.stdout + log.stderr)[-3000:])
        subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
        subprocess.run(['sudo', 'rm', '-rf', '--', str(work)])


if __name__ == '__main__':
    main()
