// The polite live region of the shell. Announcements are rate-limited per message.
let politeEl: HTMLElement | null = null;
let last = '';
let lastAt = 0;

export function registerLiveRegion(el: HTMLElement | null) {
  politeEl = el;
}

export function announce(message: string) {
  if (!politeEl) return;
  const now = Date.now();
  if (message === last && now - lastAt < 1000) return;
  last = message;
  lastAt = now;
  politeEl.textContent = '';
  // A new text node after a tick so screen readers read repeated messages.
  setTimeout(() => {
    if (politeEl) politeEl.textContent = message;
  }, 30);
}
