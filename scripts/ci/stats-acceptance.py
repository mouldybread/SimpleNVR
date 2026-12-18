#!/usr/bin/env python3
'''Acceptance run for the statistics sampler (docs/specs/instrumentation.md, ST5).

Starts the app image twice against the same synthetic RTSP camera (a continuous recording camera), once with
statistics off and once with SIMPLENVR_STATS=1 and a 10 second interval, and checks that:
  - recording works in both runs and the recorded rate with statistics on matches the rate with them off,
  - the raw file grows while statistics are on and carries the fields that must always be present,
  - a raw file left from yesterday is turned into a daily summary and a history row at start-up, then deleted,
  - the app container never restarted and the log has no panic.
It also reports the container CPU with and without statistics. That figure is noisy, so it only has a coarse
limit here; the precise overhead comes from TestResStatSamplerOverhead.

Needs Docker, sudo, and an RTSP stream (the workflow starts mediamtx and ffmpeg). The camera address is chosen by
trying, from a throwaway container, host.docker.internal and then the Docker bridge gateway; STATS_RTSP_URL
overrides that. The camera's record folder is created here, as the Add camera handler does, because the recorder
starts FFmpeg inside it. The recorder starts a new file about every 10 minutes, so a short run does not finish
a file; recording is checked by the bytes written for the camera, not by published files.
'''
import csv
import datetime
import json
import os
import secrets
import subprocess
import sys
import tempfile
import time
from pathlib import Path

IMAGE = os.environ.get('STATS_IMAGE', 'simplenvr-stats')
WINDOW = int(os.environ.get('STATS_WINDOW_SECONDS', '120'))
REPORT = Path(os.environ.get('STATS_REPORT', 'stats-acceptance-report.md'))
INTERVAL = '10s'
CAM_ID = 'id_synthetic'
USER = 'acceptance'
CPU_LIMIT_CORES = 0.05
RATE_TOLERANCE = 0.30
CFG = {'url': None}

# Fields that every row must have on any Linux container. Pressure and cgroup disk figures are left out because
# a runner kernel may not provide them; they are listed in the report when present.
REQUIRED = ['interval_s', 'io_wchar', 'io_rchar', 'io_syscw', 'net_rx_bytes', 'net_tx_bytes', 'go_heap_inuse',
            'go_goroutines', 'fds_open', 'fds_limit', 'fs_used_pct', 'fs_free_bytes']
OPTIONAL = ['cg_cpu_usec', 'cg_mem_anon', 'cg_io_wbytes', 'psi_io_some_avg60', 'io_write_bytes']

failures = []


def check(ok, text):
    print(('PASS ' if ok else 'FAIL ') + text, flush=True)
    if not ok:
        failures.append(text)
    return ok


def sh(*cmd, **kw):
    return subprocess.run(cmd, check=True, **kw)


def sudo_cat(path):
    r = subprocess.run(['sudo', 'cat', str(path)], capture_output=True, text=True)
    return r.stdout if r.returncode == 0 else None


def recorded_bytes(folder):
    r = subprocess.run(['sudo', 'find', str(folder), '-type', 'f', '-printf', '%s\\n'], capture_output=True, text=True)
    return sum(int(x) for x in r.stdout.split()) if r.returncode == 0 else 0


def cpu_usec(name):
    out = sh('docker', 'exec', name, 'cat', '/sys/fs/cgroup/cpu.stat', capture_output=True, text=True).stdout
    for line in out.splitlines():
        key, _, value = line.partition(' ')
        if key == 'usage_usec':
            return int(value)
    raise RuntimeError('no usage_usec in cpu.stat')


def raw_rows(state, day):
    text = sudo_cat(state / '.stats' / 'raw' / (day + '.csv'))
    if text is None:
        return None
    rows = []
    for row in csv.DictReader(text.splitlines()):
        if None in row.values() or None in row:
            continue
        rows.append(row)
    return rows


