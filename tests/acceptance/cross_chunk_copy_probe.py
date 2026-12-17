#!/usr/bin/env python3
"""Cross-chunk Copy vs Accurate export probe for issue #55. Synthetic fixtures only.

prepare: generate two-chunk fixtures per scenario with the runtime image's ffmpeg.
probe:   drive /api/exports/create against the running container, in both modes,
         record HTTP status, X-Export-Plan-Status, job outcome and output sanity.

Filename stamps have whole-second resolution and the planner trusts them, so a gap
under one second cannot be represented. `stamp` below sets the stamped duration of a
chunk independently of its real media duration.

Since the join change (#72) the planner joins gaps and overlaps between recordings
instead of refusing them. Only a range whose start or end has no recording is refused
(409, X-Export-Plan-Status: gap). Each scenario's `adj` is the number of seconds the
finished export is expected to differ from the saved range because of that joining.
"""
import argparse, datetime, http.client, json, os, re, ssl, subprocess, sys, time
from pathlib import Path
from urllib.parse import urlencode

# Fixtures are 10 fps, so a normal step between video packets is 0.1 s. A larger step
# inside an export means the output has a hole in its timestamps.
JUMP_LIMIT_S = 0.5

def C(start, dur, gop=10, bf=0, audio=False, size=(256, 144), stamp=None):
    return dict(start=start, dur=dur, gop=gop, bf=bf, audio=audio, size=size,
                stamp=dur if stamp is None else stamp)

# expect_* : "ready" | "409:gap" | "409:overlap" | "422:-" | "422:profile" | "422:unsafe-cut" | None (record only)
# control  : True means a mismatch fails the job.
# adj      : seconds added to the saved range to get the expected output length.
SCENARIOS = [
    dict(name="contiguous-trim", control=True, req=(4, 12), copy="ready", accurate="ready",
         chunks=[C(0, 8), C(8, 8)], note="baseline: same profile, no gap, 1 s GOP"),
    dict(name="contiguous-whole", control=True, req=(0, 16), copy="ready", accurate="ready",
         chunks=[C(0, 8), C(8, 8)], note="baseline: whole clips, no trim"),
    dict(name="contiguous-audio", control=True, req=(4, 12), copy="ready", accurate="ready",
         chunks=[C(0, 8, audio=True), C(8, 8, audio=True)], note="baseline with AAC on both chunks"),
    dict(name="contiguous-bframes", control=False, req=(4, 12), copy="ready", accurate="ready",
         chunks=[C(0, 8, bf=2), C(8, 8, bf=2)], note="reordered video; docs say subsection copy wants non-reordered"),
    dict(name="gap-1s", control=False, req=(4, 13), copy="ready", accurate="ready", adj=-1,
         chunks=[C(0, 8), C(9, 8)], note="1 s hole between stamps is joined; the export is 1 s shorter than the range"),
    dict(name="overlap-1s", control=False, req=(4, 12), copy="ready", accurate="ready", adj=1,
         chunks=[C(0, 8), C(7, 8)], note="second chunk stamped 1 s early: a 1 s name overlap is joined without a note"),
    dict(name="sparse-gop", control=False, req=(50, 70), copy="422:unsafe-cut", accurate="ready",
         chunks=[C(0, 60, gop=600), C(60, 60, gop=600)],
         note="60 s GOP: nearest safe cut is 50 s away (>30 s limit); expected copy-only failure"),
    dict(name="profile-resolution", control=False, req=(4, 12), copy="422:profile", accurate="422:profile",
         chunks=[C(0, 8), C(8, 8, size=(320, 180))], note="camera switched resolution between chunks; Accurate refuses it too"),
    dict(name="profile-audio-mismatch", control=False, req=(4, 12), copy="422:profile", accurate="422:profile",
         chunks=[C(0, 8, audio=True), C(8, 8, audio=False)], note="audio on first chunk only; Accurate refuses it too"),
    dict(name="gap-3s", control=False, req=(4, 15), copy="ready", accurate="ready", adj=-3,
         chunks=[C(0, 8), C(11, 8)], note="3 s hole between stamps is joined; the export is 3 s shorter than the range"),
    dict(name="gap-at-start", control=False, req=(9, 15), copy="409:gap", accurate="409:gap",
         chunks=[C(0, 8), C(11, 8)], note="the range starts inside the gap, so its start has no recording"),
    dict(name="gap-at-end", control=False, req=(4, 10), copy="409:gap", accurate="409:gap",
         chunks=[C(0, 8), C(11, 8)], note="the range ends inside the gap, so its end has no recording"),
    dict(name="gap-outside-request", control=False, req=(12, 21), copy="ready", accurate="ready",
         chunks=[C(0, 8), C(9, 8), C(17, 8)],
         note="1 s stamp gap exists (8-9) but the request (12-21) does not touch it"),
    dict(name="stamp-short-1s", control=False, req=(4, 12), copy="ready", accurate="ready", adj=-1,
         chunks=[C(0, 8, stamp=7), C(8, 8)],
         note="media is continuous but chunk A is stamped 1 s short: the planner joins a 1 s gap"),
    dict(name="stamp-long-1s", control=False, req=(4, 13), copy=None, accurate=None, adj=-1,
         chunks=[C(0, 8, stamp=9), C(9, 8)],
         note="stamps tile but chunk A has 1 s less media than stamped; ready-BAD-OUTPUT with a timestamp jump means Copy left a pause at the join"),
]

