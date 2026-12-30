"""Judging what the browser probe recorded (tests/firefox/probe.js). Pure functions, no browser needed, so they are
unit tested on their own (tests/firefox/test_analysis.py).

A sample is {"t": ms on the page clock, "playing": the page's isPlaying, "video": None or {"v", "src", "ct", "dur",
"abs" (ms since epoch of the picture, from the timeline), "paused", "ended", "seeking", "ready", "err"}}.
An event is {"t", "kind", ...}.
"""

CAUSE_KINDS = ('seekToTime', 'SET src', 'SET currentTime', 'video:ended', 'user:')


def _is_cause(event):
    return any(event['kind'].startswith(k) for k in CAUSE_KINDS)


def _running(sample):
    v = sample.get('video')
    return bool(v) and not v['paused'] and not v['ended'] and v.get('abs') is not None


def judge_cells(samples, fps):
    """Playback of several cameras that all show the same source: how far each cell got, which files it played and how
    far apart the cells were. A sample is {"t", "playing", "cells": [None or {"src", "abs", "n"}]}."""
    count = max((len(s['cells']) for s in samples), default=0)
    cells = []
    for index in range(count):
        seen = [(s['t'], s['cells'][index]) for s in samples if index < len(s['cells']) and s['cells'][index]]
        numbers = [(t, c['n']) for t, c in seen if c['n'] is not None]
        ratio = 0
        if len(numbers) > 1 and numbers[-1][0] > numbers[0][0]:
            ratio = (numbers[-1][1] - numbers[0][1]) / fps * 1000 / (numbers[-1][0] - numbers[0][0])
        files = []
        for _, c in seen:
            name = c['src'].split('?')[0].split('#')[0]
            if name not in files:
                files.append(name)
        back = [b[1] - a[1] for a, b in zip(numbers, numbers[1:]) if b[1] < a[1]]
        gaps = [round(b[0] - a[0]) for a, b in zip(numbers, numbers[1:]) if b[0] - a[0] > 1500]
        cells.append({'files': files, 'ratio': round(ratio, 3), 'read': len(numbers), 'last_t': numbers[-1][0] if numbers else None,
                      'back_s': round(-min(back, default=0) / fps, 2), 'longest_gap_ms': max(gaps, default=0)})
    apart = []
    for s in samples:
        numbers = [c['n'] for c in s['cells'] if c and c['n'] is not None]
        if len(numbers) == count and count > 1:
            apart.append((max(numbers) - min(numbers)) / fps)
    return {'cells': cells, 'apart_s': round(max(apart, default=0), 2), 'compared': len(apart)}


def detect_jumps(samples, events, threshold_ms=700, window_ms=1500, max_gap_ms=1000):
    """Compares each pair of neighbouring samples in which the picture was running. The picture should move on by as
    much as the clock did; a difference beyond threshold_ms is a jump. A jump is "explained" when a seek, a source
    or position change, an end of media or a test action happened in the window before it."""
    causes = [e for e in events if _is_cause(e)]
    jumps = []
    for a, b in zip(samples, samples[1:]):
        if not (_running(a) and _running(b)):
            continue
        dt = b['t'] - a['t']
        if dt <= 0 or dt > max_gap_ms:
            continue
        jump = (b['video']['abs'] - a['video']['abs']) - dt
        if abs(jump) <= threshold_ms:
            continue
        # Moving on by less than the clock, without going back, is a stall and is judged by stalls().
        if jump < 0 and b['video']['abs'] - a['video']['abs'] >= -150:
            continue
        why = [c['kind'] for c in causes if a['t'] - window_ms <= c['t'] <= b['t']]
        jumps.append({'t': b['t'], 'seconds': round(jump / 1000, 2), 'direction': 'forward' if jump > 0 else 'back',
                      'from_abs': a['video']['abs'], 'to_abs': b['video']['abs'], 'explained': bool(why),
                      'causes': sorted(set(why)), 'src': b['video']['src'][-70:]})
    return jumps


def stalls(samples, min_ms=400):
    """Stretches in which the picture is meant to run (not paused, not ended) and its position does not move on."""
    out, start, last_abs = [], None, None
    for s in samples:
        if not _running(s):
            if start is not None and s['t'] - start['t'] >= min_ms:
                out.append({'t': start['t'], 'ms': round(s['t'] - start['t'])})
            start = None
            continue
        position = s['video']['abs']
        if start is not None and abs(position - last_abs) < 20 and not s['video']['seeking']:
            last_abs = position
            continue
        if start is not None and s['t'] - start['t'] >= min_ms:
            out.append({'t': start['t'], 'ms': round(s['t'] - start['t'])})
        start, last_abs = s, position
    if start is not None and samples and samples[-1]['t'] - start['t'] >= min_ms:
        out.append({'t': start['t'], 'ms': round(samples[-1]['t'] - start['t'])})
    return out


