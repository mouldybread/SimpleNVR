"""Near-head seek with unequal snapshot ends and a deliberately late second camera."""
import asyncio
import subprocess
from pathlib import Path

JS = Path(__file__).resolve().parents[2] / 'web/static/js'


def snapshot(seconds):
    return subprocess.check_output([
        'ffmpeg', '-nostdin', '-loglevel', 'error', '-f', 'lavfi', '-i', 'testsrc2=size=96x64:rate=10',
        '-t', str(seconds), '-c:v', 'libx264', '-threads', '1', '-preset', 'veryfast', '-crf', '35',
        '-bf', '0', '-g', '20', '-movflags', 'frag_keyframe+empty_moov+default_base_moof', '-f', 'mp4', '-'])


async def warm_sync(browser):
    media = {'a': snapshot(100), 'b': snapshot(90)}
    release = asyncio.Event()

    async def serve(route):
        if route.request.resource_type == 'document':
            await route.fulfill(content_type='text/html', body='<video muted></video><video muted></video>')
            return
        camera = route.request.url.split('/')[-2]
        if camera not in media:
            await route.abort()
            return
        if camera == 'b':
            await release.wait()
        await route.fulfill(content_type='video/mp4', body=media[camera])

    page = await browser.new_page(timezone_id='UTC')
    try:
        await page.route('**/*', serve)
        await page.goto('https://fixture.invalid/')
        await page.add_script_tag(content='function renderTimeline() {} function togglePlayPause() {}')
        for script in ('playback-state', 'playback-seek-session', 'playback-open-recording'):
            await page.add_script_tag(path=str(JS / (script + '.js')))
        await page.evaluate("""() => {
            const base = Date.UTC(2026, 10, 10, 12);
            currentDate = new Date(base);
            selectedCameras = ['a','b'];
            allCameras = selectedCameras.map(id => ({id}));
            videoPlayers = [...document.querySelectorAll('video')];
            videoPlayers[0].addEventListener('seeked', () => {
                if (videoPlayers[0].style.visibility !== 'hidden') window.firstPosition = videoPlayers[0].currentTime;
            });
            openRecUseList(selectedCameras.map((id,i) => [id, {id, available:true,
                started_at:new Date(base + i*12000).toISOString(),
                duration_ms:i ? 90000 : 100000, fragments:i ? 45 : 50}]));
            seekToTime(new Date(base + 97000));
        }""")
        visible = """v => !v.paused && !v.seeking && v.readyState >= 2 && v.videoWidth > 0 &&
            v.getClientRects().length && getComputedStyle(v).visibility === 'visible'"""
        await page.wait_for_function(f'({visible})(videoPlayers[0]) && videoPlayers[0].currentTime >= 91.25',
                                     timeout=12000)
        first = await page.evaluate('window.firstPosition')
        if first is None or abs(first - 90) > 0.5:
            raise AssertionError(f'expected first camera running from 90 s, got {first}')
        release.set()
        await page.wait_for_function(f'videoPlayers.every({visible})', timeout=12000)
        samples = []
        for _ in range(6):
            await asyncio.sleep(0.25)
            pair = await page.evaluate(f'videoPlayers.map((v,i) => ({visible})(v) ? v.currentTime + i*12 : null)')
            if None in pair or abs(pair[0] - pair[1]) > 0.5:
                raise AssertionError(f'expected two visible cameras within 0.5 s: {pair}')
            samples.append(pair)
        if any(end - start < 0.9 for start, end in zip(samples[0], samples[-1])):
            raise AssertionError(f'cameras did not advance: {samples}')
        return samples
    finally:
        release.set()
        await page.close()


async def main():
    from playwright.async_api import async_playwright
    async with async_playwright() as p:
        browser = await p.firefox.launch(headless=True)
        print(await warm_sync(browser))
        await browser.close()


if __name__ == '__main__':
    asyncio.run(main())