def cam_id(s): return "id_" + s["name"].replace("-", "_")

def hms(off):
    t = 12 * 3600 + off
    return f"{t // 3600:02d}{t % 3600 // 60:02d}{t % 60:02d}"

def iso(day, off):
    t = 12 * 3600 + off
    return f"{day[:4]}-{day[4:6]}-{day[6:]}T{t // 3600:02d}:{t % 3600 // 60:02d}:{t % 60:02d}Z"

def parse_ts(v):
    # The server reports RFC3339Nano; fromisoformat accepts at most microseconds.
    v = re.sub(r"(\.\d{6})\d+", r"\1", v).replace("Z", "+00:00")
    return datetime.datetime.fromisoformat(v)

def prepare(a):
    state = Path(a.state)
    cams = {}
    for s in SCENARIOS:
        cid = cam_id(s)
        (state / cid / a.day).mkdir(parents=True, exist_ok=True)
        cams[cid] = dict(id=cid, name=s["name"], rtsp_url="rtsp://unused-fixture/stream",
                         record_dir=f"/recordings/{cid}", is_recording=False,
                         retention_days=365, recording_mode="no_recording")
        for c in s["chunks"]:
            w, h = c["size"]
            out = f"/recordings/{cid}/{a.day}/{a.day}_{hms(c['start'])}_E{a.day}_{hms(c['start'] + c['stamp'])}_fixture.mp4"
            cmd = ["docker", "run", "--rm", "--network", "none", "--entrypoint", "/usr/bin/ffmpeg",
                   "--mount", f"type=bind,src={state},dst=/recordings", a.image,
                   "-nostdin", "-v", "error", "-f", "lavfi", "-i", f"testsrc2=size={w}x{h}:rate=10"]
            if c["audio"]:
                cmd += ["-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000"]
            cmd += ["-t", str(c["dur"]), "-c:v", "libx264", "-threads", "1", "-preset", "veryfast",
                    "-g", str(c["gop"]), "-keyint_min", str(c["gop"]), "-sc_threshold", "0",
                    "-bf", str(c["bf"]), "-pix_fmt", "yuv420p"]
            cmd += ["-c:a", "aac"] if c["audio"] else ["-an"]
            cmd += ["-movflags", "+faststart", "-y", out]
            subprocess.run(cmd, check=True, timeout=120)
    (state / "cameras.json").write_text(json.dumps(
        {"cameras": cams, "camera_order": list(cams), "events": []}))

