import { allPlugins, getPlugin } from './plugins.js';
import type { PluginCheck, PluginDescriptor, Settings, Tool } from './protocol.js';
import { compareNames, sortedBuiltins } from './tool-menu.js';

interface ToolTableProps {
  saved: Settings;
  defaultTool: string;
  selectedTitle: string;
  testing: boolean;
  installed: Record<string, boolean> | null;
  editing: Tool | null;
  locked: boolean;
  titleName(plugin: PluginDescriptor): string;
  toggle(tool: Tool): void;
  edit(tool: Tool): void;
  manifest(id: string): void;
  remove(id: string): void;
  makeDefault(id: string): void;
  useForTitles(id: string): void;
}

// Shell has a switch but no command. Title-only plugins have a command but no switch.
export function ToolTable(props: ToolTableProps) {
  const { saved, installed, locked, defaultTool, titleName } = props;
  const shell: Tool = { id: '', name: 'Shell', command: '', type: 'shell', origin: 'builtin',
    profiles: [], defaultProfile: '', enabled: !saved.shellOff, path: '', firstMessage: 'manual' };
  const titles = allPlugins().filter(plugin => plugin.hasTitle && !plugin.hasSession)
    .sort((a, b) => compareNames(titleName(a), titleName(b)));

  function row(entry: Tool | PluginDescriptor) {
    const session = 'enabled' in entry;
    const tool = session ? entry : undefined;
    const plugin = session ? getPlugin(entry.type) : entry;
    const key = session ? entry.id || 'shell' : `title-${entry.id}`;
    const name = session ? entry.name : titleName(entry);
    const external = entry.origin === 'external';
    const type = session ? entry.type : entry.id;
    const command = session ? entry.command : entry.program;
    const makesTitles = plugin?.hasTitle && saved.titleTool === plugin.id;
    const editing = tool && tool.id === props.editing?.id;
    const classes = [editing && 'editing', tool && !tool.enabled && 'off'].filter(Boolean).join(' ');
    return (
      <tr key={key} data-tool-id={tool?.id} class={classes}>
        {tool ? <td class="tool-on">
          <button type="button" id={`tool-switch-${key}`} class="switch" role="switch" aria-checked={tool.enabled}
            aria-label={`${name} on`} disabled={locked} onClick={() => props.toggle(tool)} />
        </td> : <td class="tool-on muted-cell">—</td>}
        <td class="tool-name">{name}
          {external && <span class="tool-chip plugin">PLUGIN</span>}
          {tool?.id === defaultTool && <span class="tool-chip">DEFAULT</span>}
          {makesTitles && <span class="tool-chip titles">TITLES</span>}
          {tool !== shell && installed && !installed[type] && <span class="tool-chip missing">NOT FOUND</span>}
          {external && <div class="tool-plugin-id">{plugin?.pluginId && plugin.pluginId !== type ? `${plugin.pluginId} · ${type}` : type}</div>}
        </td>
        {tool === shell ? <td class="tool-command-cell muted-cell">—</td> : <td class="tool-command-cell"><code>{command}</code></td>}
        <td class="tool-actions">
          {(tool?.id || external) && <button type="button" id={`tool-edit-${key}`} aria-label={`Edit ${entry.name}`}
            disabled={locked} onClick={() => tool ? props.edit(tool) : props.manifest(type)}>Edit</button>}
          {external && <button type="button" id={`tool-remove-${key}`} aria-label={`Remove ${entry.name}`}
            disabled={locked} onClick={() => props.remove(type)}>Remove</button>}
          {tool?.enabled && tool.id !== defaultTool && <button type="button" class="quick" id={`tool-default-${key}`}
            aria-label={`Make ${name} the default tool`} disabled={locked} onClick={() => props.makeDefault(tool.id)}>Set default</button>}
          {plugin?.hasTitle && !makesTitles && props.selectedTitle !== plugin.id &&
            <button type="button" class="quick" id={`tool-titles-${key}`} aria-label={`Use ${titleName(plugin)} for automatic titles`}
              disabled={locked || props.testing} onClick={() => props.useForTitles(plugin.id)}>Use for titles</button>}
        </td>
      </tr>
    );
  }

  return <>
    {sortedBuiltins([shell, ...saved.tools]).map(row)}
    {titles.length > 0 && <tr class="tool-group"><td colSpan={4}>Title only</td></tr>}
    {titles.map(row)}
  </>;
}

