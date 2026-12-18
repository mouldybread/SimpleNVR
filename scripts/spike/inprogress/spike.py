#!/usr/bin/env python3
"""Throwaway browser spike for issue 53, checkpoint 3 (fourth version). Not part of the product.

Drives a real browser against server.go, which serves snapshots of a growing hybrid_fragmented MP4 that was
pre-grown to about PREROLL seconds. Each run plays at the live edge for a while, swapping to a longer snapshot
near the end, and records swap times, gaps between presented frames, jumps in media time, and the requests and
bytes the browser needed per swap. Chrome runs through Playwright; Firefox runs through Selenium, because
Playwright's Firefox build has no H.264.

Usage: spike.py BASE_URL OUT_DIR [--preroll SECONDS] [--browser chrome|firefox]
"""
import argparse
import json
import os
import statistics
import sys
import time
import traceback
import urllib.parse
import urllib.request

parser = argparse.ArgumentParser()
parser.add_argument('base')
parser.add_argument('out')
parser.add_argument('--preroll', type=int, default=0)
parser.add_argument('--browser', choices=['chrome', 'firefox'], default='chrome')
args = parser.parse_args()

BASE = args.base.rstrip('/')
OUT = args.out
PREROLL = args.preroll
SEEK_AFTER = 30
EARLY_MS = 3000
FRAGMENT_S = 2.0
MIB = 1048576
NL = chr(10)


