#!/usr/bin/env python3
"""Throwaway browser spike for issue 53, checkpoint 3. Not part of the product.

Drives Chrome against server.go: plays the newest snapshot of a growing hybrid_fragmented MP4 at the live edge,
swapping to a longer snapshot near its end, first with one video element and then with two. Checks the pass
criteria proposed in the checkpoint plan (#110) and writes results.json, summary.md and the server's request log.

Usage: spike.py BASE_URL OUT_DIR
"""
import json
import os
import statistics
import sys
import time
import urllib.request

from playwright.sync_api import sync_playwright

BASE = sys.argv[1].rstrip('/')
OUT = sys.argv[2]
SINGLE_SECONDS = 100
DOUBLE_SECONDS = 50
SEEK_AFTER = 85
NL = chr(10)


def get_json(path):
    with urllib.request.urlopen(BASE + path, timeout=5) as response:
        return json.load(response)


def wait_ready(min_fragments=4, timeout=150):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            if get_json('/api/state')['fragments'] >= min_fragments:
                return
        except Exception:
            pass
        time.sleep(1)
    raise SystemExit('the server did not produce fragments in time')


def run_mode(playwright, mode, seconds, seek_after):
    browser = playwright.chromium.launch(channel='chrome', headless=True, args=['--autoplay-policy=no-user-gesture-required'])
    try:
        page = browser.new_page(viewport={'width': 800, 'height': 520})
        console = []
        page.on('console', lambda message: console.append(message.text))
        page.on('pageerror', lambda error: console.append('pageerror: ' + str(error)))
        started = time.time()
        page.goto(BASE + '/?mode=' + mode)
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


def evaluate(r):
    checks = []

    def add(name, ok, detail):
        checks.append({'name': name, 'ok': bool(ok), 'detail': detail})

    first = next((e['t'] for e in r['log'] if e['type'] == 'first-frame'), None)
    add('playback starts within 2 s', first is not None and first <= 2000, 'first frame after %s ms' % first)
    swaps = r['swaps']
    add('at least 5 snapshot swaps', len(swaps) >= 5, '%d swaps' % len(swaps))
    lags = [s['produced'] - s['newEnd'] for s in swaps if s.get('produced') is not None]
    add('playable end within 4 s of the media produced (one keyframe interval plus 2 s)', bool(lags) and max(lags) <= 4.0,
        'lag max %.2f s, median %.2f s' % (max(lags), statistics.median(lags)) if lags else 'no swaps')
    swap_gaps = [s['gapMs'] for s in swaps]
    worst_frame_gap = max([g['gapMs'] for g in r['gaps']] or [0])
    add('no stall over 1 s at a swap', bool(swaps) and max(swap_gaps) <= 1000 and worst_frame_gap <= 1000,
        'swap time max %s ms, median %s ms; worst gap between presented frames %d ms' % (max(swap_gaps) if swap_gaps else None, statistics.median(swap_gaps) if swap_gaps else None, worst_frame_gap))
    if r['seek'] is not None:
        s = r['seek']
        add('seek back 60 s lands within 1 s and plays within 3 s', 'error' not in s and abs(s['landedErr']) <= 1.0 and s['playingMs'] <= 3000, json.dumps(s))
    errs = [e for e in r['log'] if e['type'] == 'error'] + r['errors']
    corrupted = max([s['corrupted'] or 0 for s in r['samples']] or [0])
    dropped = max([s['dropped'] or 0 for s in r['samples']] or [0])
    add('no decode or media errors', not errs and corrupted == 0, '%d errors, %d corrupted frames, up to %d dropped frames per source' % (len(errs), corrupted, dropped))
    return checks


def describe(r, checks):
    lines = ['## Mode: ' + r['mode'] + ' (Chrome ' + r['chrome'] + ')', '', '| Check | Result | Detail |', '| --- | --- | --- |']
    for c in checks:
        lines.append('| %s | %s | %s |' % (c['name'], 'pass' if c['ok'] else 'FAIL', str(c['detail']).replace('|', '/')))
    lines += ['', 'Swaps (fragments, swap time ms, jump s): ' + '; '.join('%s, %s, %s' % (s['fragments'], s['gapMs'], s.get('jumpS', '-')) for s in r['swaps'][:20])]
    lines += ['', 'Gaps over 150 ms between presented frames: ' + ('; '.join('%d ms at media %s s' % (g['gapMs'], g['mediaTime']) for g in r['gaps'][:20]) or 'none')]
    if r['console']:
        lines += ['', 'Page console: ' + ' / '.join(r['console'][:10])]
    return NL.join(lines) + NL


def main():
    os.makedirs(OUT, exist_ok=True)
    wait_ready()
    results = []
    with sync_playwright() as p:
        results.append(run_mode(p, 'single', SINGLE_SECONDS, SEEK_AFTER))
        results.append(run_mode(p, 'double', DOUBLE_SECONDS, None))
    summary = ['# Issue 53 checkpoint 3 spike', '', 'Synthetic 1280x720 25 fps camera, 2 s keyframes, FFmpeg hybrid_fragmented, snapshots served over Range with no-store.', '']
    failed = 0
    for r in results:
        checks = evaluate(r)
        r['checks'] = checks
        failed += sum(1 for c in checks if not c['ok'])
        summary.append(describe(r, checks))
    with open(os.path.join(OUT, 'results.json'), 'w') as handle:
        json.dump(results, handle, indent=1)
    with open(os.path.join(OUT, 'summary.md'), 'w') as handle:
        handle.write(NL.join(summary))
    for name, path in (('requests.json', '/api/requests'), ('state.json', '/api/state')):
        try:
            with open(os.path.join(OUT, name), 'w') as handle:
                json.dump(get_json(path), handle, indent=1)
        except Exception as error:
            print('could not save', name, error)
    print(NL.join(summary))
    print('failed checks:', failed)
    sys.exit(1 if failed else 0)


main()
