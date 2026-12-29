// Pulls the glow of the logo towards the pointer while it is near, and lets it spring back (logo.css). The sign-in page
// has this script inside the page.
function pullLogoGlow(logo) {
    const set = (x, y, pull) => {
        logo.style.setProperty('--pull-x', x.toFixed(3) + 'em');
        logo.style.setProperty('--pull-y', y.toFixed(3) + 'em');
        logo.style.setProperty('--pull', pull.toFixed(3));
    };
    logo.addEventListener('pointermove', event => {
        const box = logo.getBoundingClientRect(), size = parseFloat(getComputedStyle(logo).fontSize);
        set((event.clientX - box.left - box.width / 2) / size, (event.clientY - box.top - box.height / 2) / size, 0.75);
    });
    logo.addEventListener('pointerleave', () => set(0, 0, 0));
}
// The colours change so slowly that ten steps a second look the same as sixty, for a fraction of the work. The animations
// themselves are in logo.css and run by themselves without this. A cancelled one (reduced motion switched on) stays off.
function slowLogoGlow(logo) {
    const animations = logo.getAnimations({ subtree: true });
    animations.forEach(animation => animation.pause());
    setInterval(() => {
        if (document.hidden) return;
        for (const animation of animations) if (animation.playState === 'paused') animation.currentTime += 100;
    }, 100);
}
if (!matchMedia('(prefers-reduced-motion: reduce)').matches) document.querySelectorAll('.logo').forEach(logo => {
    pullLogoGlow(logo);
    slowLogoGlow(logo);
});
