#!/usr/bin/env python3
"""Measure the gap between consecutive chunks recorded the way recordSegment does.

Runs the same FFmpeg input arguments as cmd/simplenvr/recorder.go recordSegment, back to back.
Measurement-only differences: -use_wallclock_as_timestamps 1 and -copyts so packet timestamps are
wall-clock arrival times, and the framecrc muxer, which writes one text line per packet and has no
timestamp range limits. The duration limit is an input option (-t before -i), because an output -t
with -copyts compares against epoch timestamps and stops the recording at the first packet.
The real recorder also validates and renames each file between chunks; that time is not included
in the process gap here.
"""
import math, os, re, statistics, subprocess, sys, time

URL = os.environ.get("RTSP_URL", "rtsp://127.0.0.1:8554/cam")
CHUNK = int(os.environ.get("CHUNK_SECONDS", "10"))
COUNT = int(os.environ.get("CHUNK_COUNT", "6"))
GOP = os.environ.get("GOP_SECONDS", "unknown")
OUT = os.environ.get("OUT_DIR", "measure-out")
os.makedirs(OUT, exist_ok=True)


def record(i):
    path = f"{OUT}/chunk_{i:02d}.crc"
    t0 = time.time()
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostats", "-rtsp_transport", "tcp",
           "-use_wallclock_as_timestamps", "1", "-fflags", "+genpts+igndts+ignidx+discardcorrupt",
           "-t", str(CHUNK), "-i", URL, "-map", "0:v:0", "-c", "copy", "-copyts", "-f", "framecrc", "-y", path]
    run = subprocess.run(cmd, capture_output=True, text=True)
    t1 = time.time()
    if run.returncode != 0:
        print(f"chunk {i}: ffmpeg exit {run.returncode}\n{run.stderr[-1000:]}", file=sys.stderr)
    return {"i": i, "path": path, "launch": t0, "exit": t1, "rc": run.returncode,
            "stderr": run.stderr.strip()[-300:], "cmd": " ".join(cmd)}


def file_head(path, n=8):
    if not os.path.exists(path):
        return ["(file missing)"]
    with open(path, errors="replace") as f:
        return [next_line.rstrip() for _, next_line in zip(range(n), f)] or ["(file empty)"]


def packet_times(path):
    if not os.path.exists(path):
        return []
    tb = 1e-6
    pts = []
    with open(path, errors="replace") as f:
        for line in f:
            line = line.strip()
            m = re.match(r"#tb\s+\d+:\s*(\d+)/(\d+)", line)
            if m:
                tb = int(m.group(1)) / int(m.group(2))
                continue
            if not line or line.startswith("#"):
                continue
            parts = [p.strip() for p in line.split(",")]
            if len(parts) >= 3 and parts[0] == "0":
                try:
                    pts.append(int(parts[2]) * tb)
                except ValueError:
                    pass
    return sorted(pts)


def stats(values):
    if not values:
        return "n/a"
    return f"{min(values):.3f} / {statistics.median(values):.3f} / {max(values):.3f}"


def main():
    chunks = [record(i) for i in range(COUNT)]
    for c in chunks:
        pts = packet_times(c["path"])
        c["packets"] = len(pts)
        c["first"] = c["last_end"] = None
        if len(pts) < 2:
            print(f"chunk {c['i']}: only {len(pts)} packets", file=sys.stderr)
            continue
        deltas = [b - a for a, b in zip(pts, pts[1:]) if b > a]
        period = statistics.median(deltas) if deltas else 0.0
        c["first"] = pts[0]
        c["last_end"] = pts[-1] + period
        c["epoch"] = pts[0] > 1e9

    rows = []
    for prev, cur in zip(chunks, chunks[1:]):
        row = {"boundary": f"{prev['i']}->{cur['i']}",
               "process_gap_s": cur["launch"] - prev["exit"],
               "name_gap_s": math.floor(cur["launch"]) - math.ceil(prev["exit"])}
        if prev["last_end"] is not None and cur["first"] is not None and cur.get("epoch"):
            row["media_gap_s"] = cur["first"] - prev["last_end"]
            row["connect_to_first_frame_s"] = cur["first"] - cur["launch"]
        rows.append(row)

    def col(name):
        return [r[name] for r in rows if name in r]

    lines = [f"### Keyframe interval {GOP} s, chunk {CHUNK} s, {COUNT} chunks", "",
             "min / median / max, seconds. Negative gap means overlap. Packets per chunk: "
             + ", ".join(str(c["packets"]) for c in chunks), "",
             "| Measure | min / median / max |", "|---|---|",
             f"| Media gap (last frame of one chunk to first frame of the next) | {stats(col('media_gap_s'))} |",
             f"| Process gap (FFmpeg exit to next launch, excludes the recorder's validation and rename) | {stats(col('process_gap_s'))} |",
             f"| Launch to first frame (connect plus keyframe wait) | {stats(col('connect_to_first_frame_s'))} |",
             f"| Stamped-name gap (assumes start floored and end ceiled to the second) | {stats(col('name_gap_s'))} |",
             "", "| Boundary | Media gap | Name gap |", "|---|---|---|"]
    for r in rows:
        mg = f"{r['media_gap_s']:.3f}" if "media_gap_s" in r else "n/a"
        lines.append(f"| {r['boundary']} | {mg} | {r['name_gap_s']} |")

    if any(c["packets"] < 2 for c in chunks):
        c = chunks[0]
        size = os.path.getsize(c["path"]) if os.path.exists(c["path"]) else -1
        lines += ["", "<details><summary>Diagnostics for chunk 0</summary>", "",
                  f"- Command: `{c['cmd']}`",
                  f"- Exit code: {c['rc']}, ran {c['exit'] - c['launch']:.2f} s, output file {size} bytes",
                  f"- FFmpeg stderr tail: `{c['stderr'] or '(none)'}`", "", "File head:", "", "```"]
        lines += file_head(c["path"])
        lines += ["```", "", "</details>"]
    report = "\n".join(lines) + "\n\n"
    with open(f"{OUT}/report_gop{GOP}.md", "w") as f:
        f.write(report)
    print(report)


main()
