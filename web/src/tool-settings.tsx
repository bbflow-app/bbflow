import type { ComponentChildren } from 'preact';
import { SettingsEditor } from './settings-dialogs.js';
import type { SettingsItem } from './settings-list.js';
import { ToolBadge } from './tool-cards.js';
import { allPlugins, getPlugin } from './plugins.js';
import type { PluginDescriptor, Settings, Tool } from './protocol.js';
import { compareNames, sortedBuiltins } from './tool-menu.js';

interface ToolListProps {
  saved: Settings;
  profiles(tool: Tool): ComponentChildren;
  defaultTool: string;
  installed: Record<string, boolean> | null;
  locked: boolean;
  titleName(plugin: PluginDescriptor): string;
  toggle(tool: Tool): void;
  edit(tool: Tool): void;
}

// Shell has a switch but no command. Title-only plugins have a command but no switch.
export function toolItems(props: ToolListProps): SettingsItem[] {
  const { saved, installed, locked, defaultTool, titleName } = props;
  const shell: Tool = { id: '', name: 'Shell', command: '', type: 'shell', origin: 'builtin',
    profiles: [], defaultProfile: '', enabled: !saved.shellOff, path: '', firstMessage: 'manual' };
  const titles = allPlugins().filter(plugin => plugin.hasTitle && !plugin.hasSession)
    .sort((a, b) => compareNames(titleName(a), titleName(b)));

  function row(entry: Tool | PluginDescriptor): SettingsItem {
    const session = 'enabled' in entry;
    const tool = session ? entry : undefined;
    const plugin = session ? getPlugin(entry.type) : entry;
    const key = session ? entry.id || 'shell' : `title-${entry.id}`;
    const name = session ? entry.name : titleName(entry);
    const external = entry.origin === 'external';
    const type = session ? entry.type : entry.id;
    const command = session ? entry.command : entry.program;
    const makesTitles = plugin?.hasTitle && saved.titleTool === plugin.id;
    const icon = <ToolBadge name={name} type={type} />;
    const detail = (
      <section key={key} data-detail={key} data-tool-id={tool?.id} class="tool-detail" aria-label={name}>
        {!session && <h4 class="setting-label">Title only</h4>}
        <div class="settings-card">
          <div class="setting-tool">
            {icon}
            <div class="tool-description">
              <span class="tool-name">{name}
                {external && <span class="tool-chip plugin">PLUGIN</span>}
                {tool?.id === defaultTool && <span class="tool-chip">DEFAULT</span>}
                {makesTitles && <span class="tool-chip titles">TITLES</span>}
                {tool !== shell && installed && !installed[type] && <span class="tool-chip missing">NOT FOUND</span>}
              </span>
              {external && <span class="tool-plugin-id">{plugin?.pluginId && plugin.pluginId !== type ? `${plugin.pluginId} · ${type}` : type}</span>}
              {command && <code>{command}</code>}
            </div>
            {tool?.id && <button type="button" id={`tool-edit-${key}`} aria-label={`Edit ${entry.name}`}
              class="tool-edit" disabled={locked} onClick={() => props.edit(tool)}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m4 20 1-5L17 3l4 4L9 19zM14 6l4 4" /></svg><span>Edit</span>
            </button>}
            {tool && <button type="button" id={`tool-switch-${key}`} class="switch" role="switch" aria-checked={tool.enabled}
              aria-label={`${name} on`} disabled={locked} onClick={() => props.toggle(tool)} />}
          </div>
        </div>
        {tool && props.profiles(tool)}
      </section>
    );
    const off = !!tool && !tool.enabled;
    const note = off ? 'Off' : tool?.id === defaultTool ? 'Default' : makesTitles ? 'Titles' : '';
    return { key, name, icon, note, off, titleOnly: !session, detail };
  }

  return [...sortedBuiltins([shell, ...saved.tools]), ...titles].map(row);
}

interface EditorProps {
  tool: Tool;
  path: string;
  first: Tool['firstMessage'];
  preview: string;
  error: string;
  busy: boolean;
  close(): void;
  changePath(value: string): void;
  changeFirst(value: Tool['firstMessage']): void;
  save(): void;
}

export function ToolEditor(props: EditorProps) {
  const { tool, busy, close, error } = props;
  const plugin = getPlugin(tool.type);
  return (
    <SettingsEditor kind="tool" title={`Edit ${tool.name}`} submit="Save" busy={busy} error={error} save={props.save} close={close}>
      <div class="model-field">
        <label for="tool-path">CLI path</label>
        <input id="tool-path" class="tool-command" maxLength={500} spellcheck={false} autoComplete="off"
          placeholder={plugin?.program ?? tool.type} disabled={busy} value={props.path}
          onInput={event => props.changePath(event.currentTarget.value)} />
        <p id="tool-path-help" class="model-help">{plugin &&
          `When empty, bbflow runs ${plugin.program}${plugin.program.includes('/') ? '' : ' from the PATH of the server'}.`}</p>
      </div>
      <div id="tool-first-message-field" class="model-field" hidden={!plugin?.firstMessage}>
        <label for="tool-first-message">First message of a session</label>
        <select id="tool-first-message" value={props.first} disabled={busy}
          onChange={event => props.changeFirst(event.currentTarget.value === 'argument' ? 'argument' : 'manual')}>
          <option id="tool-first-message-start" value="argument">{plugin?.messageStep ? 'Send at the prompt of the CLI' : 'Pass in the startup command'}</option>
          <option value="manual">Keep in the message editor</option>
        </select>
      </div>
      <p class="tool-preview"><code id="tool-preview" class={props.preview ? '' : 'no-command'}>{props.preview || '(no startup command)'}</code></p>
    </SettingsEditor>
  );
}
