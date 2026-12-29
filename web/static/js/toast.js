// Toast Notification System

// Problems stay longer, because they usually need reading.
const TOAST_MS = { success: 3000, info: 3000, warning: 7000, error: 10000 };

function showToast(message, type = 'info', duration) {
    const container = document.getElementById('toast-container');
    if (!container) return;

    const icons = {
        success: 'check',
        error: 'circle-x',
        warning: 'triangle-alert',
        info: 'info'
    };
    const variant = typeof type === 'string' &&
        Object.prototype.hasOwnProperty.call(icons, type) ? type : 'info';
    if (duration === undefined) duration = TOAST_MS[variant];
    const toast = document.createElement('div');
    toast.className = `toast ${variant}`;

    const icon = document.createElement('div');
    icon.className = 'toast-icon';
    icon.appendChild(iconElement(icons[variant], 'icon-lg'));
    const text = document.createElement('div');
    text.className = 'toast-message';
    text.textContent = String(message);
    const close = document.createElement('div');
    close.className = 'toast-close';
    close.textContent = '×';
    close.addEventListener('click', () => toast.remove());
    toast.appendChild(icon);
    toast.appendChild(text);
    toast.appendChild(close);
    container.appendChild(toast);

    // Trigger animation
    setTimeout(() => toast.classList.add('show'), 10);

    // Auto remove after duration
    if (duration > 0) {
        setTimeout(() => {
            toast.classList.remove('show');
            setTimeout(() => toast.remove(), 300);
        }, duration);
    }

    return toast;
}

// Convenience functions
function showSuccess(message, duration) {
    return showToast(message, 'success', duration);
}

function showError(message, duration) {
    return showToast(message, 'error', duration);
}

function showWarning(message, duration) {
    return showToast(message, 'warning', duration);
}

function showInfo(message, duration) {
    return showToast(message, 'info', duration);
}

// Where the header ends depends on the window width and, on a phone, on how far the page is scrolled.
function measureHeader() {
    const header = document.querySelector('.section-header');
    if (header) document.documentElement.style.setProperty('--header-bottom', Math.max(0, Math.round(header.getBoundingClientRect().bottom)) + 'px');
}
document.addEventListener('DOMContentLoaded', () => {
    measureHeader();
    window.addEventListener('scroll', measureHeader, { passive: true });
    const header = document.querySelector('.section-header');
    if (header) new ResizeObserver(measureHeader).observe(header);
});

// Replace alert() globally (optional - can be selective instead)
window.showAlert = function(message) {
    showToast(message, 'info', 4000);
};
