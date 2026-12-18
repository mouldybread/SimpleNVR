#!/usr/bin/env python3
"""Throwaway browser spike for issue 53, checkpoint 3 (second version). Not part of the product.

Drives Chrome against server.go, which serves snapshots of a growing hybrid_fragmented MP4 that was pre-grown to
about PREROLL seconds. For each combination of swap method (one video element, or two) and snapshot index form
(none, a synthesised mfra box, a synthesised sidx box) it plays at the live edge for a while, swapping to a longer
snapshot near the end, and records swap times, gaps between presented frames, jumps in media time, and the
requests Chrome made per swap. Writes results.json, summary.md and the server's request log.

Usage: spike.py BASE_URL OUT_DIR [PREROLL_SECONDS]
"""
import json
import os
import statistics
import sys
import time
import urllib.parse
import urllib.request

from playwright.sync_api import sync_playwright

BASE = sys.argv[1].rstrip('/')
OUT = sys.argv[2]
PREROLL = int(sys.argv[3]) if len(sys.argv) > 3 else 0
RUNS = [('single', 'none'), ('single', 'mfra'), ('single', 'sidx'), ('double', 'none'), ('double', 'mfra'), ('double', 'sidx')]
RUN_SECONDS = 45
SEEK_AFTER = 30
NL = chr(10)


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


def run_mode(playwright, mode, idx, seconds, seek_after):
    browser = playwright.chromium.launch(channel='chrome', headless=True, args=['--autoplay-policy=no-user-gesture-required'])
    try:
        page = browser.new_page(viewport={'width': 800, 'height': 520})
        console = []
        page.on('console', lambda message: console.append(message.text))
        page.on('pageerror', lambda error: console.append('pageerror: ' + str(error)))
        started = time.time()
        page.goto('%s/?mode=%s&idx=%s' % (BASE, mode, idx))
        seek = None
        while time.time() - started < seconds:
            time.sleep(1)
            if seek_after is not None and seek is None and time.time() - started >= seek_after:
                seek = page.evaluate('window.spikeSeekBack(60)')
        data = page.evaluate('window.spikeResult()')
        version = browser.version
    finally:
        browser.close()
    data['seek'] = seek
    data['chrome'] = version
    data['console'] = console[-50:]
    return data


def med(values):
    return statistics.median(values) if values else None


def fmt(value, digits=0):
    return '-' if value is None else '%.*f' % (digits, value)


def request_rows(log, mode, idx, swaps):
    wanted = mode + '-' + idx
    by_fragments = {}
    for entry in log:
        query = urllib.parse.parse_qs(entry['query'])
        if query.get('r') == [wanted] and 'frags' in query:
            by_fragments.setdefault(int(query['frags'][0]), []).append(entry)
    rows = []
    for swap in swaps:
        entries = by_fragments.get(swap['fragments'], [])
        if entries:
            starts = [e['at_ms'] for e in entries]
            ends = [e['done_ms'] or e['at_ms'] for e in entries]
            rows.append({'fragments': swap['fragments'], 'requests': len(entries), 'span_ms': max(ends) - min(starts), 'bytes': sum(e['bytes'] for e in entries)})
    return rows


def evaluate(r):
    checks = []

    def add(name, ok, detail):
        checks.append({'name': name, 'ok': bool(ok), 'detail': detail})

    first = next((e['t'] for e in r['log'] if e['type'] == 'first-frame'), None)
    add('playback starts within 2 s of opening the page', first is not None and first <= 2000, 'first frame after %s ms' % first)
    swaps = r['swaps']
    add('at least 5 snapshot swaps', len(swaps) >= 5, '%d swaps' % len(swaps))
    swap_ms = [s['gapMs'] for s in swaps]
    worst_frame_gap = max([g['gapMs'] for g in r['gaps']] or [0])
    add('no stall over 1 s at a swap', bool(swaps) and max(swap_ms) <= 1000 and worst_frame_gap <= 1000,
        'swap time max %s ms, median %s ms; worst gap between presented frames %d ms' % (fmt(max(swap_ms) if swap_ms else None), fmt(med(swap_ms)), worst_frame_gap))
    add('no jump in media time at a swap', not r['jumps'], '%d jumps%s' % (len(r['jumps']), ': ' + json.dumps(r['jumps'][:5]) if r['jumps'] else ''))
    if r['seek'] is not None:
        s = r['seek']
        add('seek back 60 s lands within 1 s and plays within 3 s', 'error' not in s and abs(s['landedErr']) <= 1.0 and s['playingMs'] <= 3000, json.dumps(s))
    errs = [e for e in r['log'] if e['type'] == 'error'] + r['errors']
    corrupted = max([s['corrupted'] or 0 for s in r['samples']] or [0])
    dropped = max([s['dropped'] or 0 for s in r['samples']] or [0])
    add('no decode or media errors', not errs and corrupted == 0, '%d errors, %d corrupted frames, up to %d dropped frames per source' % (len(errs), corrupted, dropped))
    return checks


