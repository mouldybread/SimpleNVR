"""Real runtime-container acceptance for the filesystem ceiling and pruning (issue #14, CP6).

Real HTTPS server in the runtime image, a real ext4 loopback volume and headless Chrome.
Only the camera capture input is a file fixture. Not covered: live RTSP, ZFS or any
snapshotting filesystem, the 5-minute tick, age cleanup on that tick.
"""
import argparse
import asyncio
import json
import os
import re
import subprocess
import time
from pathlib import Path
from urllib.parse import urlsplit

from playwright.async_api import async_playwright

CAMERAS = ("id_a", "id_b")
NAMES = {"id_a": "Alpha", "id_b": "Bravo"}
DAYS = ("20200101", "20200102", "20200103", "20200104", "20200105")
FLOOR, LEFTOVER = "20991231", "20190101"
PROTECTED = {
    "id_a": [FLOOR + "/floor.mp4", LEFTOVER + "/leftover.tmp", "temp/retained-evidence/event.mp4", "temp/retained-evidence/recovery.json", "buffer/retained-unreported.mp4", "buffer/retained-big.mp4", "loose.mp4"],
    "id_b": [FLOOR + "/floor.mp4", LEFTOVER + "/leftover.tmp", "loose.mp4"],
}


def sudo(*command, check=True):
    return subprocess.run(["sudo", "-n", *command], check=check, capture_output=True, timeout=120)


def exists(path):
    return sudo("test", "-e", str(path), check=False).returncode == 0


def digest(path):
    return sudo("sha256sum", str(path)).stdout.split()[0].decode()


def read_json(path):
    return json.loads(sudo("cat", str(path)).stdout)


def container_log(container):
    result = subprocess.run(["docker", "logs", container], capture_output=True, text=True, timeout=60)
    return result.stdout + result.stderr


def ffmpeg_pids(container):
    result = subprocess.run(["docker", "exec", container, "pidof", "ffmpeg"], capture_output=True, text=True, timeout=10)
    return result.stdout.split() if result.returncode == 0 else []


def seeded_events():
    events = {(NAMES[camera], "2020-01-0" + day[-1]) for camera in CAMERAS for day in DAYS}
    events.add(("Live", "2020-01-01"))
    return events


class Volume:
    def __init__(self, state):
        self.state = Path(state)

    def day(self, camera, day):
        return self.state / camera / day

    def days_present(self, days, cameras=CAMERAS):
        return all(exists(self.day(camera, day)) for camera in cameras for day in days)

    def days_absent(self, days, cameras=CAMERAS):
        return not any(exists(self.day(camera, day)) for camera in cameras for day in days)

    def digests(self):
        return {camera + "/" + rel: digest(self.state / camera / rel) for camera, items in PROTECTED.items() for rel in items}

    def config(self):
        return read_json(self.state / "cameras.json")

    def events(self):
        return sorted(set((event["camera_name"], event["start_time"][:10]) for event in self.config()["events"]))

    def hold(self, day):
        # Hard links on the same volume stand in for a snapshot: deleting the names frees no space.
        holds = self.state / ".holds"
        sudo("mkdir", "-p", str(holds))
        for camera in CAMERAS:
            listing = sudo("find", str(self.day(camera, day)), "-type", "f").stdout.decode().split("\n")
            for source in filter(None, listing):
                sudo("ln", source, str(holds / (camera + "-" + Path(source).name)))

    def release(self):
        sudo("rm", "-rf", str(self.state / ".holds"))


