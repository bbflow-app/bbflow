// The remote UI uses HTTPS. The server also checks the host and proxy headers.
export function localPage(): boolean {
  return location.protocol === 'http:' && (location.hostname === 'localhost' || location.hostname === '127.0.0.1');
}

export function darkScheme(): boolean {
  const scheme = getComputedStyle(document.documentElement).colorScheme;
  return scheme === 'dark' || (scheme === 'light dark' && window.matchMedia('(prefers-color-scheme: dark)').matches);
}

export function element<T extends HTMLElement>(id: string, type: new () => T): T {
  const node = document.getElementById(id);
  if (!(node instanceof type)) throw new Error(`Missing or invalid UI element: ${id}`);
  return node;
}

// showCommand shows a startup command in a preview. Without a command, it shows the
// placeholder and marks it, so that the style does not put a prompt before it.
export function showCommand(code: HTMLElement, command: string, placeholder = '(no startup command)'): void {
  code.textContent = command || placeholder;
  code.classList.toggle('no-command', !command);
}

// revealCard scrolls to a card of Settings and moves the focus to its heading. It
// scrolls only the nearest scroll area, because scrollIntoView would also move the page.
export function revealCard(card: HTMLElement, heading: HTMLElement): void {
  let area = card.parentElement;
  while (area && !(area.scrollHeight > area.clientHeight && /auto|scroll/.test(getComputedStyle(area).overflowY))) area = area.parentElement;
  if (area) {
    area.scrollTop += card.getBoundingClientRect().top - area.getBoundingClientRect().top;
  }
  heading.focus({ preventScroll: true });
}
