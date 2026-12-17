import { render } from 'preact';
import { element } from './dom.js';
import { errorMessage, type call, type ServerInfo } from './protocol.js';

type TerminalView = { live: boolean; ready: boolean; buffer: { viewportY: number; baseY: number } | undefined };

export function inputVisible(view: 'chat' | TerminalView): boolean {
  if (document.hidden || !document.hasFocus() || document.querySelector('dialog[open]')) return false;
  const root = element(view === 'chat' ? 'chat-view' : 'terminal', HTMLElement);
  if (root.closest('[inert]')) return false;
  if (view !== 'chat') {
    const { live, ready, buffer } = view;
    // The live screen can have blank rows below the prompt in a tall PTY.
    return live && ready && !!buffer && buffer.viewportY >= buffer.baseY && !!root.offsetWidth;
  }
  const pane = root.getBoundingClientRect();
  return [...root.querySelectorAll('.chat-permission')].some(item => {
    const rect = item.getBoundingClientRect();
    return rect.width && rect.bottom > pane.top && rect.top < pane.bottom;
  });
}

function limitation(): string {
  const browser = window.navigator;
  const ios = /iPhone|iPad|iPod/.test(browser.userAgent) || (browser.platform === 'MacIntel' && browser.maxTouchPoints > 1);
  if (ios && !window.matchMedia('(display-mode: standalone)').matches) {
    return 'In Safari, choose Share → Add to Home Screen. Open bbflow from the Home Screen to enable notifications.';
  }
  if (!window.isSecureContext || !browser.serviceWorker || !window.PushManager || !window.Notification) {
    return 'This browser cannot receive Web Push here. Use HTTPS or localhost in a supported browser.';
  }
  if (window.Notification.permission === 'denied') return 'Allow notifications for bbflow in your browser or device settings.';
  return '';
}

export class NotificationSettings {
  private readonly root = element('settings-notifications', HTMLElement);
  private busy = false;
  private enabled = false;
  private problem = '';
  private status = '';
  private manager?: PushManager;
  private subscription: PushSubscription | null = null;
  private publicKey = '';

  async open(server: ServerInfo, send: typeof call): Promise<void> {
    if (this.busy) return;
    const renderCard = () => {
      render(<>
        <div class="settings-heading">
          <div>
            <h3>Chat notifications</h3>
            <p class="form-help">{limit || 'Notify this device after 10 seconds for unseen input requests or 30 seconds for unread chat replies.'}</p>
          </div>
          <button type="button" hidden={!this.enabled} disabled={this.busy || !this.enabled} onClick={() => void action('test')}>Test</button>
          <button type="button" class="switch" role="switch" aria-label="Chat notifications" aria-checked={this.enabled}
            disabled={this.busy || !this.manager} onClick={() => void action(this.enabled ? 'off' : 'on')} />
        </div>
        {this.status && <p class="form-help" role="status">{this.status}</p>}
        {this.problem && <p class="form-error" role="alert">{this.problem}</p>}
      </>, this.root);
    };
    const limit = limitation();
    const read = async () => {
      const workers = window.navigator.serviceWorker;
      await workers.register('/push.js');
      const registration = await workers.ready;
      this.subscription = await registration.pushManager.getSubscription();
      const sub = this.subscription;
      this.enabled = !!sub && (await send(server, { operation: 'push-status', endpoint: sub.endpoint })).enabled;
      // A push service can expire a subscription before the browser drops it.
      // A new subscribe call would otherwise return the same expired endpoint.
      if (sub && !this.enabled) {
        await sub.unsubscribe();
        this.subscription = null;
      }
      this.publicKey = (await send(server, { operation: 'push-key' })).publicKey;
      this.manager = registration.pushManager;
    };
    const action = async (op: 'read' | 'on' | 'off' | 'test') => {
      if (this.busy) return;
      this.busy = true;
      this.status = op === 'test' ? 'Sending…' : '';
      this.problem = '';
      renderCard();
      try {
        if (op === 'read') {
          if (!limit) await read();
        } else if (op === 'on' && this.manager) {
          // Subscribe during the tap so iOS can show the permission prompt.
          const sub = await this.manager.subscribe({ userVisibleOnly: true, applicationServerKey: this.publicKey });
          this.subscription = sub;
          const { auth, p256dh } = sub.toJSON().keys ?? {};
          if (!auth || !p256dh) throw new Error('The browser did not supply push keys.');
          this.enabled = (await send(server, { operation: 'push-subscribe', endpoint: sub.endpoint, auth, p256dh })).enabled;
        } else if (this.subscription) {
          const endpoint = this.subscription.endpoint;
          if (op === 'off') {
            await send(server, { operation: 'push-unsubscribe', endpoint });
            this.enabled = false;
            await this.subscription.unsubscribe();
            this.subscription = null;
          } else if (op === 'test') {
            const result = await send(server, { operation: 'push-test', endpoint });
            if (!result.accepted) throw new Error('The push service did not accept the test.');
            this.status = 'The push service accepted the test. Check this device for the notification.';
          }
        }
      } catch (error) {
        this.status = '';
        this.problem = limitation() || errorMessage(error);
        if (op !== 'read' && this.subscription) {
          try { await read(); } catch { /* Keep the first error. */ }
        }
      } finally {
        this.busy = false;
        renderCard();
      }
    };
    this.enabled = false;
    delete this.manager;
    await action('read');
  }
}
