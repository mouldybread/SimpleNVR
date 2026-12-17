#!/usr/bin/env python3
'''Checks the light and dark theme in a real browser (#60, docs/specs/theme.md).

Run by .github/workflows/theme-check.yml. It starts the app image with the example cameras from
scripts/ci/gui-snapshot.py, then drives Chrome and records a pass or fail for each check. It exits 1 if any
check fails, and writes a table of every check to OUT_DIR/summary.md. Pictures of each state go in OUT_DIR too.

Checks
  sign-in page      follows the OS setting, and ignores a saved choice (it has no script)
  main page         for each OS setting (dark, light): the header switch steps System, Light, Dark, System;
                    the button label, data-theme and the saved choice are right at every step; the choice survives
                    a reload; the page colours match the theme (dark is the old #1a1a1a, light is light with
                    readable text); a forced choice beats the OS setting
  timeline canvas   redraws when the effective theme changes, and the light canvas is brighter than the dark one
  page errors       none in any theme

Usage: theme-check.py OUT_DIR IMAGE
'''
import datetime
import importlib.util
import os
import re
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import sync_playwright

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('gui_snapshot', HERE / 'gui-snapshot.py')
snap = importlib.util.module_from_spec(spec)
spec.loader.exec_module(snap)

STORAGE_KEY = 'simplenvr-theme'
NAMES = {'system': 'System', 'light': 'Light', 'dark': 'Dark'}
NEXT = {'system': 'light', 'light': 'dark', 'dark': 'system'}
DARK_PAGE = 'rgb(26, 26, 26)'  # the dark page background before the theme work (#1a1a1a): it must not change
MIN_CONTRAST = 4.5

results = []


def check(name, ok, detail=''):
    results.append((name, bool(ok), str(detail)))


def parse_rgb(text):
    numbers = re.findall(r'[\d.]+', text or '')
    return tuple(float(n) for n in numbers[:3]) if len(numbers) >= 3 else (0.0, 0.0, 0.0)