def probe_camera(url):
    cmd = ['docker', 'run', '--rm', '--add-host', 'host.docker.internal:host-gateway', '--entrypoint', '/usr/bin/ffmpeg',
           IMAGE, '-nostdin', '-hide_banner', '-loglevel', 'error', '-rtsp_transport', 'tcp', '-i', url,
           '-t', '3', '-map', '0:v:0', '-c', 'copy', '-f', 'null', '-']
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=90)
    except subprocess.TimeoutExpired:
        return False, 'timed out'
    return r.returncode == 0, (r.stdout + r.stderr).strip()[-600:]


def pick_camera_url():
    explicit = os.environ.get('STATS_RTSP_URL')
    candidates = [explicit] if explicit else ['rtsp://host.docker.internal:8554/cam']
    if not explicit:
        gateway = subprocess.run(['docker', 'network', 'inspect', 'bridge', '-f', '{{(index .IPAM.Config 0).Gateway}}'],
                                 capture_output=True, text=True).stdout.strip()
        if gateway:
            candidates.append('rtsp://%s:8554/cam' % gateway)
    for url in candidates:
        ok, output = probe_camera(url)
        print('camera probe %s: %s %s' % (url, 'ok' if ok else 'FAILED', output), flush=True)
        if ok:
            return url
    subprocess.run(['ss', '-ltn'])
    check(False, 'the camera is not reachable from a container at any of: %s' % ', '.join(candidates))
    return candidates[0]


def make_state(work, stats, yesterday, today_start):
    state = work / 'state'
    state.mkdir()
    # The recorder runs FFmpeg with this folder as its working directory, so it must exist. The Add camera
    # handler creates it; a hand-written cameras.json does not.
    (state / CAM_ID).mkdir()
    cameras = {CAM_ID: {'id': CAM_ID, 'name': 'Synthetic', 'rtsp_url': CFG['url'], 'record_dir': '/recordings/' + CAM_ID,
                        'is_recording': True, 'retention_days': 7, 'recording_mode': 'continuous'}}
    (state / 'cameras.json').write_text(json.dumps({'cameras': cameras, 'camera_order': [CAM_ID], 'events': []}))
    if stats:
        raw = state / '.stats' / 'raw'
        raw.mkdir(parents=True)
        base = datetime.datetime.strptime(yesterday, '%Y%m%d').replace(tzinfo=datetime.timezone.utc)
        lines = ['time,interval_s,io_wchar,io_rchar,net_rx_bytes,pub_count,pub_bytes,restarts_by_camera']
        for i in range(5):
            at = base + datetime.timedelta(hours=23, minutes=55 + i)
            lines.append('%s,60,%d,10,%d,0,0,' % (at.strftime('%Y-%m-%dT%H:%M:%SZ'), 30000000 + i, 30000000 + i))
        (raw / (yesterday + '.csv')).write_text('\n'.join(lines) + '\n')
    password = secrets.token_urlsafe(32)
    sh('docker', 'run', '--rm', '-i', '--mount', 'type=bind,src=%s,dst=/recordings' % state,
       IMAGE, 'auth', 'set-password', USER, input=password + '\n', text=True)
    sh('sudo', 'chown', '-R', '0:0', str(state))
    sh('sudo', 'chmod', '700', str(state))
    return state


def start_app(name, state, stats):
    env = ['--env', 'SIMPLENVR_STATS=1', '--env', 'SIMPLENVR_STATS_INTERVAL=' + INTERVAL] if stats else []
    sh('docker', 'run', '-d', '--name', name, '--read-only', '--cap-drop', 'ALL', '--cap-add', 'NET_BIND_SERVICE',
       '--security-opt', 'no-new-privileges', '--tmpfs', '/certs:rw,nosuid,nodev,noexec',
       '--tmpfs', '/tmp:rw,nosuid,nodev,noexec,size=64m', '--add-host', 'host.docker.internal:host-gateway',
       *env, '--mount', 'type=bind,src=%s,dst=/recordings' % state, IMAGE, stdout=subprocess.DEVNULL)
    for _ in range(60):
        probe = subprocess.run(['docker', 'exec', name, 'wget', '--no-check-certificate', '-q', '-O', '/dev/null',
                                'https://127.0.0.1/auth/login'], capture_output=True)
        if probe.returncode == 0:
            return
        time.sleep(0.5)
    raise RuntimeError('The app did not start')


