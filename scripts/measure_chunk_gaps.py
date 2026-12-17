#!/usr/bin/env python3
"""Measure the gap between consecutive chunks recorded the way recordSegment does.

Runs the same FFmpeg arguments as cmd/simplenvr/recorder.go recordSegment, back to back,
plus a validation ffprobe between chunks. Two differences, for measurement only:
-use_wallclock_as_timestamps 1 and -copyts with the nut muxer, so packet timestamps are
wall-clock arrival times and can be compared between files.
"""
import json, math, os, statistics, subprocess, sys, time

URL = os.environ.get("RTSP_URL", "rtsp://127.0.0.1:8554/cam")
CHUNK = int(os.environ.get("CHUNK_SECONDS", "10"))
COUNT = int(os.environ.get("CHUNK_COUNT", "6"))
GOP = os.environ.get("GOP_SECONDS", "unknown")
OUT = os.environ.get("OUT_DIR", "measure-out")
os.makedirs(OUT, exist_ok=True)


def packet_times(path):
    r = subprocess.run(["ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries",
                        "packet=pts_time", "-of", "json", path], capture_output=True, text=True, check=True)
    return sorted(float(p["pts_time"]) for p in json.loads(r.stdout).get("packets", []) if "pts_time" in p)


def record(i):
    path = f"{OUT}/chunk_{i:02d}.nut"
    t0 = time.time()
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostats", "-rtsp_transport", "tcp",
           "-use_wallclock_as_timestamps", "1", "-fflags", "+genpts+igndts+ignidx+discardcorrupt",
           "-i", URL, "-t", str(CHUNK), "-c", "copy", "-copyts", "-f", "nut", "-y", path]
    run = subprocess.run(cmd, capture_output=True, text=True)
    t1 = time.time()
    subprocess.run(["ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries",
                    "stream=codec_name", "-of", "default=noprint_wrappers=1:nokey=1", path],
                   capture_output=True, text=True)
    t2 = time.time()
    if run.returncode != 0:
        print(f"chunk {i}: ffmpeg exit {run.returncode}: {run.stderr[-300:]}", file=sys.stderr)
    return {"i": i, "path": path, "launch": t0, "exit": t1, "validated": t2}


def stats(values):
    if not values:
        return "n/a"
    return f"{min(values):.3f} / {statistics.median(values):.3f} / {max(values):.3f}"


def main():
    chunks = [record(i) for i in range(COUNT)]
    for c in chunks:
        pts = packet_times(c["path"])
        c["packets"] = len(pts)
        if len(pts) < 2:
            c["first"] = c["last_end"] = None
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
        if prev.get("last_end") is not None and cur.get("first") is not None and cur.get("epoch"):
            row["media_gap_s"] = cur["first"] - prev["last_end"]
            row["connect_to_first_frame_s"] = cur["first"] - cur["launch"]
        rows.append(row)

    def col(name):
        return [r[name] for r in rows if name in r]

    lines = [f"### Keyframe interval {GOP} s, chunk {CHUNK} s, {COUNT} chunks", "",
             "min / median / max, seconds. Negative gap means overlap.", "",
             "| Measure | min / median / max |", "|---|---|",
             f"| Media gap (arrival of last frame to first frame of next chunk) | {stats(col('media_gap_s'))} |",
             f"| Process gap (FFmpeg exit to next launch, includes validation) | {stats(col('process_gap_s'))} |",
             f"| Launch to first frame (connect plus keyframe wait) | {stats(col('connect_to_first_frame_s'))} |",
             f"| Stamped-name gap (assumes start floored and end ceiled to the second) | {stats(col('name_gap_s'))} |",
             "", "| Boundary | Media gap | Name gap |", "|---|---|---|"]
    for r in rows:
        mg = f"{r['media_gap_s']:.3f}" if "media_gap_s" in r else "n/a"
        lines.append(f"| {r['boundary']} | {mg} | {r['name_gap_s']} |")
    with open(f"{OUT}/report_gop{GOP}.md", "w") as f:
        f.write("\n".join(lines) + "\n\n")
    with open(f"{OUT}/report_gop{GOP}.json", "w") as f:
        json.dump({"gop": GOP, "chunk": CHUNK, "rows": rows}, f, indent=1)
    print("\n".join(lines))


main()