def luminance(rgb):
    def channel(value):
        value = value / 255.0
        return value / 12.92 if value <= 0.03928 else ((value + 0.055) / 1.055) ** 2.4
    r, g, b = (channel(c) for c in rgb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast(a, b):
    high, low = max(luminance(a), luminance(b)), min(luminance(a), luminance(b))
    return (high + 0.05) / (low + 0.05)


# The page background is the first solid background from <body> up to <html>.
READ = r"""() => {
  const solid = c => c !== 'transparent' && !/^rgba\(.*,\s*0\)$/.test(c);
  const bg = [document.body, document.documentElement].map(e => getComputedStyle(e).backgroundColor).find(solid) || '';
  let saved = null;
  try { saved = localStorage.getItem('KEY'); } catch (e) { saved = 'unreadable'; }
  return { bg: bg, text: getComputedStyle(document.body).color,
           theme: document.documentElement.getAttribute('data-theme'), saved: saved };
}""".replace('KEY', STORAGE_KEY)

CANVAS = r"""() => {
  const c = document.getElementById('timeline-canvas');
  if (!c) return null;
  const d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data;
  let sum = 0;
  for (let i = 0; i < d.length; i += 4) sum += 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2];
  return { url: c.toDataURL(), mean: sum / (d.length / 4) / 255 };
}"""

CHANGED = """u => { const c = document.getElementById('timeline-canvas'); return !!c && c.toDataURL() !== u; }"""


def new_page(browser, scheme, errors, label):
    context = browser.new_context(ignore_https_errors=True, timezone_id='UTC', viewport=snap.VIEWPORT,
                                  color_scheme=scheme, device_scale_factor=1)
    context.set_default_timeout(30000)
    page = context.new_page()
    page.on('pageerror', lambda error: errors.append('%s: %s' % (label, str(error)[:200])))
    return context, page


def sign_in(page, origin, password):
    page.goto(origin + '/auth/login')
    page.fill('[name=username]', snap.USER)
    page.fill('[name=password]', password)
    page.press('[name=password]', 'Enter')
    try:
        page.wait_for_url(origin + '/', wait_until='load')
    except Exception:
        page.goto(origin + '/', wait_until='load')


def load_main(page, origin, day):
    page.goto(origin + '/', wait_until='load')
    page.wait_for_function('typeof allCameras !== "undefined" && allCameras.length === %d' % len(snap.CAMERAS))
    picker = page.locator('#timeline-date-picker')
    picker.fill(day.isoformat())
    picker.dispatch_event('change')
    page.wait_for_function('timelineSegments.length > 0')
    page.evaluate('() => document.querySelectorAll("video").forEach(v => v.pause())')
    page.wait_for_timeout(800)


def judge(where, page, want):
    info = page.evaluate(READ)
    bg, text = parse_rgb(info['bg']), parse_rgb(info['text'])
    ratio = contrast(bg, text)
    detail = 'background %s, text %s, contrast %.1f:1' % (info['bg'], info['text'], ratio)
    if want == 'dark':
        ok = info['bg'] == DARK_PAGE and luminance(text) > 0.7 and ratio >= MIN_CONTRAST
    else:
        ok = luminance(bg) > 0.7 and luminance(text) < 0.2 and ratio >= MIN_CONTRAST
    check('%s: page colours are %s' % (where, want), ok, detail)
    return info


def sign_in_page(browser, origin, errors):
    for scheme in ('dark', 'light'):
        other = 'light' if scheme == 'dark' else 'dark'
        context, page = new_page(browser, scheme, errors, 'sign-in page, OS %s' % scheme)
        page.goto(origin + '/auth/login', wait_until='load')
        info = judge('sign-in page, OS %s' % scheme, page, scheme)
        check('sign-in page, OS %s: no data-theme' % scheme, info['theme'] is None, 'got %r' % info['theme'])
        page.evaluate('v => localStorage.setItem("%s", v)' % STORAGE_KEY, other)
        page.reload(wait_until='load')
        judge('sign-in page, OS %s, saved choice %s' % (scheme, other), page, scheme)
        context.close()


def verify(page, out, means, scheme, state, saved, step, reloaded=False):
    where = 'main page, OS %s, %s%s' % (scheme, NAMES[state], ', after reload' if reloaded else '')
    effective = scheme if state == 'system' else state
    want_label = 'Theme: %s. Switch to %s.' % (NAMES[state], NAMES[NEXT[state]])
    got_label = page.locator('#theme-btn').get_attribute('aria-label')
    check(where + ': button label', got_label == want_label, 'got %r, want %r' % (got_label, want_label))
    info = judge(where, page, effective)
    forced = None if state == 'system' else state
    check(where + ': data-theme', info['theme'] == forced, 'got %r, want %r' % (info['theme'], forced))
    check(where + ': saved choice', info['saved'] == saved, 'got %r, want %r' % (info['saved'], saved))
    if not reloaded:
        page.screenshot(path=str(out / ('os-%s-step%d-%s.png' % (scheme, step, state))))
        sample = page.evaluate(CANVAS)
        check(where + ': timeline canvas exists', sample is not None)
        if sample is not None:
            means.setdefault(effective, []).append(sample['mean'])


def main_page(browser, origin, password, day, scheme, out, errors):
    label = 'main page, OS %s' % scheme
    context, page = new_page(browser, scheme, errors, label)
    sign_in(page, origin, password)
    load_main(page, origin, day)
    check(label + ': header switch exists', page.locator('#theme-btn').count() == 1)
    means = {}
    state, saved = 'system', None
    for step in range(4):
        verify(page, out, means, scheme, state, saved, step)
        if state in ('light', 'dark'):
            page.reload(wait_until='load')
            page.wait_for_selector('#timeline-canvas', state='attached')
            page.wait_for_timeout(800)
            verify(page, out, means, scheme, state, state, step, reloaded=True)
        if step == 3:
            break
        before = page.evaluate(CANVAS)
        following = NEXT[state]
        page.click('#theme-btn')
        state, saved = following, following
        if before is not None:
            was = scheme if NEXT_BACK[following] == 'system' else NEXT_BACK[following]
            now = scheme if following == 'system' else following
            if was != now:
                try:
                    page.wait_for_function(CHANGED, arg=before['url'], timeout=5000)
                    check('%s: canvas redraws when it changes to %s' % (label, NAMES[following]), True)
                except Exception:
                    check('%s: canvas redraws when it changes to %s' % (label, NAMES[following]), False,
                          'the canvas did not change within 5 seconds')
            else:
                page.wait_for_timeout(600)
        page.wait_for_timeout(400)
    if 'light' in means and 'dark' in means:
        light, dark = max(means['light']), min(means['dark'])
        check(label + ': light canvas is brighter than dark canvas', light > dark + 0.15,
              'mean brightness light %.2f, dark %.2f' % (light, dark))
    else:
        check(label + ': canvas measured in both themes', False, 'measured: %s' % sorted(means))
    context.close()


# The state before each state in the cycle, to know what the canvas showed before a click.
NEXT_BACK = {v: k for k, v in NEXT.items()}


def attempt(name, work):
    try:
        work()
    except Exception as error:
        text = str(error).splitlines()[0][:200] if str(error) else ''
        check('%s ran to the end' % name, False, '%s: %s' % (type(error).__name__, text))


def write_summary(out):
    failed = [r for r in results if not r[1]]
    lines = ['# Theme check', '', '%d checks, %d failed.' % (len(results), len(failed)), '',
             '| Result | Check | Detail |', '|---|---|---|']
    for name, ok, detail in sorted(results, key=lambda r: r[1]):
        lines.append('| %s | %s | %s |' % ('pass' if ok else '**FAIL**', name, detail.replace('|', '/')))
    (out / 'summary.md').write_text('\n'.join(lines) + '\n')
    return failed


def main():
    out = Path(sys.argv[1])
    snap.IMAGE = sys.argv[2]
    out.mkdir(parents=True, exist_ok=True)
    day = datetime.datetime.now(datetime.timezone.utc).date()
    work = Path(tempfile.mkdtemp(prefix='simplenvr-theme.'))
    work.chmod(0o755)
    name = 'simplenvr-theme-%d' % os.getpid()
    errors = []
    try:
        state, scratch = snap.build_state(work, day)
        origin, password = snap.start_app(work, name, state, scratch)
        with sync_playwright() as p:
            browser = p.chromium.launch(channel='chrome', headless=True)
            attempt('sign-in page checks', lambda: sign_in_page(browser, origin, errors))
            for scheme in ('dark', 'light'):
                attempt('main page checks, OS %s' % scheme,
                        lambda s=scheme: main_page(browser, origin, password, day, s, out, errors))
            browser.close()
    except Exception as error:
        check('the app started and the browser ran', False, '%s: %s' % (type(error).__name__, str(error)[:200]))
    finally:
        snap.subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
        snap.subprocess.run(['sudo', 'rm', '-rf', '--', str(work)])
    check('no page errors in any theme', not errors, '; '.join(errors[:5]))
    failed = write_summary(out)
    sys.exit(1 if failed else 0)


if __name__ == '__main__':
    main()