class Client:
    def __init__(self, origin):
        self.host, self.port = origin.split("//", 1)[1].rsplit(":", 1)
        self.origin, self.cookie = origin, None
        self.ctx = ssl.create_default_context()
        self.ctx.check_hostname, self.ctx.verify_mode = False, ssl.CERT_NONE

    def call(self, method, path, body=None, headers=None, limit=64 << 20):
        conn = http.client.HTTPSConnection(self.host, int(self.port), timeout=60, context=self.ctx)
        h = {"Connection": "close", "Origin": self.origin, **(headers or {})}
        if self.cookie: h["Cookie"] = self.cookie
        try:
            conn.request(method, path, body, h)
            r = conn.getresponse()
            data = r.read(limit)
            return r.status, {k.lower(): v for k, v in r.getheaders()}, data, r
        finally:
            conn.close()

    def login(self, user, password):
        st, _, _, _ = self.call("GET", "/auth/login")
        assert st == 200, f"login page {st}"
        st, hd, _, r = self.call("POST", "/auth/login", urlencode({"username": user, "password": password}),
                                 {"Content-Type": "application/x-www-form-urlencoded"})
        assert st == 303, f"login failed {st}"
        self.cookie = r.msg.get_all("Set-Cookie")[0].split(";", 1)[0]

    def post_json(self, path, obj):
        return self.call("POST", path, json.dumps(obj), {"Content-Type": "application/json"})[:3]

def sh(args):
    r = subprocess.run(args, capture_output=True, timeout=60)
    return r.returncode, r.stdout.decode(), r.stderr.decode()[-300:]

def max_video_pts_step(path):
    # Largest step between consecutive video packet timestamps, in seconds. None if unreadable.
    rc, out, _ = sh(["ffprobe", "-v", "error", "-select_streams", "v:0",
                     "-show_entries", "packet=pts_time", "-of", "csv=p=0", str(path)])
    if rc != 0:
        return None
    pts = []
    for line in out.splitlines():
        try:
            pts.append(float(line.strip().rstrip(",")))
        except ValueError:
            pass
    pts.sort()
    if len(pts) < 2:
        return None
    return max(b - a for a, b in zip(pts, pts[1:]))

def finish_job(cl, s, mode, rec, view, evidence):
    rec["saved_start"], rec["saved_end"] = view.get("saved_start"), view.get("saved_end")
    deadline = time.monotonic() + 120
    while view.get("state") in ("queued", "preparing") and time.monotonic() < deadline:
        time.sleep(0.3)
        st, _, b = cl.call("GET", "/api/exports/status?id=" + view["id"])[:3]
        view = json.loads(b)
    rec["job"] = {k: v for k, v in view.items() if k not in ("download_url",)}
    if view.get("state") != "ready":
        rec["outcome"] = "job-" + str(view.get("state")) + (":" + view["reason"] if view.get("reason") else "")
        return rec
    st, _, data = cl.call("GET", view["download_url"])[:3]
    out = Path(evidence) / f"{s['name']}.{mode}.mp4"
    out.write_bytes(data)
    rc_d, _, err = sh(["ffmpeg", "-nostdin", "-v", "error", "-i", str(out), "-f", "null", "-"])
    rc_p, js, _ = sh(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "json", str(out)])
    dur = float(json.loads(js)["format"]["duration"]) if rc_p == 0 else None
    step = max_video_pts_step(out)
    # Compare against the range the server says it will save. Copy may widen the
    # request to safe cuts, so the requested length is only the fallback. A joined gap
    # or overlap changes the expected length by the scenario's `adj`.
    span = s["req"][1] - s["req"][0]
    try:
        if rec.get("saved_start") and rec.get("saved_end"):
            span = (parse_ts(rec["saved_end"]) - parse_ts(rec["saved_start"])).total_seconds()
    except ValueError:
        pass
    span += s.get("adj", 0)
    delta = None if dur is None else round(dur - span, 3)
    rec.update(download_status=st, bytes=len(data), duration=dur, span=span, delta=delta,
               max_pts_step=None if step is None else round(step, 3),
               decode_ok=rc_d == 0, decode_err=err)
    short = dur is not None and dur < span - 0.6
    long_ = mode == "accurate" and dur is not None and dur > span + 0.6
    jump = step is not None and step > JUMP_LIMIT_S
    bad = rc_d != 0 or dur is None or short or long_ or jump
    rec["outcome"] = "ready-BAD-OUTPUT" if bad else "ready"
    if jump:
        rec["bad_reason"] = f"timestamp jump: largest video packet step {step:.3f} s"
    return rec