def diagnose(name, label):
    # Runs the recorder's own FFmpeg command shape inside the container to show the real FFmpeg error, which the
    # app hides from its log.
    script = ('cd /recordings/%s && ffmpeg -nostdin -hide_banner -loglevel error -rtsp_transport tcp -i %s '
              '-map 0:v:0 -c copy -t 4 -f segment -segment_time 600 -segment_format mp4 diag_%%03d.mp4 2>&1; '
              'echo ffmpeg_exit=$?; ls -la /recordings/%s; cat /etc/hosts') % (CAM_ID, CFG['url'], CAM_ID)
    try:
        r = subprocess.run(['docker', 'exec', name, 'sh', '-c', script], capture_output=True, text=True, timeout=60)
        sys.stderr.write('--- %s diagnostic ---\n%s\n' % (label, (r.stdout + r.stderr)[-2500:]))
    except Exception as exc:
        sys.stderr.write('--- %s diagnostic failed: %s ---\n' % (label, exc))


def snapshot(name, state, day, stats):
    rows = raw_rows(state, day) if stats else None
    return {'t': time.time(), 'cpu': cpu_usec(name), 'bytes': recorded_bytes(state / CAM_ID),
            'rows': len(rows) if rows is not None else 0}


def run_phase(label, stats, today, yesterday):
    work = Path(tempfile.mkdtemp(prefix='simplenvr-stats.'))
    work.chmod(0o755)
    name = 'simplenvr-stats-%s-%d' % (label, os.getpid())
    result = {'label': label, 'stats': stats, 'rate': 0.0, 'cores': 0.0, 'recorded': 0}
    try:
        state = make_state(work, stats, yesterday, today)
        start_app(name, state, stats)
        time.sleep(25)
        first = snapshot(name, state, today, stats)
        time.sleep(WINDOW)
        last = snapshot(name, state, today, stats)
        seconds = last['t'] - first['t']
        result['rate'] = (last['bytes'] - first['bytes']) / seconds
        result['cores'] = (last['cpu'] - first['cpu']) / 1e6 / seconds
        result['recorded'] = last['bytes'] - first['bytes']
        if not check(result['recorded'] > 1_000_000, '%s: recording wrote %d bytes in %d s' % (label, result['recorded'], int(seconds))):
            diagnose(name, label)
        ps = subprocess.run(['docker', 'exec', name, 'ps'], capture_output=True, text=True).stdout
        check('ffmpeg' in ps, '%s: an ffmpeg recorder is running' % label)
        info = sh('docker', 'inspect', '-f', '{{.RestartCount}} {{.State.Running}}', name, capture_output=True, text=True).stdout.split()
        check(info == ['0', 'true'], '%s: the container never restarted (%s)' % (label, ' '.join(info)))
        logs = sh('docker', 'logs', name, capture_output=True, text=True)
        text = logs.stdout + logs.stderr
        check('panic' not in text.lower(), '%s: no panic in the log' % label)
        if stats:
            check_stats(state, today, yesterday, first, last, text, result)
        else:
            check(subprocess.run(['sudo', 'test', '!', '-e', str(state / '.stats')]).returncode == 0,
                  'off: no statistics folder was created')
    finally:
        log = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        sys.stderr.write('--- %s log (tail) ---\n%s\n' % (label, (log.stdout + log.stderr)[-2500:]))
        subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
        subprocess.run(['sudo', 'rm', '-rf', '--', str(work)])
    return result