async def wait_for(condition, what, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if await asyncio.to_thread(condition):
            return
        await asyncio.sleep(0.25)
    raise AssertionError("timed out waiting for " + what)


async def stays(condition, what, seconds=3):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        assert await asyncio.to_thread(condition), what + " changed"
        await asyncio.sleep(0.25)


async def get_ceiling(request, origin):
    response = await request.get(origin + "/api/storage/ceiling")
    assert response.status == 200, (response.status, (await response.text())[:300])
    return await response.json()


async def post_ceiling(request, origin, value):
    response = await request.post(origin + "/api/storage/ceiling", data={"max_filesystem_used_percent": value})
    assert response.status == 200, (response.status, (await response.text())[:300])
    return await response.json()


async def login(page, origin):
    await page.goto(origin + "/auth/login")
    await page.locator('[name="username"]').fill("ci-prune")
    await page.locator('[name="password"]').fill(os.environ["SIMPLENVR_E2E_PASSWORD"])
    await page.get_by_role("button", name="Sign in", exact=True).click()
    await page.wait_for_url(origin + "/", wait_until="load")


async def open_settings(page):
    await page.evaluate("openCameraSettings()")
    await page.wait_for_function("(() => { const t = document.getElementById('filesystem-usage-text'); return !!t && t.textContent.startsWith('Now '); })()")


def log_count(container, pattern):
    return len(re.findall(pattern, container_log(container)))


async def expect_ok(pending, what):
    response = await pending.value
    assert response.status == 200, (what, response.status, (await response.text())[:300])
    return response


async def main_phase(args, page, context, report):
    request, volume, checks = context.request, Volume(args.state), report["checks_passed"]
    protected = await asyncio.to_thread(volume.digests)
    (args.evidence / "protected-digests.json").write_text(json.dumps(protected, indent=2) + "\n")
    await login(page, args.origin)
    checks.append("real-login")
    await wait_for(lambda: ffmpeg_pids(args.container), "the live recorder's FFmpeg", 90)

    posts = []
    page.on("request", lambda r: posts.append(r.url) if r.method == "POST" and urlsplit(r.url).path == "/api/storage/ceiling" else None)
    await open_settings(page)
    api = await get_ceiling(request, args.origin)
    assert api["max_filesystem_used_percent"] == 80 and api["filesystem_prune_trigger_percent"] == 78, api
    used = api["filesystem_used_percent"]
    assert used is not None and 40 < used < 75, api
    shown = re.fullmatch(r"Now ([0-9.]+)%", await page.locator("#filesystem-usage-text").inner_text())
    assert shown and abs(float(shown.group(1)) - used) < 1.5, shown
    checks.append("settings-row-shows-server-usage")

    assert await page.locator("#filesystem-ceiling-input").input_value() == "80"
    await page.locator("#filesystem-ceiling-input").fill("90")
    async with page.expect_response(lambda r: urlsplit(r.url).path == "/api/storage/ceiling" and r.request.method == "POST") as pending:
        await page.locator("#filesystem-ceiling-button").click()
    await expect_ok(pending, "saving the ceiling from the settings row")
    assert (await get_ceiling(request, args.origin))["max_filesystem_used_percent"] == 90
    await stays(lambda: volume.days_present(DAYS), "seeded days after a ceiling above usage")
    await page.reload(wait_until="load")
    await open_settings(page)
    assert await page.locator("#filesystem-ceiling-input").input_value() == "90"
    sent = len(posts)
    await page.locator("#filesystem-ceiling-input").fill("9")
    await page.locator("#filesystem-ceiling-button").click()
    await asyncio.sleep(1)
    assert len(posts) == sent and (await get_ceiling(request, args.origin))["max_filesystem_used_percent"] == 90
    checks.append("settings-row-saves-valid-ceiling-persists-and-refuses-invalid")

    box = page.locator('#modal-camera-list .camera-box[data-camera-id="id_a"]')
    await box.locator("#retention-id_a").fill("0")
    async with page.expect_response(lambda r: urlsplit(r.url).path == "/api/cameras/update-retention") as pending:
        await box.locator(".btn-update").click()
    response = await expect_ok(pending, "saving retention 0 for one camera")
    assert json.loads(response.request.post_data) == {"id": "id_a", "retention_days": 0}
    await page.locator("#bulk-all").check()
    await page.locator("#bulk-retention").fill("0")
    await page.locator("#bulk-actions .btn-update").click()

    def saved_days():
        cameras = volume.config()["cameras"]
        return {c: cameras[c]["retention_days"] for c in cameras}
    await wait_for(lambda: saved_days() == {"id_a": 0, "id_b": 0, "id_live": 0}, "retention 0 for all selected cameras")
    await page.locator("#notice-list .notice-success", has_text="Days to keep changed (3 cameras)").wait_for(state="attached")
    assert await page.locator("#modal-camera-list #retention-id_b").input_value() == "0"
    checks.append("retention-zero-saved-through-the-real-ui-and-persisted")

    await post_ceiling(request, args.origin, 80)
    await stays(lambda: volume.days_present(DAYS), "seeded days below the trigger")
    checks.append("below-trigger-deletes-nothing")

    used = (await get_ceiling(request, args.origin))["filesystem_used_percent"]
    ceiling = int(used - 12) + 2
    assert 11 < ceiling <= 95, (used, ceiling)
    await post_ceiling(request, args.origin, ceiling)
    await wait_for(lambda: volume.days_absent(DAYS[:1]), "the oldest day of both cameras to be pruned")
    assert await asyncio.to_thread(volume.days_present, DAYS[1:])
    expected = seeded_events() - {("Alpha", "2020-01-01"), ("Bravo", "2020-01-01")}
    await wait_for(lambda: set(volume.events()) == expected, "events of the pruned day to be removed")
    assert await asyncio.to_thread(volume.digests) == protected
    for camera in CAMERAS:
        assert log_count(args.container, r"removed 3 recording\(s\), \d+ bytes, from camera " + camera + r" day 20200101") == 1
    assert ffmpeg_pids(args.container) and (await asyncio.to_thread(volume.config))["cameras"]["id_live"]["is_recording"] is True
    checks.append("one-oldest-day-per-camera-events-removed-evidence-untouched-recorder-running")

    await post_ceiling(request, args.origin, ceiling)
    await stays(lambda: volume.days_present(DAYS[1:]), "remaining days after saving the same ceiling")
    checks.append("unchanged-ceiling-does-not-request-another-pass")
    await post_ceiling(request, args.origin, ceiling - 1)
    await wait_for(lambda: volume.days_absent(DAYS[1:2]), "the second day to be pruned")
    assert await asyncio.to_thread(volume.days_present, DAYS[2:])
    await post_ceiling(request, args.origin, ceiling)
    await stays(lambda: volume.days_present(DAYS[2:]), "days after usage fell below the trigger")
    checks.append("repeated-passes-prune-one-day-each-and-stop-below-the-trigger")

    before = (await get_ceiling(request, args.origin))["filesystem_used_percent"]
    await asyncio.to_thread(volume.hold, DAYS[2])
    # Alternate low ceilings to request real passes, including while paused.
    await post_ceiling(request, args.origin, 11)
    await wait_for(lambda: volume.days_absent(DAYS[2:3]), "the held day's names to be removed")
    await wait_for(lambda: "Filesystem pruning paused" in container_log(args.container), "the no-effect pause")
    held = (await get_ceiling(request, args.origin))["filesystem_used_percent"]
    assert abs(held - before) < 1.0, (before, held)
    await post_ceiling(request, args.origin, 10)
    await stays(lambda: volume.days_present(DAYS[3:]), "days while pruning is paused")
    await asyncio.to_thread(volume.release)
    await post_ceiling(request, args.origin, 11)
    await wait_for(lambda: volume.days_absent(DAYS[3:4]), "pruning to resume after space was freed")
    assert "Filesystem pruning resumed" in container_log(args.container)
    checks.append("no-effect-guard-pauses-and-resumes-with-hard-link-stand-in-for-a-snapshot")

    immutable = Path(args.state) / "id_a" / DAYS[4] / "seg2.mp4"
    await asyncio.to_thread(sudo, "chattr", "+i", str(immutable))
    await post_ceiling(request, args.origin, 10)
    await wait_for(lambda: volume.days_absent(DAYS[4:], ["id_b"]), "the other camera's day to be pruned")
    await wait_for(lambda: log_count(args.container, r"incomplete for camera id_a day 20200105: removed 2 recording\(s\), 1 could not be removed") >= 1, "the partial failure log")
    assert await asyncio.to_thread(exists, immutable)
    assert not await asyncio.to_thread(exists, Path(args.state) / "id_a" / DAYS[4] / "seg1.mp4")
    kept = set(await asyncio.to_thread(volume.events))
    assert ("Alpha", "2020-01-05") in kept and ("Bravo", "2020-01-05") not in kept, kept
    checks.append("partial-failure-continues-logs-and-keeps-events-of-that-day")

    await asyncio.to_thread(sudo, "chattr", "-i", str(immutable))
    await post_ceiling(request, args.origin, 11)
    await wait_for(lambda: volume.days_absent(DAYS), "every prunable day to be gone")
    await wait_for(lambda: volume.events() == [("Live", "2020-01-01")], "all pruned days' events to be gone")
    assert await asyncio.to_thread(volume.digests) == protected
    for camera in CAMERAS:
        assert await asyncio.to_thread(exists, volume.day(camera, FLOOR))
    final = (await get_ceiling(request, args.origin))["filesystem_used_percent"]
    assert final >= 10, "the volume is too empty to show the ceiling-not-met state: %s" % final
    await post_ceiling(request, args.origin, 10)
    await wait_for(lambda: log_count(args.container, "cannot meet the ceiling") == 1, "the ceiling-not-met log")
    await post_ceiling(request, args.origin, 10)
    await stays(lambda: log_count(args.container, "cannot meet the ceiling") == 1, "the ceiling-not-met log count")
    checks.append("newest-day-and-evidence-kept-ceiling-not-met-logged-once")
    assert ffmpeg_pids(args.container)
    checks.append("recorder-ran-throughout")


async def restart_phase(args, page, context, report):
    volume = Volume(args.state)
    expected = json.loads((args.evidence / "protected-digests.json").read_text())
    await login(page, args.origin)
    api = await get_ceiling(context.request, args.origin)
    assert api["max_filesystem_used_percent"] == 10 and api["filesystem_prune_trigger_percent"] == 8, api
    await stays(lambda: volume.digests() == expected, "protected files after restart")
    report["checks_passed"].append("restart-keeps-the-saved-ceiling-and-protected-files")


async def run(args):
    args.evidence.mkdir(parents=True, exist_ok=True)
    report = {"phase": args.phase, "commit": args.commit, "image_id": args.image_id, "backend": "real HTTPS runtime container on a loopback ext4 volume", "checks_passed": [], "status": "failed", "limits": "File-fed FFmpeg capture input; no live RTSP; no ZFS or snapshots (hard links stand in); the 5-minute tick and age cleanup on it are not exercised."}
    async with async_playwright() as p:
        browser = await p.chromium.launch(channel="chrome", headless=True)
        context = await browser.new_context(ignore_https_errors=True, timezone_id="UTC")
        context.set_default_timeout(30000)
        errors = []
        try:
            page = await context.new_page()
            page.on("pageerror", lambda e: errors.append(str(e)[:500]))
            if args.phase == "main":
                await main_phase(args, page, context, report)
            else:
                await restart_phase(args, page, context, report)
            assert not errors, errors
            report["status"] = "passed"
        except BaseException as error:
            report["failure"] = type(error).__name__ + ": " + str(error)[:2000]
            report["container_log_tail"] = container_log(args.container)[-4000:]
            raise
        finally:
            (args.evidence / ("filesystem-prune-" + args.phase + "-report.json")).write_text(json.dumps(report, indent=2) + "\n")
            print(json.dumps(report, indent=2), flush=True)
            await context.close()
            await browser.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--phase", choices=("main", "restart"), required=True)
    parser.add_argument("--origin", required=True)
    parser.add_argument("--container", required=True)
    parser.add_argument("--state", required=True)
    parser.add_argument("--evidence", type=Path, required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--image-id", required=True)
    asyncio.run(run(parser.parse_args()))