def settle_time(samples, seek_t, target_ms, tolerance_ms=2500, timeout_ms=15000):
    """Milliseconds after seek_t until the picture is playing within tolerance_ms of where it should be (the target
    plus the time since the seek), or None."""
    for s in samples:
        if s['t'] < seek_t:
            continue
        if s['t'] - seek_t > timeout_ms:
            return None
        v = s.get('video')
        if not v or v['paused'] or v['ended'] or v['seeking'] or v['ready'] < 3 or v.get('abs') is None:
            continue
        if abs(v['abs'] - (target_ms + (s['t'] - seek_t))) <= tolerance_ms:
            return s['t'] - seek_t
    return None


def advanced(samples, t_from, t_to):
    """(media milliseconds, clock milliseconds) between the first and last running sample in the span."""
    span = [s for s in samples if t_from <= s['t'] <= t_to and _running(s)]
    if len(span) < 2:
        return 0, 0
    return span[-1]['video']['abs'] - span[0]['video']['abs'], span[-1]['t'] - span[0]['t']


def _union(intervals):
    merged = []
    for start, end in sorted(intervals):
        if merged and start <= merged[-1][1]:
            merged[-1][1] = max(merged[-1][1], end)
        else:
            merged.append([start, end])
    return merged


def _lost(before, after):
    """Total length of `before` that `after` does not cover, and the largest missing piece."""
    kept = _union(after)
    total, worst = 0, None
    for start, end in _union(before):
        cursor = start
        for k_start, k_end in kept:
            if k_end <= cursor:
                continue
            if k_start >= end:
                break
            if k_start > cursor:
                total += k_start - cursor
                worst = max(worst or 0, k_start - cursor)
            cursor = max(cursor, k_end)
            if cursor >= end:
                break
        if cursor < end:
            total += end - cursor
            worst = max(worst or 0, end - cursor)
    return total, worst


def coverage_lost(timeline, tolerance_ms=3000):
    """The timeline may grow and change, but footage that was listed must stay listed: an open block is replaced by
    the published recording of the same span, never dropped. Returns every snapshot at which a piece longer than
    tolerance_ms of what was listed before is no longer listed."""
    out = []
    for a, b in zip(timeline, timeline[1:]):
        cameras = {s['camera'] for s in a['segments']}
        for camera in cameras:
            before = [(s['start'], s['end']) for s in a['segments'] if s['camera'] == camera]
            after = [(s['start'], s['end']) for s in b['segments'] if s['camera'] == camera]
            total, worst = _lost(before, after)
            if worst is not None and worst > tolerance_ms:
                out.append({'t': b['t'], 'camera': camera, 'lost_ms': round(total), 'largest_piece_ms': round(worst)})
    return out


def frame_jumps(frames, events, fps=15, threshold_ms=700, window_ms=1500):
    """The same judgement on the footage itself: the frame number read back from the picture (see probe.js) stands in
    for the position, so footage that is repeated or skipped is found whatever the file timestamps say."""
    samples = [{'t': f['t'], 'video': {'abs': f['n'] * 1000.0 / fps, 'paused': f['paused'], 'ended': f['ended'],
                                       'seeking': f['seeking'], 'src': f.get('src', '')}} for f in frames if f.get('n') is not None]
    return detect_jumps(samples, events, threshold_ms, window_ms, max_gap_ms=1500)


def content_offset_spread(frames, fps=15):
    """How far the file timestamps drift from the footage: the largest minus the smallest of (timeline position minus
    footage time) over the frames read. The files are stamped to the second, so a little is normal."""
    offsets = [f['abs'] - f['n'] * 1000.0 / fps for f in frames
               if f.get('n') is not None and f.get('abs') is not None and not f['paused'] and not f['ended'] and not f['seeking']]
    return (max(offsets) - min(offsets)) if offsets else None


def messages(events, kinds=('MESSAGE playbackError', 'MESSAGE showError', 'MESSAGE showHint')):
    return [e for e in events if e['kind'] in kinds]


def rejected_plays(events):
    return [e for e in events if e['kind'] == 'play() REJECTED']
