import { render } from 'preact';
import { element } from './dom.js';
import { getPlugin, loadPlugins } from './plugins.js';
import { compareNames } from './tool-menu.js';
import { call, errorMessage } from './protocol.js';
import type { ServerInfo, Settings, Tool, ToolUsage, UsageWindow } from './protocol.js';

// usageTools returns the enabled plugin tools whose plugin declares a usage check,
// sorted by name like the tool menus.
export function usageTools(tools: readonly Tool[]): Tool[] {
  return tools.filter(tool => tool.enabled && getPlugin(tool.type)?.hasUsage)
    .sort((a, b) => compareNames(a.name, b.name));
}

// The part of a limit that is left, in whole percent.
export function left(window: UsageWindow): number {
  return Math.max(0, Math.min(100, Math.round(100 - window.used)));
}

// A limit is low with less than 20 percent left, and empty with nothing left.
export function level(window: UsageWindow): 'ok' | 'low' | 'empty' {
  const part = left(window);
  return part <= 0 ? 'empty' : part < 20 ? 'low' : 'ok';
}

// The name of a limit. A limit for one model names the model.
export function windowName(window: UsageWindow): string {
  return window.model ? `${window.label} (${window.model})` : window.label;
}

// The time until a reset, such as "in 3 h 52 min".
export function untilText(ms: number): string {
  let minutes = Math.max(0, Math.round(ms / 60000));
  if (minutes < 60) return `in ${minutes} min`;
  const hours = Math.floor(minutes / 60);
  minutes %= 60;
  if (hours < 24) return minutes ? `in ${hours} h ${minutes} min` : `in ${hours} h`;
  return hours % 24 ? `in ${Math.floor(hours / 24)} d ${hours % 24} h` : `in ${hours / 24} d`;
}

// locale is the locale of the time formats. Tests set it. The page uses the locale of the browser.
const clock = (date: Date, locale?: string) => date.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' });

// The reset of a limit, such as "Resets 6:32 AM · in 3 h 52 min". A reset on another day
// names the day: the weekday within 6 days, else the date.
export function resetText(resets: string | undefined, now: Date, locale?: string): string {
  if (!resets) return '';
  const date = new Date(resets);
  if (Number.isNaN(date.getTime())) return '';
  let day = '';
  if (date.toDateString() !== now.toDateString()) {
    day = date.getTime() - now.getTime() < 6 * 86400000
      ? `${date.toLocaleDateString(locale, { weekday: 'short' })} `
      : `${date.toLocaleDateString(locale, { month: 'short', day: 'numeric' })}, `;
  }
  return `Resets ${day}${clock(date, locale)} · ${untilText(date.getTime() - now.getTime())}`;
}

// The time of a check, such as "10:41 AM".
export function checkedText(checked: string | undefined, locale?: string): string {
  if (!checked) return '';
  const date = new Date(checked);
  return Number.isNaN(date.getTime()) ? '' : clock(date, locale);
}

interface Check {
  tool: Tool;
  pending: boolean;
  report?: ToolUsage;
  failure?: string;
}

function LimitRow({ window, now }: { window: UsageWindow, now: Date }) {
  const name = windowName(window);
  const part = left(window);
  return (
    <div class={`usage-window ${level(window)}`}>
      <span class="usage-name">{name}</span>
      <span class="usage-bar" role="meter" aria-label={`${name} limit left`}
        aria-valuemin={0} aria-valuemax={100} aria-valuenow={part}>
        <span style={{ width: `${part}%` }} />
      </span>
      <span class="usage-left">{part}% left</span>
      <span class="usage-reset">{resetText(window.resets, now)}</span>
    </div>
  );
}

function ToolSection({ check, now }: { check: Check, now: Date }) {
  const { tool, pending, report, failure } = check;
  const groups = report?.groups ?? [];
  const resets = report?.resetCredits;
  const state = pending ? 'Checking…' : report?.checked ? `Checked ${checkedText(report.checked)}` : '';
  const error = failure || report?.error;
  return (
    <section class="usage-tool" aria-busy={pending}>
      <div class="usage-tool-head">
        <h3>{tool.name}</h3>
        {report?.plan && <span class="usage-plan">{report.plan.toUpperCase()}</span>}
        {state && <span class="usage-state">{state}</span>}
      </div>
      {groups.map(group => <>
        {group.name && groups.length > 1 && <h4 class="usage-group">{group.name}</h4>}
        {group.windows.map(window => <LimitRow window={window} now={now} />)}
      </>)}
      {resets && <div class="usage-window">
        <span class="usage-name">Manual resets</span>
        <div class="usage-expirations">
          {resets.expirations.map(expiry => <time dateTime={expiry}>
            Expires {new Date(expiry).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
          </time>)}
        </div>
        <span class="usage-left">{resets.availableCount} left</span>
      </div>}
      {error && (!failure && groups.length > 0
        ? <p class="form-warning">The last check failed. These values are from {checkedText(report?.checked)}. {error}</p>
        : <p class="form-error">{error}</p>)}
      {!error && !report && !pending && <p class="form-help">No check yet.</p>}
    </section>
  );
}

function Usage({ checks, close, refresh }: { checks: Check[], close(): void, refresh(): void }) {
  const now = new Date();
  const pending = checks.some(check => check.pending);
  return <>
    <div class="dialog-heading">
      <h2 id="usage-title">Usage</h2>
      <button type="button" id="usage-close" class="text-button" aria-label="Close usage" onClick={close}>✕</button>
    </div>
    <div id="usage-list" class="usage-list">
      {checks.length
        ? checks.map(check => <ToolSection key={check.tool.type} check={check} now={now} />)
        : <p class="form-help">No tool with a usage check is on.</p>}
    </div>
    <div class="dialog-actions">
      <button id="usage-done" type="button" onClick={close}>Close</button>
      <button id="usage-check" type="button" class="primary" disabled={!checks.length || pending} onClick={refresh}>
        {pending ? 'Checking…' : 'Check now'}
      </button>
    </div>
  </>;
}

export class UsageDialog {
  private readonly dialog = element('usage-dialog', HTMLDialogElement);
  private checks: Check[] = [];

  constructor(private readonly host: { server(): ServerInfo | null, settings(settings: Settings): void }) {}

  async open(): Promise<void> {
    const server = this.host.server();
    if (!server) return;
    const [settings] = await Promise.all([
      call(server, { operation: 'settings-get' }),
      loadPlugins(server),
    ]);
    this.host.settings(settings);
    this.show(settings);
    this.dialog.showModal();
  }

  update(settings: Settings): void {
    if (this.dialog.open) this.show(settings);
  }

  private show(settings: Settings): void {
    this.checks = usageTools(settings.tools).map(tool => ({ tool, pending: false }));
    this.load(false);
  }

  // Each tool can show its result as soon as its check finishes.
  private load(refresh: boolean): void {
    const server = this.host.server();
    if (server) {
      for (const check of this.checks) {
        if (!check.pending) void this.check(server, check, refresh);
      }
    }
    this.render();
  }

  private async check(server: ServerInfo, check: Check, refresh: boolean): Promise<void> {
    check.pending = true;
    try {
      check.report = await call(server, { operation: 'tool-usage', toolType: check.tool.type, refresh });
      delete check.failure;
    } catch (error) {
      check.failure = errorMessage(error);
    }
    check.pending = false;
    // A new open or a plugin change replaces all checks, even for tools that stay.
    if (this.dialog.open && this.checks.includes(check)) this.render();
  }

  private render(): void {
    render(<Usage checks={this.checks} close={() => this.dialog.close()} refresh={() => this.load(true)} />, this.dialog);
  }
}
