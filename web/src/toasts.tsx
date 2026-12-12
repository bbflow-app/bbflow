import { render } from 'preact';
import { element } from './dom.js';

// The page keeps at most this number of error toasts. A new toast removes the oldest one.
export const toastLimit = 3;

// Error toasts show a failed action that has no place of its own in the page, such as an
// action from the row menu of another session. Each toast names the failed action and
// gives the reason. It stays until the user closes it, so that the user can read it.
export class ErrorToasts {
  private readonly host = element('toasts', HTMLElement);

  private next = 0;
  private items: { id: number; title: string; detail: string }[] = [];

  show(title: string, detail: string): void {
    this.items.push({ id: ++this.next, title, detail });
    if (this.items.length > toastLimit) this.items.shift();
    this.render();
  }

  private render(): void {
    render(<>{this.items.map(item =>
      <div key={item.id} class="toast" role="alert">
        <span class="toast-icon" aria-hidden="true">!</span>
        <div class="toast-text"><strong>{item.title}</strong>{item.detail}</div>
        <button type="button" class="toast-close" aria-label="Close error" onClick={() => {
          this.items = this.items.filter(other => other !== item);
          this.render();
        }}>×</button>
      </div>
    )}</>, this.host);
  }
}
