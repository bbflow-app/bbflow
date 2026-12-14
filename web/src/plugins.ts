import { call } from './protocol.js';
import type { PluginDescriptor, ServerInfo, ToolPreview, ToolPreviewRequest } from './protocol.js';

// The plugin descriptors of the latest plugin revision of the server. They tell what each
// built-in and external CLI plugin supports, so the web UI never hardcodes CLI names or
// builds shell commands. A page calls only the server instance that served it, so the
// descriptors belong to that instance.
let plugins: PluginDescriptor[] = [];
let loadedRevision = -1;
let knownRevision = 0;
let inflight: Promise<PluginDescriptor[]> | null = null;
const listeners = new Set<() => void>();

export function hasModels(plugin: PluginDescriptor | undefined): boolean {
  return !!plugin?.models;
}

export function hasDynamicModels(plugin: PluginDescriptor | undefined): boolean {
  return plugin?.models?.source === 'command';
}

export function hasPermissions(plugin: PluginDescriptor | undefined): boolean {
  return !!plugin?.permissions?.length;
}

export function getPlugin(id: string): PluginDescriptor | undefined {
  return plugins.find(plugin => plugin.id === id);
}

export function allPlugins(): PluginDescriptor[] {
  return plugins;
}

export function currentPluginsRevision(): number {
  return knownRevision;
}

// setPlugins installs the descriptors of a plugin revision. Tests call it too.
export function setPlugins(list: readonly PluginDescriptor[], revision = 0): void {
  plugins = [...list];
  loadedRevision = knownRevision = revision;
  inflight = null;
}

// onPluginsChanged registers a listener that runs once for each newer plugin revision,
// after the descriptors of that revision load.
export function onPluginsChanged(listener: () => void): void {
  listeners.add(listener);
}

function notifyPluginsChanged(): void {
  for (const listener of listeners) listener();
}

// loadPlugins reads plugin-list, unless the descriptors of the known revision are loaded.
export function loadPlugins(server: ServerInfo, send: typeof call = call): Promise<PluginDescriptor[]> {
  if (loadedRevision === knownRevision && plugins.length) return Promise.resolve(plugins);
  if (inflight) return inflight;
  const promise = send(server, { operation: 'plugin-list' }).then(reply => {
    // A reply of an older revision does not replace the descriptors of a newer one.
    if (reply.revision >= knownRevision) setPlugins(reply.plugins ?? [], reply.revision);
    return plugins;
  }).finally(() => { if (inflight === promise) inflight = null; });
  inflight = promise;
  return promise;
}

// A newer revision from status-watch invalidates earlier model lists and replies.
// Notify listeners even if the new descriptors fail to load. Return true for a newer revision.
export async function applyPluginsRevision(server: ServerInfo, revision: number, send: typeof call = call): Promise<boolean> {
  if (revision <= knownRevision) return false;
  knownRevision = revision;
  inflight = null;
  await loadPlugins(server, send).catch(() => { /* The earlier descriptors stay. */ });
  notifyPluginsChanged();
  return true;
}

export type PreviewRequest = Omit<ToolPreviewRequest, 'operation'>;

// PreviewRequester requests exact command previews from the server's tool-preview RPC.
// It debounces text typing while running immediately for dropdown changes, and drops any
// out-of-order reply from an earlier request.
export class PreviewRequester {
  private token = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(private readonly send: typeof call = call) {}

  cancel(): void {
    this.token++;
    clearTimeout(this.timer);
    this.timer = undefined;
  }

  request(
    server: ServerInfo | null,
    params: PreviewRequest,
    onResult: (preview: ToolPreview) => void,
    debounceMs = 0,
  ): void {
    const token = ++this.token;
    clearTimeout(this.timer);
    this.timer = undefined;
    if (!server) return;
    const run = () => {
      void this.send(server, { operation: 'tool-preview', ...params }).then(
        preview => { if (token === this.token) onResult(preview); },
        () => { /* Keep the previous preview if disconnected or canceled. */ },
      );
    };
    if (debounceMs > 0) this.timer = setTimeout(run, debounceMs);
    else run();
  }
}
