#!/usr/bin/env python3
'''Takes screenshots of the web interface for review and, when asked, compares them with a baseline.

Run by .github/workflows/gui-review.yml. It reuses the example cameras and the app start-up from
scripts/ci/gui-snapshot.py, so the pictures use the same fixtures as the README picture. Nothing is
pushed and no pull request is opened: the pictures are uploaded as a workflow artifact.

The video pictures (their grain differs on every run) and the random confirmation codes in the delete
and clear dialogs are hidden before each picture, so those areas are never compared.

Usage: gui-review.py OUT_DIR SCHEMES LABEL=IMAGE [LABEL=IMAGE]
  SCHEMES   dark, light or both (the browser colour scheme)
  THEME     (environment variable) system, light or dark: the saved choice of the header switch, set before each page loads
  The first LABEL=IMAGE is the candidate, the second (optional) is the baseline.
'''
import datetime
import importlib.util
import sys
import tempfile
import os
from pathlib import Path

from PIL import Image, ImageChops
from playwright.sync_api import sync_playwright

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('gui_snapshot', HERE / 'gui-snapshot.py')
snap = importlib.util.module_from_spec(spec)
spec.loader.exec_module(snap)

# Name, script that opens it. None is the page itself, with the cameras at 12:15 UTC.
SHOTS = [
    ('main', None),
    ('cameras-dialog', 'openCameraSettings()'),
    ('events-dialog', 'openEventsModal()'),
    ('export-panel', 'openExportPanel()'),
    ('session-dialog', 'openSessionSettings()'),
    ('mqtt-dialog', 'openMQTTSettings()'),
    ('esphome-dialog', 'openESPHomeSettings()'),
    ('delete-cameras', 'openDeleteAllCamerasModal()'),
    ('delete-recordings', 'openDeleteAllRecordingsModal()'),
    ('clear-events', 'openClearEventsModal()'),
]

# Things that change on every run. They keep their space on the page but are not drawn.
MASK_CSS = ('video { visibility: hidden !important; } '
            '#delete-code, #delete-cameras-code, #clear-events-code { visibility: hidden !important; }')


# The saved theme choice. The header switch keeps it in localStorage; system leaves it unset.
THEME = os.environ.get('THEME', 'system')


def ready(page, origin):
    page.goto(origin + '/', wait_until='load')
    page.wait_for_function('typeof allCameras !== "undefined" && allCameras.length === %d' % len(snap.CAMERAS))


def shoot(origin, password, day, scheme, folder, notes):
    folder.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as p:
        browser = p.chromium.launch(channel='chrome', headless=True)
        context = browser.new_context(ignore_https_errors=True, timezone_id='UTC', viewport=snap.VIEWPORT,
                                      color_scheme=scheme, device_scale_factor=1)
        context.set_default_timeout(30000)
        if THEME in ('light', 'dark'):
            context.add_init_script("try { localStorage.setItem('simplenvr-theme', '%s'); } catch (e) {}" % THEME)
        page = context.new_page()
        page.on('pageerror', lambda error: notes.append('page error: ' + str(error)[:300]))
        page.goto(origin + '/auth/login')
        page.fill('[name=username]', snap.USER)
        page.fill('[name=password]', password)
        page.press('[name=password]', 'Enter')
        try:
            page.wait_for_url(origin + '/', wait_until='load')
        except Exception:
            page.goto(origin + '/', wait_until='load')
        for name, opener in SHOTS:
            try:
                ready(page, origin)
                if opener is None:
                    picker = page.locator('#timeline-date-picker')
                    picker.fill(day.isoformat())
                    picker.dispatch_event('change')
                    page.wait_for_function('timelineSegments.length > 0')
                    page.wait_for_function('!isUpdatingGrid && timelineAbort === null && loadDataTimeoutId === null'
                                           ' && videoPlayers.length === %d' % len(snap.CAMERAS))
                    seek = datetime.datetime.combine(day, snap.SEEK).strftime('%Y-%m-%dT%H:%M:%SZ')
                    page.evaluate('t => { videoPlayers.forEach(v => { if (v) v.muted = true; }); seekToTime(new Date(t)); }', seek)
                    page.wait_for_function('videoPlayers.length === %d && videoPlayers.every(v => v && !v.error && v.readyState >= 2)'
                                           % len(snap.CAMERAS))
                    page.evaluate('() => { if (isPlaying) togglePlayPause(); }')
                else:
                    page.evaluate(opener)
                page.add_style_tag(content=MASK_CSS)
                page.evaluate('() => document.fonts.ready')
                page.wait_for_timeout(1200)
                page.screenshot(path=str(folder / (name + '.png')))
            except Exception as error:
                notes.append('%s: not taken (%s)' % (name, str(error).splitlines()[0][:200]))
        browser.close()


def run_tree(label, image, schemes, out):
    snap.IMAGE = image
    day = datetime.datetime.now(datetime.timezone.utc).date()
    work = Path(tempfile.mkdtemp(prefix='simplenvr-review.'))
    work.chmod(0o755)
    name = 'simplenvr-review-%s-%d' % (label, os.getpid())
    notes = []
    try:
        state, scratch = snap.build_state(work, day)
        origin, password = snap.start_app(work, name, state, scratch)
        for scheme in schemes:
            shoot(origin, password, day, scheme, out / label / scheme, notes)
    finally:
        snap.subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
        snap.subprocess.run(['sudo', 'rm', '-rf', '--', str(work)])
    return notes


def compare(out, schemes, a, b):
    lines = ['| Scheme | Picture | Different pixels | Where (x0,y0 to x1,y1) |', '|---|---|---|---|']
    for scheme in schemes:
        for name, _ in SHOTS:
            fa, fb = out / a / scheme / (name + '.png'), out / b / scheme / (name + '.png')
            if not (fa.exists() and fb.exists()):
                lines.append('| %s | %s | missing in one run | |' % (scheme, name))
                continue
            ia, ib = Image.open(fa).convert('RGB'), Image.open(fb).convert('RGB')
            if ia.size != ib.size:
                lines.append('| %s | %s | sizes differ %s vs %s | |' % (scheme, name, ia.size, ib.size))
                continue
            diff = ImageChops.difference(ia, ib)
            box = diff.getbbox()
            if box is None:
                lines.append('| %s | %s | 0 | identical |' % (scheme, name))
                continue
            count = diff.convert('L').point(lambda v: 255 if v else 0).histogram()[255]
            target = out / 'diff' / scheme
            target.mkdir(parents=True, exist_ok=True)
            diff.point(lambda v: 255 if v else 0).save(target / (name + '.png'))
            lines.append('| %s | %s | %d | %d,%d to %d,%d |' % ((scheme, name, count) + box))
    return lines


def main():
    out = Path(sys.argv[1])
    schemes = ['dark', 'light'] if sys.argv[2] == 'both' else [sys.argv[2]]
    trees = [arg.split('=', 1) for arg in sys.argv[3:5]]
    summary = ['# GUI review pictures', '', 'Candidate: `%s`. Schemes: %s. Saved theme: %s.' % (trees[0][0], ', '.join(schemes), THEME), '']
    for label, image in trees:
        for note in run_tree(label, image, schemes, out):
            summary.append('- %s: %s' % (label, note))
    if len(trees) == 2:
        summary += ['', '## Candidate against baseline', ''] + compare(out, schemes, trees[0][0], trees[1][0])
        summary += ['', 'Videos and the random delete codes are hidden, so they are not compared. Other small differences can come from numbers that change between runs, such as disk usage.']
    (out / 'summary.md').write_text('\n'.join(summary) + '\n')


if __name__ == '__main__':
    main()