def run_one(cl, s, mode, day, evidence):
    req = dict(camera_id=cam_id(s), start_time=iso(day, s["req"][0]), end_time=iso(day, s["req"][1]), mode=mode)
    # One attempt. A 429 here means the job table is full of ready or running jobs, which the
    # clear below prevents, or that finished jobs are no longer evicted (the #55 bug).
    st, hd, body = cl.post_json("/api/exports/create", req)
    rec = dict(scenario=s["name"], mode=mode, http_status=st,
               plan_status=hd.get("x-export-plan-status"), message=body.decode("utf-8", "replace")[:300].strip())
    if st == 429:
        rec["outcome"] = "harness-429"
        return rec
    if st != 202:
        rec["outcome"] = f"{st}:{rec['plan_status'] or '-'}"
        return rec
    view = json.loads(body)
    try:
        return finish_job(cl, s, mode, rec, view, evidence)
    finally:
        # Ready jobs are never evicted, so clear after each run to start the next with an empty table.
        cl.post_json("/api/exports/clear", {})

def probe(a):
    cl = Client(a.origin)
    cl.login(a.user, os.environ["SIMPLENVR_PROBE_PASSWORD"])
    Path(a.evidence).mkdir(parents=True, exist_ok=True)
    rows, failed_controls, repro = [], [], []
    for s in SCENARIOS:
        pair = {}
        for mode in ("copy", "accurate"):
            r = run_one(cl, s, mode, a.day, a.evidence)
            exp = s[mode]
            r["expected"] = exp
            r["matches"] = None if exp is None else r["outcome"] == exp
            pair[mode] = r
            rows.append(r)
            if r["outcome"] == "harness-429":
                failed_controls.append(f"{s['name']}/{mode}: job table full on a single create; result not trustworthy")
            elif s["control"] and r["matches"] is False:
                failed_controls.append(f"{s['name']}/{mode}: got {r['outcome']}, want {exp}")
        if pair["copy"]["outcome"] != "ready" and pair["accurate"]["outcome"] == "ready":
            repro.append(s["name"])
    md = ["| scenario | mode | outcome | plan-status | duration delta (s) | max video pts step (s) | expected | match | note |",
          "|---|---|---|---|---|---|---|---|---|"]
    notes = {s["name"]: s["note"] for s in SCENARIOS}
    for r in rows:
        m = {True: "yes", False: "NO", None: "n/a"}[r["matches"]]
        d = f"{r['delta']:+.2f}" if r.get("delta") is not None else ""
        p = f"{r['max_pts_step']:.2f}" if r.get("max_pts_step") is not None else ""
        md.append(f"| {r['scenario']} | {r['mode']} | `{r['outcome']}` | {r['plan_status'] or ''} | {d} | {p} | "
                  f"{r['expected'] or ''} | {m} | {notes[r['scenario']]} |")
    md += ["", "Copy-only failures (issue signature: Copy fails, Accurate succeeds): " + (", ".join(repro) or "none")]
    md += ["Control or harness failures: " + ("; ".join(failed_controls) or "none")]
    (Path(a.evidence) / "report.json").write_text(json.dumps(
        dict(rows=rows, copy_only_failures=repro, failed_controls=failed_controls), indent=2))
    (Path(a.evidence) / "summary.md").write_text("\n".join(md) + "\n")
    print("\n".join(md))
    if failed_controls or (a.fail_on_repro and repro):
        sys.exit(1)

def main():
    p = argparse.ArgumentParser(description=__doc__)
    sub = p.add_subparsers(dest="cmd", required=True)
    q = sub.add_parser("prepare"); q.add_argument("--image", required=True)
    q.add_argument("--state", required=True); q.add_argument("--day", required=True)
    q = sub.add_parser("probe"); q.add_argument("--origin", required=True); q.add_argument("--user", required=True)
    q.add_argument("--day", required=True); q.add_argument("--evidence", required=True)
    q.add_argument("--fail-on-repro", action="store_true")
    a = p.parse_args()
    {"prepare": prepare, "probe": probe}[a.cmd](a)

if __name__ == "__main__":
    main()