def check_stats(state, today, yesterday, first, last, log_text, result):
    check(last['rows'] >= first['rows'] + 5, 'on: the raw file grew from %d to %d rows in the window' % (first['rows'], last['rows']))
    rows = raw_rows(state, today) or []
    row = rows[-1] if rows else {}
    missing = [c for c in REQUIRED if row.get(c, '') == '']
    check(bool(rows) and not missing, 'on: every required field is present in the newest row (missing: %s)' % (', '.join(missing) or 'none'))
    result['optional_present'] = [c for c in OPTIONAL if row.get(c, '') != '']
    rx = sum(float(r['net_rx_bytes']) for r in rows if r.get('net_rx_bytes'))
    wrote = sum(float(r['io_wchar']) for r in rows if r.get('io_wchar'))
    check(rx > 100_000 and wrote > 100_000, 'on: bytes received (%d) and bytes written (%d) were counted' % (rx, wrote))
    result['rx'], result['wchar'] = rx, wrote
    daily = sudo_cat(state / '.stats' / 'daily' / (yesterday + '.json'))
    status = json.loads(daily).get('status') if daily else None
    check(status in ('ok', 'warn'), 'on: the day left from yesterday became daily/%s.json with status %s' % (yesterday, status))
    history = sudo_cat(state / '.stats' / 'history.csv') or ''
    iso = '%s-%s-%s' % (yesterday[:4], yesterday[4:6], yesterday[6:])
    dates = [line.split(',')[0] for line in history.splitlines()[1:]]
    check(iso in dates or yesterday in dates, 'on: history.csv has a row for yesterday (rows: %s)' % ', '.join(dates))
    check(sudo_cat(state / '.stats' / 'raw' / (yesterday + '.csv')) is None, "on: yesterday's raw file was deleted once summarised")
    check(sudo_cat(state / '.stats' / 'state.json') is not None, 'on: state.json exists')
    check('Statistics not started' not in log_text, 'on: the sampler started')
    result['warnings'] = [line for line in log_text.splitlines() if 'statistics:' in line]


def wait_past_midnight():
    now = datetime.datetime.now(datetime.timezone.utc)
    midnight = (now + datetime.timedelta(days=1)).replace(hour=0, minute=0, second=0, microsecond=0)
    if (midnight - now).total_seconds() < 600:
        time.sleep((midnight - now).total_seconds() + 5)


def main():
    wait_past_midnight()
    CFG['url'] = pick_camera_url()
    now = datetime.datetime.now(datetime.timezone.utc)
    today = now.strftime('%Y%m%d')
    yesterday = (now - datetime.timedelta(days=1)).strftime('%Y%m%d')
    off = run_phase('off', False, today, yesterday)
    on = run_phase('on', True, today, yesterday)
    ratio = on['rate'] / off['rate'] if off.get('rate') else 0
    check(abs(ratio - 1) <= RATE_TOLERANCE, 'recorded rate with statistics on is %.0f%% of the rate with them off' % (ratio * 100))
    extra = on['cores'] - off['cores']
    check(extra < CPU_LIMIT_CORES, 'container CPU with statistics on is %.4f cores more than with them off (coarse limit %.2f)' % (extra, CPU_LIMIT_CORES))
    lines = ['## Statistics acceptance run', '', 'Camera address used: %s' % CFG['url'], '',
             '| | Statistics off | Statistics on (%s) |' % INTERVAL, '| --- | --- | --- |',
             '| Recorded in the window | %d bytes | %d bytes |' % (off['recorded'], on['recorded']),
             '| Recorded rate | %.0f bytes/s | %.0f bytes/s |' % (off['rate'], on['rate']),
             '| Container CPU | %.4f cores | %.4f cores |' % (off['cores'], on['cores']), '',
             'Optional fields present in the newest row: %s.' % (', '.join(on.get('optional_present', [])) or 'none'),
             'Bytes received counted by the sampler: %d. Bytes written counted: %d.' % (on.get('rx', 0), on.get('wchar', 0)),
             'Sampler warnings in the log: %s.' % (len(on.get('warnings', [])) or 'none')]
    if on.get('warnings'):
        lines += [''] + ['- ' + w for w in on['warnings'][:10]]
    lines += ['', '%d checks failed.' % len(failures) if failures else 'All checks passed.']
    REPORT.write_text('\n'.join(lines) + '\n')
    print('\n'.join(lines))
    sys.exit(1 if failures else 0)


if __name__ == '__main__':
    main()