// supported names what a plugin supports, for the preview of a manifest.
function supported(plugin: PluginDescriptor): string {
  const names = [
    plugin.hasSession && 'sessions', plugin.hasTitle && 'automatic titles', plugin.models && 'models',
    plugin.permissions?.length && 'permissions', plugin.firstMessage && 'first message',
    plugin.inputs?.length && 'launch inputs', plugin.chat && 'chat',
    plugin.startupSteps && 'startup steps', plugin.hasUsage && 'usage',
  ].filter((name): name is string => typeof name === 'string');
  const text = names.join(', ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

function ManifestPreview({ check }: { check: PluginCheck }) {
  const commands = [
    ['Session command', check.session], ['Title command', check.title],
    ['Model list command', check.models], ['Usage command', check.usage],
    ['Update check', check.updates],
  ];
  return <>
    <dt>Plugin</dt><dd>{check.plugin.name} ({check.plugin.id})</dd>
    <dt>Supports</dt><dd>{check.tools?.length
      ? check.tools.map(tool => <div key={tool.id}>{tool.name} · {supported(tool)}</div>)
      : supported(check.plugin)}</dd>
    {commands.map(([name, value]) => value && <><dt>{name}</dt><dd><code>{value}</code></dd></>)}
  </>;
}

interface EditorProps {
  tool: Tool | null;
  manifestName: string | undefined;
  path: string;
  first: Tool['firstMessage'];
  preview: string;
  error: string;
  busy: boolean;
  text: string;
  check: PluginCheck | null;
  reset: boolean;
  enable: boolean;
  close(): void;
  update(id: string): void;
  remove(id: string): void;
  changePath(value: string): void;
  changeFirst(value: Tool['firstMessage']): void;
  save(): void;
  read(file: File): void;
  input(text: string): void;
  confirm(reset: boolean): void;
  setEnable(enable: boolean): void;
  install(): void;
}

export function ToolEditor(props: EditorProps) {
  const { tool, busy, check, close, error, manifestName } = props;
  const plugin = tool && getPlugin(tool.type);
  const reason = check?.reset;
  const title = tool ? `Edit of ${tool.name}` : manifestName ? `Manifest of ${manifestName}` : 'Add tool';
  return <>
    <div class="dialog-heading">
      <h2 id="tool-editor-title">{title}</h2>
      <button type="button" id="tool-close" class="text-button" aria-label="Close the tool editor" disabled={busy} onClick={close}>✕</button>
    </div>
    <form id="tool-editor" class="tool-editor" hidden={!tool} onSubmit={event => { event.preventDefault(); props.save(); }}>
      <div class="model-field">
        <label for="tool-path">CLI path</label>
        <input id="tool-path" class="tool-command" maxLength={500} spellcheck={false} autoComplete="off"
          placeholder={plugin?.program ?? tool?.type} disabled={busy} value={props.path}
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
      <p id="tool-editor-error" class="form-error" role="alert" hidden={!tool || !error}>{error}</p>
      <div class="tool-editor-actions">
        <div id="tool-plugin-actions" class="tool-plugin-actions" hidden={tool?.origin !== 'external'}>
          <button id="tool-manifest" type="button" disabled={busy} onClick={() => tool && props.update(tool.type)}>Update manifest…</button>
          <button id="tool-plugin-remove" type="button" disabled={busy} onClick={() => tool && props.remove(tool.type)}>Remove plugin</button>
        </div>
        <button id="tool-cancel" type="button" disabled={busy} onClick={close}>Cancel</button>
        <button id="tool-submit" type="submit" class="primary" disabled={busy}>Save</button>
      </div>
    </form>
    <form id="plugin-editor" class="tool-editor" hidden={!!tool} noValidate onSubmit={event => { event.preventDefault(); props.install(); }}>
      <div class="model-field">
        <label for="plugin-json">Manifest</label>
        <textarea id="plugin-json" class="tool-command plugin-json" rows={12} spellcheck={false} autoComplete="off"
          placeholder='{"apiVersion": 2, "id": "namespace/name", "name": "My Agent", "program": "my-agent", "terminal": {}}'
          value={props.text} disabled={busy} onInput={event => props.input(event.currentTarget.value)} />
        <p class="model-help">
          <button type="button" id="plugin-open" class="link-button" disabled={busy}
            onClick={() => document.getElementById('plugin-file')?.click()}>Open a file…</button>
          <input id="plugin-file" type="file" accept=".json,application/json" hidden onChange={event => {
            const file = event.currentTarget.files?.[0];
            event.currentTarget.value = '';
            if (file) props.read(file);
          }} />
        </p>
      </div>
      <dl id="plugin-preview" class="plugin-preview" hidden={!check}>{check && <ManifestPreview check={check} />}</dl>
      <p id="plugin-reset-reason" class="form-warning" hidden={!reason}>{reason && `${reason.charAt(0).toUpperCase()}${reason.slice(1)}.`}</p>
      <label id="plugin-reset-field" class="checkbox" hidden={!reason}>
        <input id="plugin-reset" type="checkbox" disabled={busy} checked={props.reset}
          onChange={event => props.confirm(event.currentTarget.checked)} />Reset invalid defaults
      </label>
      <label id="plugin-enable-field" class="checkbox" hidden={!check?.plugin.hasSession || !!check.update}>
        <input id="plugin-enable" type="checkbox" disabled={busy} checked={props.enable}
          onChange={event => props.setEnable(event.currentTarget.checked)} />Turn on for new sessions
      </label>
      <p id="plugin-editor-error" class="form-error" role="alert" hidden={!!tool || !error}>{error}</p>
      <div class="tool-editor-actions">
        <button id="plugin-cancel" type="button" disabled={busy} onClick={close}>Cancel</button>
        <button id="plugin-submit" type="submit" class="primary" disabled={busy || !check || (!!reason && !props.reset)}>
          {check?.update ? 'Update plugin' : 'Install plugin'}
        </button>
      </div>
    </form>
  </>;
}