def table_row(r, rows, checks):
    swap_ms = [s['gapMs'] for s in r['swaps']]
    reqs = [x['requests'] for x in rows]
    spans = [x['span_ms'] for x in rows]
    mib = [x['bytes'] / 1048576.0 for x in rows]
    worst = max([g['gapMs'] for g in r['gaps']] or [0])
    frags = [s['fragments'] for s in r['swaps']]
    return '| %s | %s | %s | %d | %s / %s | %d | %d | %s / %s | %s / %s | %s | %d |' % (
        r['mode'], r['idx'], fmt(med(frags)), len(r['swaps']), fmt(med(swap_ms)), fmt(max(swap_ms) if swap_ms else None), worst, len(r['jumps']),
        fmt(med(reqs)), fmt(max(reqs) if reqs else None), fmt(med(spans)), fmt(max(spans) if spans else None), fmt(med(mib), 1), sum(1 for c in checks if not c['ok']))


def describe(r, checks):
    lines = ['## ' + r['mode'] + ' / index ' + r['idx'] + ' (Chrome ' + r['chrome'] + ')', '', '| Check | Result | Detail |', '| --- | --- | --- |']
    for c in checks:
        lines.append('| %s | %s | %s |' % (c['name'], 'pass' if c['ok'] else 'FAIL', str(c['detail']).replace('|', '/')))
    lines += ['', 'Gaps over 150 ms between presented frames: ' + ('; '.join('%d ms at media %s s' % (g['gapMs'], g['mediaTime']) for g in r['gaps'][:15]) or 'none')]
    if r['console']:
        lines += ['', 'Page console: ' + ' / '.join(r['console'][:10])]
    return NL.join(lines) + NL


def main():
    os.makedirs(OUT, exist_ok=True)
    wait_ready(max(4, PREROLL // 2 - 6))
    start_state = get_json('/api/state')
    results = []
    with sync_playwright() as p:
        for mode, idx in RUNS:
            results.append(run_mode(p, mode, idx, RUN_SECONDS, SEEK_AFTER if mode == 'single' else None))
    log = get_json('/api/requests')
    end_state = get_json('/api/state')
    per_fragment = end_state['file_bytes'] / max(1, end_state['fragments']) / 1048576.0
    head = ['# Issue 53 checkpoint 3 spike, second version', '',
            'Synthetic camera, 2 s keyframes, FFmpeg hybrid_fragmented. File pre-grown to about %d s (%d fragments when the runs started, %d at the end), about %.2f MiB per fragment.' % (PREROLL, start_state['fragments'], end_state['fragments'], per_fragment), '',
            'Index forms: none = the file unchanged; mfra = a synthesised mfra box appended; sidx = a synthesised sidx box inserted after moov.', '',
            '| Mode | Index | Median fragments | Swaps | Swap ms median / max | Worst frame gap ms | Media jumps | Requests per swap median / max | Request span ms median / max | MiB per swap | Failed checks |',
            '| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |']
    body = []
    failed_runs = 0
    for r in results:
        rows = request_rows(log, r['mode'], r['idx'], r['swaps'])
        checks = evaluate(r)
        r['checks'] = checks
        r['request_rows'] = rows
        if any(not c['ok'] for c in checks):
            failed_runs += 1
        head.append(table_row(r, rows, checks))
        body.append(describe(r, checks))
    summary = NL.join(head) + NL + NL + NL.join(body)
    with open(os.path.join(OUT, 'results.json'), 'w') as handle:
        json.dump(results, handle, indent=1)
    with open(os.path.join(OUT, 'summary.md'), 'w') as handle:
        handle.write(summary)
    with open(os.path.join(OUT, 'requests.json'), 'w') as handle:
        json.dump(log, handle)
    with open(os.path.join(OUT, 'state.json'), 'w') as handle:
        json.dump({'start': start_state, 'end': end_state}, handle, indent=1)
    print(summary)
    print('runs with a failed check:', failed_runs, 'of', len(results))
    sys.exit(0 if failed_runs < len(results) else 1)


main()