def specs():
    if args.browser == 'firefox':
        combos = [('double', 'sidx', MIB, 0), ('double', 'sidx', MIB, 10), ('double', 'none', 0, 0), ('single', 'sidx', MIB, 0)]
    else:
        combos = [('double', 'sidx', MIB, 0), ('double', 'sidx', MIB, 5), ('double', 'sidx', MIB, 10), ('double', 'sidx', MIB, 30),
                  ('double', 'sidx', MIB // 2, 0), ('double', 'sidx', MIB // 2, 10)]
    return [{'mode': m, 'idx': i, 'cap': c, 'behind': b, 'seconds': 45 if b <= 10 else 100, 'id': '%s-%s-cap%d-behind%d' % (m, i, c, b)} for (m, i, c, b) in combos]


def page_url(spec):
    return '%s/?mode=%s&idx=%s&cap=%d&behind=%d&run=%s' % (BASE, spec['mode'], spec['idx'], spec['cap'], spec['behind'], spec['id'])


def get_json(path):
    with urllib.request.urlopen(BASE + path, timeout=10) as response:
        return json.load(response)


def wait_ready(min_fragments, timeout=1500):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            if get_json('/api/state')['fragments'] >= min_fragments:
                return
        except Exception:
            pass
        time.sleep(2)
    raise SystemExit('the server did not produce %d fragments in time' % min_fragments)


def finish_run(spec, data, seek, version, console):
    data['spec'] = spec
    data['seek'] = seek
    data['browser'] = args.browser
    data['version'] = version
    data['console'] = console[-50:]
    return data


def run_chrome(playwright, spec, seek_after):
    browser = playwright.chromium.launch(channel='chrome', headless=True, args=['--autoplay-policy=no-user-gesture-required'])
    try:
        page = browser.new_page(viewport={'width': 800, 'height': 520})
        console = []
        page.on('console', lambda message: console.append(message.text))
        page.on('pageerror', lambda error: console.append('pageerror: ' + str(error)))
        started = time.time()
        page.goto(page_url(spec))
        seek = None
        while time.time() - started < spec['seconds']:
            time.sleep(1)
            if seek is None and time.time() - started >= seek_after:
                seek = page.evaluate('window.spikeSeekBack(60)')
        data = page.evaluate('window.spikeResult()')
        version = browser.version
    finally:
        browser.close()
    return finish_run(spec, data, seek, version, console)


def run_firefox(spec, seek_after):
    from selenium import webdriver
    from selenium.webdriver.firefox.options import Options
    options = Options()
    options.add_argument('-headless')
    options.binary_location = os.environ.get('FIREFOX_BIN', '/opt/firefox/firefox')
    options.set_preference('media.autoplay.default', 0)
    options.set_preference('media.autoplay.blocking_policy', 0)
    driver = webdriver.Firefox(options=options)
    try:
        driver.set_script_timeout(60)
        started = time.time()
        driver.get(page_url(spec))
        seek = None
        while time.time() - started < spec['seconds']:
            time.sleep(1)
            if seek is None and time.time() - started >= seek_after:
                seek = driver.execute_async_script('const done = arguments[arguments.length - 1]; window.spikeSeekBack(60).then(done);')
        data = driver.execute_script('return window.spikeResult();')
        version = driver.capabilities.get('browserVersion', 'unknown')
    finally:
        driver.quit()
    return finish_run(spec, data, seek, version, [])


def med(values):
    return statistics.median(values) if values else None


def fmt(value, digits=0):
    return '-' if value is None else '%.*f' % (digits, value)


def log_entries(log, run_id):
    out = []
    for entry in log:
        query = urllib.parse.parse_qs(entry['query'])
        if query.get('r') == [run_id]:
            out.append((entry, query))
    return out


def request_rows(entries, swaps):
    by_fragments = {}
    for entry, query in entries:
        if 'frags' in query:
            by_fragments.setdefault(int(query['frags'][0]), []).append(entry)
    rows = []
    for swap in swaps:
        found = sorted(by_fragments.get(swap['fragments'], []), key=lambda e: e['at_ms'])
        if found:
            t0 = found[0]['at_ms']
            early = [e for e in found if e['at_ms'] - t0 < EARLY_MS]
            later = [e for e in found if e['at_ms'] - t0 >= EARLY_MS]
            rows.append({'fragments': swap['fragments'], 'requests': len(early), 'span_ms': max((e['done_ms'] or e['at_ms']) for e in early) - t0,
                         'bytes': sum(e['bytes'] for e in early), 'later_requests': len(later), 'later_bytes': sum(e['bytes'] for e in later)})
    return rows


def evaluate(r):
    checks = []

    def add(name, ok, detail):
        checks.append({'name': name, 'ok': bool(ok), 'detail': detail})

    add('frame timing available (requestVideoFrameCallback)', r['rvfc'], 'gaps and jumps are only measured when it is' if not r['rvfc'] else 'yes')
    first = next((e['t'] for e in r['log'] if e['type'] == 'first-frame'), None)
    add('playback starts within 2 s of opening the page', first is not None and first <= 2000, 'first frame after %s ms' % first)
    swaps = r['swaps']
    need = 5 if r['spec']['behind'] < 8 else 2
    add('at least %d snapshot swaps' % need, len(swaps) >= need, '%d swaps in %d s' % (len(swaps), r['spec']['seconds']))
    swap_ms = [s['gapMs'] for s in swaps]
    worst_frame_gap = max([g['gapMs'] for g in r['gaps']] or [0])
    add('no stall over 1 s at a swap', bool(swaps) and max(swap_ms) <= 1000 and worst_frame_gap <= 1000,
        'swap time max %s ms, median %s ms; worst gap between presented frames %d ms' % (fmt(max(swap_ms) if swap_ms else None), fmt(med(swap_ms)), worst_frame_gap))
    add('no jump in media time (including at startup)', not r['jumps'], '%d jumps%s' % (len(r['jumps']), ': ' + json.dumps(r['jumps'][:5]) if r['jumps'] else ''))
    if r['seek'] is not None:
        s = r['seek']
        add('seek back 60 s lands within 1 s and plays within 3 s', 'error' not in s and abs(s['landedErr']) <= 1.0 and s['playingMs'] <= 3000, json.dumps(s))
    errs = [e for e in r['log'] if e['type'] == 'error'] + r['errors']
    corrupted = max([s['corrupted'] or 0 for s in r['samples']] or [0])
    dropped = max([s['dropped'] or 0 for s in r['samples']] or [0])
    add('no decode or media errors', not errs and corrupted == 0, '%d errors, %d corrupted frames, up to %d dropped frames per source%s' % (len(errs), corrupted, dropped, ': ' + '; '.join(r['errors'][:3]) if r['errors'] else ''))
    return checks


def label_cap(cap):
    return '-' if not cap else '%d KiB' % (cap // 1024)


def steady(r, rows):
    at = [s['at'] for s in r['swaps']]
    intervals = [(b - a) / 1000.0 for a, b in zip(at, at[1:])]
    mib = [x['bytes'] / float(MIB) for x in rows]
    if not intervals or not mib or not med(intervals):
        return intervals, mib, None
    return intervals, mib, med(mib) / med(intervals)


def table_row(r, rows, checks, total_bytes, stream_rate):
    spec = r['spec']
    swap_ms = [s['gapMs'] for s in r['swaps']]
    intervals, mib, rate = steady(r, rows)
    reqs = [x['requests'] for x in rows]
    worst = max([g['gapMs'] for g in r['gaps']] or [0])
    cells = [
        r['browser'], spec['mode'], spec['idx'], label_cap(spec['cap']), str(spec['behind']), str(len(r['swaps'])), fmt(med(intervals), 1),
        '%s / %s' % (fmt(med(swap_ms)), fmt(max(swap_ms) if swap_ms else None)), str(worst), str(len(r['jumps'])),
        '%s / %s' % (fmt(med(reqs)), fmt(max(reqs) if reqs else None)),
        '%s / %s' % (fmt(med(mib), 1), fmt(max(mib) if mib else None, 1)),
        fmt(rate, 2), fmt(rate / stream_rate if rate is not None and stream_rate else None, 1), str(sum(1 for c in checks if not c['ok']))]
    return '| ' + ' | '.join(cells) + ' |'


def describe(r, checks, rows=None, total_bytes=0):
    spec = r['spec']
    lines = ['## %s: %s / %s / cap %s / %d s behind live (%s %s)' % (r['browser'], spec['mode'], spec['idx'], label_cap(spec['cap']), spec['behind'], r['browser'], r['version']), '', '| Check | Result | Detail |', '| --- | --- | --- |']
    for c in checks:
        lines.append('| %s | %s | %s |' % (c['name'], 'pass' if c['ok'] else 'FAIL', str(c['detail']).replace('|', '/')))
    lines += ['', 'Gaps over 150 ms between presented frames: ' + ('; '.join('%d ms at media %s s' % (g['gapMs'], g['mediaTime']) for g in r['gaps'][:15]) or 'none')]
    if rows is not None:
        swap_total = sum(x['bytes'] for x in rows)
        later = [x['later_bytes'] for x in rows if x['later_bytes']]
        lines += ['', 'Data: %.1f MiB served for the run, of which %.1f MiB went on the first 3 s of each swap; the rest is the startup load, the seek test and read-ahead that continued after a swap (%d swaps kept reading for longer than 3 s, %.1f MiB).' % (total_bytes / float(MIB), swap_total / float(MIB), len(later), sum(later) / float(MIB))]
    lines += ['', 'Frames presented while the first element was still hidden: %s.' % r.get('hiddenFrames', 'n/a')]
    if r.get('notes'):
        lines += ['', 'Notes: ' + ' / '.join(r['notes'][:12])]
    if r['console']:
        lines += ['', 'Page console: ' + ' / '.join(r['console'][:10])]
    return NL.join(lines) + NL


def save(name, value):
    with open(os.path.join(OUT, name), 'w') as handle:
        json.dump(value, handle, indent=1)


def report(results, log, start_state, end_state):
    per_fragment = end_state['file_bytes'] / float(max(1, end_state['fragments'])) / MIB
    stream_rate = per_fragment / FRAGMENT_S
    head = ['# Issue 53 checkpoint 3 spike, fourth version (%s)' % args.browser, '',
            'Synthetic camera, 2 s keyframes, FFmpeg hybrid_fragmented. File pre-grown to about %d s (%d fragments when the runs started, %d at the end), about %.2f MiB per fragment, so the stream itself is about %.2f MiB/s.' % (PREROLL, start_state['fragments'], end_state['fragments'], per_fragment, stream_rate), '',
            'Cap is the longest Range response the server will send. Behind live is how far the player stays behind the newest fragment. Steady MiB/s is the median data fetched in the first 3 s of a swap divided by the median time between swaps, so it leaves out the startup load, the seek test and read-ahead after a swap; the multiple is that over the stream rate.', '',
            '| Browser | Mode | Index | Cap | Behind live s | Swaps | Swap interval s | Swap ms median / max | Worst frame gap ms | Media jumps | Requests per swap median / max | MiB per swap median / max | Steady MiB/s | Steady multiple of stream | Failed checks |',
            '| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |']
    body = []
    failed_runs = 0
    for r in results:
        try:
            entries = log_entries(log, r['spec']['id'])
            rows = request_rows(entries, r['swaps'])
            total_bytes = sum(e['bytes'] for e, q in entries)
            checks = evaluate(r)
            r['checks'] = checks
            r['request_rows'] = rows
            if any(not c['ok'] for c in checks):
                failed_runs += 1
            head.append(table_row(r, rows, checks, total_bytes, stream_rate))
            body.append(describe(r, checks, rows, total_bytes))
        except Exception:
            failed_runs += 1
            body.append('## report error for ' + r['spec']['id'] + NL + NL + traceback.format_exc() + NL)
    return NL.join(head) + NL + NL + NL.join(body), failed_runs


def main():
    os.makedirs(OUT, exist_ok=True)
    wait_ready(max(4, PREROLL // 2 - 6))
    start_state = get_json('/api/state')
    results = []
    if args.browser == 'chrome':
        from playwright.sync_api import sync_playwright
        with sync_playwright() as p:
            for spec in specs():
                results.append(run_chrome(p, spec, SEEK_AFTER))
    else:
        for spec in specs():
            results.append(run_firefox(spec, SEEK_AFTER))
    log = get_json('/api/requests')
    end_state = get_json('/api/state')
    save('results.json', results)
    save('requests.json', log)
    save('state.json', {'start': start_state, 'end': end_state})
    summary, failed_runs = report(results, log, start_state, end_state)
    with open(os.path.join(OUT, 'summary.md'), 'w') as handle:
        handle.write(summary)
    print(summary)
    print('runs with a failed check:', failed_runs, 'of', len(results))
    sys.exit(0 if failed_runs < len(results) else 1)


if __name__ == '__main__':
    main()
