// Theme choice (#60, docs/specs/theme.md). Loaded in <head> before the stylesheets, so the saved choice is applied
// before the first paint. The choice is System, Light or Dark. System removes data-theme and lets prefers-color-scheme decide.
const THEME_STORAGE_KEY = 'simplenvr-theme';
const THEME_MODES = ['system', 'light', 'dark'];
const THEME_NAMES = { system: 'System', light: 'Light', dark: 'Dark' };
function savedThemeChoice() {
  try { const value = localStorage.getItem(THEME_STORAGE_KEY); return THEME_MODES.indexOf(value) >= 0 ? value : 'system'; }
  catch (_) { return 'system'; }
}
function saveThemeChoice(mode) {
  try { localStorage.setItem(THEME_STORAGE_KEY, mode); } catch (_) { /* private mode: the choice lasts until the page closes */ }
}
function currentThemeChoice() {
  const value = document.documentElement.getAttribute('data-theme');
  return value === 'light' || value === 'dark' ? value : 'system';
}
function applyThemeChoice(mode) {
  const root = document.documentElement;
  if (mode === 'light' || mode === 'dark') root.setAttribute('data-theme', mode); else root.removeAttribute('data-theme');
}
function nextThemeChoice(mode) { return THEME_MODES[(THEME_MODES.indexOf(mode) + 1) % THEME_MODES.length]; }
function updateThemeButton() {
  const button = document.getElementById('theme-btn'); if (!button) return;
  const mode = currentThemeChoice(), label = 'Theme: ' + THEME_NAMES[mode] + '. Switch to ' + THEME_NAMES[nextThemeChoice(mode)] + '.';
  button.setAttribute('aria-label', label); button.setAttribute('title', label);
}
// The timeline canvas listens for this event and redraws.
function announceThemeChange(mode) {
  const detail = { mode };
  document.dispatchEvent(typeof CustomEvent === 'function' ? new CustomEvent('themechange', { detail }) : new Event('themechange'));
}
function cycleTheme() {
  const mode = nextThemeChoice(currentThemeChoice());
  applyThemeChoice(mode); saveThemeChoice(mode); updateThemeButton(); announceThemeChange(mode);
}
applyThemeChoice(savedThemeChoice());
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', updateThemeButton); else updateThemeButton();
