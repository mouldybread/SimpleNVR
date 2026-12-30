// Draws the glow of the logo: neon colours that slowly take turns around the ring, brighter on the side of the pointer. The
// sign-in page has this script inside the page.
//
// It is drawn point by point, because a soft fade made by the browser shows as visible steps on a normal screen with 8 bits
// per colour. Here every value is calculated exactly and rounded up or down in a fine pattern, which hides the steps.
const GLOW_RADIUS = 1.1, RING_RADIUS = 0.41, RING_HALF = 0.04; // in em, like logo.css
const stillLogo = matchMedia('(prefers-reduced-motion: reduce)');

function drawLogoGlow(logo) {
    const canvas = logo.querySelector('canvas'), context = canvas.getContext('2d');
    const started = Math.random() * 1000; // seconds: every page starts at another point of the pattern
    let size = 0, image, points, clock = started, last = 0, timer;
    let lean = 0, wanted = 0, leanX = 1, leanY = 0; // how much brighter towards the pointer, and its direction

    // What does not change while the size stays the same: for each point its direction, how strong the ring and the near
    // and far glow are there, and its place in the rounding pattern.
    function measure() {
        const pixels = Math.round(canvas.offsetWidth * Math.min(2, window.devicePixelRatio || 1));
        if (pixels === size || !pixels) return;
        size = canvas.width = canvas.height = pixels;
        image = context.createImageData(size, size);
        points = [];
        const em = size / (2 * GLOW_RADIUS);
        for (let row = 0; row < size; row++) for (let column = 0; column < size; column++) {
            const x = (column + 0.5) / em - GLOW_RADIUS, y = (row + 0.5) / em - GLOW_RADIUS, radius = Math.hypot(x, y);
            if (radius >= GLOW_RADIUS) continue;
            const distance = Math.abs(radius - RING_RADIUS), inside = radius < RING_RADIUS ? 0.6 : 1;
            const edge = Math.min(1, (GLOW_RADIUS - radius) / 0.45), fade = edge * edge * (3 - 2 * edge);
            const ring = Math.max(0, Math.min(1, (RING_HALF - distance) * em + 0.5));
            const pattern = (52.9829189 * ((0.06711056 * column + 0.00583715 * row) % 1)) % 1;
            points.push({
                at: 4 * (row * size + column), x: x / (radius || 1), y: y / (radius || 1), pattern,
                near: 2 * ring + 1.15 * inside * fade * Math.exp(-distance / 0.07), far: 0.65 * inside * fade * Math.exp(-distance / 0.2),
            });
        }
    }

    function draw() {
        const style = getComputedStyle(logo);
        // Every colour is a little stronger on one side, which turns. Added up here, once for all points: the red, green, blue
        // and share of all colours together, and how much each changes to the right and downwards.
        const even = [0, 0, 0, 0], right = [0, 0, 0, 0], down = [0, 0, 0, 0];
        [14.3, 16.1, 17.9, 19.7].forEach((period, index) => {
            const colour = parseInt(style.getPropertyValue(`--neon-${index + 1}`).trim().slice(1), 16);
            const share = 0.02 + (0.5 + 0.5 * Math.sin(clock * 2 * Math.PI / period + 1.7 * index)) ** 4;
            const turn = clock * 2 * Math.PI / (19 + 3 * index) * (index % 2 ? -1 : 1);
            [colour >> 16, colour >> 8 & 255, colour & 255, 1].forEach((value, part) => {
                even[part] += share * value; right[part] += share * value * 0.8 * Math.cos(turn); down[part] += share * value * 0.8 * Math.sin(turn);
            });
        });
        const [red, green, blue, total] = even, [redX, greenX, blueX, totalX] = right, [redY, greenY, blueY, totalY] = down;
        const breath = 0.85 + 0.15 * Math.sin(clock * 2 * Math.PI / 7.3), uneven = clock * 2 * Math.PI / 23;
        const unevenX = 0.18 * Math.cos(uneven), unevenY = 0.18 * Math.sin(uneven), data = image.data;
        for (const point of points) {
            const towards = point.x * leanX + point.y * leanY, side = lean * towards * towards;
            const near = point.near * (towards > 0 ? 1 + 0.9 * side : 1 - 0.35 * side), far = point.far * (towards > 0 ? 1 + 3.2 * side : 1 - 0.6 * side);
            const alpha = 255 * (1 - Math.exp(-breath * (1 + unevenX * point.x + unevenY * point.y) * (near + far)));
            // Round the light each colour adds, not the colour itself, and each colour at another place of the pattern.
            const scale = alpha / 255 / (total + totalX * point.x + totalY * point.y);
            const r = Math.floor((red + redX * point.x + redY * point.y) * scale + point.pattern);
            const g = Math.floor((green + greenX * point.x + greenY * point.y) * scale + (point.pattern + 0.33) % 1);
            const b = Math.floor((blue + blueX * point.x + blueY * point.y) * scale + (point.pattern + 0.67) % 1);
            const a = Math.min(255, Math.max(r, g, b, Math.floor(alpha + point.pattern)));
            data[point.at] = a && 255 * r / a; data[point.at + 1] = a && 255 * g / a; data[point.at + 2] = a && 255 * b / a; data[point.at + 3] = a;
        }
        context.putImageData(image, 0, 0);
    }

    // The colours change so slowly that ten steps a second look smooth; only a change of side is drawn faster. With reduced
    // motion the picture stands still, and is drawn once a second only to follow a change of theme or size.
    function step() {
        clearTimeout(timer);
        const now = performance.now(), passed = Math.min(0.2, (now - last) / 1000), still = stillLogo.matches;
        last = now;
        if (!document.hidden) {
            clock = still ? started : clock + passed;
            lean = still ? 0 : lean + (wanted - lean) * (1 - Math.exp(-passed / 0.12));
            if (Math.abs(wanted - lean) < 0.01) lean = wanted;
            measure();
            if (size) draw();
        }
        timer = setTimeout(step, still ? 1000 : lean !== wanted && !document.hidden ? 33 : 100);
    }

    logo.addEventListener('pointermove', event => {
        if (stillLogo.matches) return;
        const box = logo.getBoundingClientRect(), x = event.clientX - box.left - box.width / 2, y = event.clientY - box.top - box.height / 2;
        const distance = Math.hypot(x, y);
        if (distance) { leanX = x / distance; leanY = y / distance; }
        wanted = Math.min(1, distance / (box.width * 0.3)); // the centre has no side
        if (performance.now() - last >= 33) step();
    });
    logo.addEventListener('pointerleave', () => { wanted = 0; step(); });
    step();
}
document.querySelectorAll('.logo').forEach(drawLogoGlow);
