import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { UploadRequestSchema, WorkspaceService } from './gen/bbflow/v1/service_pb.js';
import { ControlSchema, type Event as ViewEvent } from './gen/bbflow/v1/view_pb.js';
import { replaces, restartedMessage, serverReplaced } from './restart.js';

import { methods, readAttachment, readComposer, readRelease, readServerInfo, type Operation, type Replies, type RequestFor,
  type ServerInfo, type Size, type Composer as ComposerState, type Release, type Attachment } from './gen/api.js';
import { choice, integer, required } from './wire.js';

export const VERSION = 'bbflow/88';

export async function getServerInfo(): Promise<ServerInfo> {
  return readServerInfo(await client(location.origin).getServerInfo({}, { timeoutMs: 12000 }));
}

// After a lost connection, a view tries again with increasing delays up to this limit.
// A short limit lets open tabs find a restarted server soon.
export const retryLimit = 5000;

export type {
  Size,
  ServerInfo,
  Update,
  UpdateFailure,
  Release,
  Project,
  EffortDescriptor,
  ModelDescriptor,
  PermissionDescriptor,
  InputDescriptor,
  PluginDescriptor,
  PluginList,
  ToolPreview,
  Manifest as PluginManifest,
  PluginCheck,
  PluginAddResult,
  PluginRemoveResult,
  Prompt,
  PromptGroup,
  Profile,
  Tool,
  Model as ToolModel,
  ToolModels,
  UsageWindow,
  UsageGroup,
  ToolUsage,
  Settings,
  TitleTool,
  TitleTools,
  Preparation,
  Worktree,
  Terminal as TerminalInfo,
  Handoff,
  RepositoryInfo,
  SessionPage,
  SessionInfo,
  Draft,
  Attachment,
  Composer as ComposerState,
  SentMessage,
  SentPage,
  ChatStep,
  ChatTurn,
  ChatTurns,
  SearchFilter as HistoryFilter,
  SearchAnchor as HistoryAnchor,
  SearchContext as HistoryContext,
  SearchHit as HistoryHit,
  SearchCursor as HistoryCursor,
  SearchPage as HistoryPage,
  DiffRequest,
  Baseline,
  Base,
  Commit,
  ChangedFile,
  WorkspaceBases,
  WorkspaceChanges,
  WorkspaceFiles,
  FolderEntry,
  WorkspaceFolder,
  WorkspaceFolders,
  FileSide,
  LineChange,
  WorkspaceFile,
} from './gen/api.js';

// A view can open a draft from a list row and update a run from an exit event.
type Detail = import('./gen/api.js').SessionDetail;
export type Run = Pick<import('./gen/api.js').Run, 'id' | 'status'>;
export type PreparedSession = Pick<Detail, 'archived' | 'pinned' | 'id' | 'projectId' | 'title' | 'workspace' | 'status'>
  & Partial<Pick<Detail, 'parentId' | 'forkSource' | 'autoTitle' | 'preparation' | 'worktree'>> & { run?: Run };
export type StartedChat = Detail;
export type InputValues = Record<string, string>;
export type PluginOrigin = import('./gen/api.js').PluginDescriptor['origin'];
export type HistoryScope = import('./gen/api.js').SearchFilter['scope'];
export type BaselineKind = NonNullable<import('./gen/api.js').DiffRequest['baseline']>;
export type ToolPreviewRequest = RequestFor<'tool-preview'>;
export type DiffRPC = RequestFor<Exclude<Extract<Operation, `workspace-${string}`>, 'workspace-inspect'>>;
export type StreamRequest =
  // message names the draft revision that the startup command passes to the agent.
  | { operation: 'session-start'; session: string; revision: number; message?: number; size: Size }
  // run shows an earlier terminal. Without run, the view shows the latest terminal.
  | { operation: 'session-resume'; session: string; size: Size; run?: string }
  // latestRun is the latest run that this view saw. An empty tool selects Shell. An empty
  // model, effort, or permission selects the default of the CLI.
  // message names the draft revision that the startup command passes to the agent.
  | { operation: 'session-continue'; session: string; latestRun: string; tool: string; model: string; effort: string; permission: string; inputs?: InputValues; size: Size; message?: number }
  // A side terminal is an unrecorded shell in the session workspace. Open starts a shell
  // when none runs. Resume only joins a live shell.
  | { operation: 'side-terminal-open'; session: string; size: Size }
  // shell rejoins only that shell. Without shell, the view joins the live shell.
  | { operation: 'side-terminal-resume'; session: string; size: Size; shell?: string };
// A watch stream stays open. The server pushes its latest state and each later change.
export type WatchRequest = { operation: 'composer-watch'; session: string } | { operation: 'status-watch' };
export type Request = RequestFor | StreamRequest | WatchRequest;

export type ServerMessage =
  | { type: 'server'; server: ServerInfo }
  // shell identifies a side terminal shell. notice is a warning for the view that
  // started the session, such as a base fetch that failed.
  | { type: 'session'; session: string; active?: boolean; status?: string; shell?: string; notice?: string }
  // A live view gets running, waiting, or idle after it joins and after each change.
  | { type: 'status'; status: string }
  // The state of the startup steps of the terminal. notice is a sentence for the user.
  | { type: 'startup'; status: 'waiting' | 'done' | 'stopped'; notice?: string }
  | { type: 'frame'; data: Uint8Array; size: Size; revision: number; full?: boolean }
  | { type: 'pong' }
  | { type: 'input-ack'; id: string; error?: string }
  // status is the recorded status of the run: exited, stopped, or failed. run is empty
  // when the terminal failed before its run started.
  | { type: 'exit'; code?: number; status?: string; run?: string; error?: string }
  | { type: 'history-end' }
  | { type: 'draft'; session: string; composer: ComposerState }
  // A status watch gets running, waiting, or idle for each session that has a live terminal.
  // revision counts session title changes since the server started. pluginsRevision
  // counts plugin changes. release has the release check state of the server.
  | { type: 'statuses'; statuses?: Record<string, string>; waits?: Record<string, string>; revision?: number; pluginsRevision?: number; release?: Release }
  | { type: 'error'; error: string; id?: string };

export type Control =
  | { type: 'input'; data: Uint8Array; id?: string; report?: true }
  | { type: 'resize'; size: Size }
  | { type: 'signal'; signal: number }
  | { type: 'ping' };

interface Handlers {
  message?(message: ServerMessage): void;
  error?(error: Error): void;
  close?(): void;
  // The peer is about to send input of the user: typed keys, a paste, or a message of
  // the message editor. A report is not such input.
  userInput?(): void;
}

// Show the title that the user set. Without it, show the derived title.
export function sessionTitle(session: { title: string; autoTitle?: string }): string {
  return session.title || session.autoTitle || '';
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// fromServer is true when the server replied with an error, for example a rejected value.
// It is false for a transport failure.
export class ConnectionError extends Error {
  constructor(message: string, readonly retryable = false, readonly fromServer = false) { super(message); }
}

export const maxAttachment = 128 * 1024 * 1024;
const uploadChunk = 1024 * 1024;

// Wait for the server to acknowledge each chunk. The WebSocket can buffer
// an entire file if the browser reads faster than the network can send.
async function upload(server: ServerInfo, session: string, file: File, signal: AbortSignal, progress: (received: number) => void): Promise<Attachment> {
  if (signal.aborted) throw canceled();
  if (file.size > maxAttachment) throw new Error('Each file must be 128 MiB or smaller.');
  const input = new TransformStream<MessageInitShape<typeof UploadRequestSchema>>();
  const writer = input.writable.getWriter();
  const timeoutMs = 12000 + Math.ceil(file.size / 125);
  let sent = 0;
  let started = false;
  let finished = false;
  let attachment: Attachment | undefined;
  try {
    const replies = client(location.origin).upload(input.readable.values(), { signal, timeoutMs });
    for await (const { body } of replies) {
      if (signal.aborted) throw canceled();
      if (body.case === 'server' && !started) {
        checkGreeting(server, { type: 'server', server: readServerInfo(body.value) });
        started = true;
        await writer.write({ body: { case: 'start', value: {
          protocol: VERSION, instance: server.instance, session, name: file.name, mediaType: file.type, size: file.size,
        } } });
      } else if (body.case === 'received' && started && !finished && body.value === sent) {
        progress(sent);
        if (sent === file.size) {
          finished = true;
          await writer.close();
          continue;
        }
        const end = Math.min(sent + uploadChunk, file.size);
        const data = new Uint8Array(await file.slice(sent, end).arrayBuffer());
        if (signal.aborted) throw canceled();
        if (data.length !== end - sent) throw new Error('The file changed during upload.');
        await writer.write({ body: { case: 'data', value: data } });
        sent = end;
      } else if (body.case === 'attachment' && finished && !attachment && body.value.id > 0n && body.value.size === file.size) {
        attachment = readAttachment(body.value);
      } else {
        throw new Error('Invalid upload reply.');
      }
    }
    if (!attachment) throw new Error('The server did not confirm the upload.');
    return attachment;
  } catch (error) {
    if (signal.aborted) throw canceled();
    if (error instanceof ConnectError) {
      if (error.code === Code.DeadlineExceeded) throw new ConnectionError('Server response timed out.', true);
      if (error.code === Code.InvalidArgument || error.code === Code.ResourceExhausted) throw new ConnectionError(error.rawMessage, false, true);
      throw new ConnectionError('Connection failed. The file was not attached.', true);
    }
    throw error;
  } finally {
    void writer.abort().catch(() => {});
  }
}

// A title test runs an agent CLI. The server stops it after 90 seconds, so the browser
// waits a little longer for the reply. See titleTimeout in internal/server/titles.go.
export const titleTestLimit = 100000;
// A model list runs a list command of an agent CLI. The server stops it after 30 seconds,
// so the browser waits a little longer. See ModelListTimeout in internal/plugin/plugin.go.
export const modelListLimit = 35000;
// A usage check stops after 20 seconds. See UsageTimeout in internal/plugin/plugin.go.
export const usageLimit = 25000;
// A chat start can fetch the base and create the worktree before its reply.
export const chatStartLimit = 300000;
// The time that the browser waits for the reply of a request.
export const responseLimit = (request: Pick<Request, 'operation'>) => {
  if (request.operation === 'title-test' || request.operation === 'title-tool-set') return titleTestLimit;
  if (request.operation === 'tool-models') return modelListLimit;
  if (request.operation === 'tool-usage') return usageLimit;
  if (request.operation === 'chat-start') return chatStartLimit;
  // A single turn can carry 1 MiB of output. Allow time for a slow remote link.
  if (request.operation === 'chat-turns') return 30000;
  return 12000;
};

// Check the greeting of a connection against the server of the page. Another instance
// of the same directory and port is a restart of the server.
function checkGreeting(server: ServerInfo, message: ServerMessage): void {
  const info = message.type === 'server' ? message.server : undefined;
  if (message.type !== 'server' || !info || info.protocol !== VERSION ||
      info.protocol !== server.protocol || info.instance !== server.instance ||
      info.dataDir !== server.dataDir || info.port !== server.port) {
    if (message.type === 'server' && replaces(server, info)) {
      serverReplaced();
      throw new Error(restartedMessage);
    }
    throw new Error('The server changed or uses a different protocol. Reload this page.');
  }
}

export class Peer {
  readonly socket: View;
  active = false;
  private finished = false;
  private heartbeat: ReturnType<typeof setInterval>;
  private receivedAt = Date.now();
  private greeted = false;
  // True after the first message that follows the greeting.
  private replied = false;
  private timer: ReturnType<typeof setTimeout>;
  private input: { id: string; settle: (error?: string) => void } | undefined;

  constructor(
    server: ServerInfo,
    request: StreamRequest | WatchRequest,
    private readonly handlers: Handlers,
    Socket = transport.View,
    baseUrl = location.origin,
  ) {
    this.socket = new Socket(baseUrl);
    const limit = responseLimit(request);
    this.timer = setTimeout(() => this.fail('Server response timed out.', true), limit);
    this.heartbeat = setInterval(() => {
      if (this.finished) return;
      // The server sends nothing until the first reply. Do not end the wait for it early.
      if (Date.now() - this.receivedAt > (this.replied ? 20000 : Math.max(20000, limit))) this.fail('Connection timed out. Input was not resent.', true);
      else if (this.greeted && this.active) this.send({ type: 'ping' });
    }, 5000);
    this.socket.onmessage = event => {
      if (this.finished) return;
      this.receivedAt = Date.now();
      try {
        const message = event;
        if (!this.greeted) {
          checkGreeting(server, message);
          this.greeted = true;
          this.socket.send({ type: 'request', request, instance: server.instance });
          return;
        }
        clearTimeout(this.timer);
        this.replied = true;
        if (message.type === 'error') {
          this.fail(message.error || 'Request failed.', false, true);
          return;
        }
        // A live session or a watch keeps the connection open with ping.
        if (message.type === 'session') this.active = !!message.active;
        if (message.type === 'draft' || message.type === 'statuses') this.active = true;
        if (message.type === 'input-ack' && message.id === this.input?.id) this.input.settle(message.error);
        if (['exit', 'history-end'].includes(message.type)) {
          this.input?.settle('Input delivery was not confirmed. Check the terminal before submitting again.');
          this.finished = true;
          clearInterval(this.heartbeat);
          this.active = false;
        }
        this.handlers.message?.(message);
      } catch (error) {
        this.fail(errorMessage(error));
      }
    };
    this.socket.onerror = () => this.fail('Connection failed. Input was not resent.', true);
    this.socket.onclose = () => {
      clearTimeout(this.timer);
      this.active = false;
      if (!this.finished) {
        this.fail('Connection lost. Work may still be running. Input was not resent.', true);
      }
      this.handlers.close?.();
    };
  }

  fail(message: string, retryable = false, fromServer = false): void {
    if (this.finished) return;
    this.finished = true;
    clearInterval(this.heartbeat);
    this.active = false;
    clearTimeout(this.timer);
    this.input?.settle('Input delivery was not confirmed. Check the terminal before submitting again.');
    this.handlers.error?.(new ConnectionError(message, retryable, fromServer));
    this.socket.close();
  }

  send(message: Control): boolean {
    if (!this.active || this.socket.readyState !== 1) return false;
    if (this.socket.bufferedAmount + controlSize(message) > 1024 * 1024) {
      this.fail('Connection is too slow. Some input may have been delivered; reconnect before continuing.');
      return false;
    }
    if (message.type === 'input' && !message.report) this.handlers.userInput?.();
    this.socket.send(message);
    return true;
  }

  // Acknowledge the complete frame only after the parser finishes. This also applies to
  // ended views.
  acknowledgeFrame(revision: number): void {
    if (this.greeted && !this.finished && this.socket.readyState === 1) {
      this.socket.send({ type: 'frame-ack', revision });
    }
  }

  // This receipt confirms a PTY write. It does not confirm application acceptance or
  // completion. Never retry input. A successful write can have a lost receipt.
  writeInput(data: Uint8Array, id: string = crypto.randomUUID()): Promise<void> {
    if (this.input) return Promise.reject(new Error('A submission is already in progress.'));
    return new Promise<void>((resolve, reject) => {
      const timeout = setTimeout(() => this.input?.settle('Input delivery was not confirmed. Check the terminal before submitting again.'), 8000);
      this.input = { id, settle: error => {
        clearTimeout(timeout);
        this.input = undefined;
        if (error) reject(new Error(error)); else resolve();
      } };
      try {
        if (!this.send({ type: 'input', id, data })) this.input?.settle('The terminal is not connected. Input was not sent.');
      } catch (error) { this.input?.settle(errorMessage(error)); }
    });
  }

  close(): void {
    this.input?.settle('Input delivery was not confirmed. Check the terminal before submitting again.');
    this.finished = true;
    clearInterval(this.heartbeat);
    this.active = false;
    clearTimeout(this.timer);
    this.socket.close();
  }
}

export function call<K extends Operation>(server: ServerInfo, request: RequestFor<K>, signal?: AbortSignal): Promise<Replies[K]> {
  return transport.unary(server, request, signal);
}

const canceled = () => new DOMException('Request canceled.', 'AbortError');

function client(baseUrl: string) {
  return createClient(WorkspaceService, createConnectTransport({
    baseUrl, useBinaryFormat: true,
    fetch: (url, init) => fetch(url, { ...init, redirect: 'error' }),
  }));
}

async function unary<K extends Operation>(server: ServerInfo, request: RequestFor<K>, signal?: AbortSignal): Promise<Replies[K]> {
  if (signal?.aborted) throw canceled();
  const rpc = client(location.origin);
  const options = {
    headers: { 'Bbflow-Protocol': VERSION, 'Bbflow-Instance': server.instance },
    timeoutMs: responseLimit(request), ...(signal && { signal }),
  };
  try {
    return await methods[request.operation](rpc, request, options);
  } catch (error) {
    if (signal?.aborted) throw canceled();
    if (error instanceof ConnectError) {
      if (error.code === Code.InvalidArgument) throw new ConnectionError(error.rawMessage, false, true);
      if (error.code === Code.DeadlineExceeded) throw new ConnectionError('Server response timed out.', true);
      if (error.code === Code.Aborted || error.code === Code.FailedPrecondition) {
        checkGreeting(server, { type: 'server', server: await getServerInfo() });
      }
      throw new ConnectionError(error.rawMessage || 'Connection failed.', true);
    }
    throw error;
  }
}

type Outgoing = Control | { type: 'frame-ack'; revision: number }
  | { type: 'request'; request: StreamRequest | WatchRequest; instance: string };

function control(message: Outgoing): MessageInitShape<typeof ControlSchema> {
  switch (message.type) {
    case 'frame-ack': return { body: { case: 'frameAck', value: BigInt(message.revision) } };
    case 'ping': return { body: { case: 'ping', value: {} } };
    case 'input': return { body: { case: 'input', value: message } };
    case 'resize': return { body: { case: 'resize', value: message.size } };
    case 'signal': return { body: { case: 'signal', value: message.signal } };
    case 'request': {
      const r = message.request;
      const identity = { protocol: VERSION, instance: message.instance };
      switch (r.operation) {
        case 'session-start': return { ...identity, body: { case: 'sessionStart', value: { ...r, revision: BigInt(r.revision), message: BigInt(r.message ?? 0) } } };
        case 'session-resume': return { ...identity, body: { case: 'sessionResume', value: r } };
        case 'session-continue': return { ...identity, body: { case: 'sessionContinue', value: { ...r, message: BigInt(r.message ?? 0) } } };
        case 'side-terminal-open': return { ...identity, body: { case: 'sideTerminalOpen', value: r } };
        case 'side-terminal-resume': return { ...identity, body: { case: 'sideTerminalResume', value: r } };
        case 'status-watch': return { ...identity, body: { case: 'statusWatch', value: {} } };
        case 'composer-watch': return { ...identity, body: { case: 'composerWatch', value: r } };
      }
    }
  }
}

function eventMessage({ body }: ViewEvent): ServerMessage {
  switch (body.case) {
    case 'server': return { type: 'server', server: readServerInfo(body.value) };
    case 'error': return { type: 'error', error: body.value };
    case 'status': return { type: 'status', status: body.value };
    case 'pong': return { type: 'pong' };
    case 'frame': {
      const { size, revision, data, full } = body.value;
      if (!size) throw new Error('Missing frame size.');
      return { type: 'frame', size: { rows: size.rows, cols: size.cols }, revision: integer(revision), data, full };
    }
    case 'historyEnd': return { type: 'history-end' };
    case undefined: throw new Error('Missing view event.');
    case 'session': {
      const { session, active, shell, notice, status } = body.value;
      return { type: 'session', session, active, shell, notice, status };
    }
    case 'inputAck': return { type: 'input-ack', id: body.value.id, error: body.value.error };
    case 'startup': return { type: 'startup', status: choice(body.value.status, 'waiting', 'done', 'stopped'), notice: body.value.notice };
    case 'exit': {
      const { code, status, run, error } = body.value;
      return { type: 'exit', code, status, run, error };
    }
    case 'draft': return { type: 'draft', session: body.value.session, composer: readComposer(required(body.value.composer)) };
    case 'statuses': {
      const { statuses, waits, revision, pluginsRevision, release } = body.value;
      return { type: 'statuses', statuses, ...(Object.keys(waits).length && { waits }), revision: integer(revision), pluginsRevision: integer(pluginsRevision),
        ...(release && { release: readRelease(release) }) };
    }
  }
}

// Include an allowance for the Protobuf envelope, even for tiny inputs.
function controlSize(message: Control): number {
  return message.type === 'input' ? 32 + message.data.length + 3 * (message.id?.length ?? 0) : 32;
}

class View {
  private readonly abort = new AbortController();
  private readonly input = new TransformStream<MessageInitShape<typeof ControlSchema>>();
  private readonly writer = this.input.writable.getWriter();
  // Connect can consume a write while the WebSocket still buffers it.
  // Each pong accounts for the controls up to its matching ping, in order.
  private readonly batches: number[] = [];
  private pending = 0;
  bufferedAmount = 0;
  readyState = 1;
  onmessage?: (event: ServerMessage) => void;
  onerror?: () => void;
  onclose?: () => void;

  constructor(baseUrl: string) {
    void this.read(baseUrl);
  }

  private async read(baseUrl: string) {
    const signal = this.abort.signal;
    try {
      // Connect also asks for the iterator during cancellation. Reuse the
      // reader so that cleanup never tries to lock the stream a second time.
      const controls = this.input.readable.values();
      for await (const event of client(baseUrl).view(controls, { signal })) {
        if (event.body.case === 'pong') this.bufferedAmount -= this.batches.shift() ?? 0;
        this.onmessage?.(eventMessage(event));
      }
    } catch {
      if (!signal.aborted) this.onerror?.();
    } finally {
      this.close();
      this.onclose?.();
    }
  }

  send(message: Outgoing) {
    this.write(message);
    if (message.type === 'request' || message.type === 'frame-ack') return;
    const size = controlSize(message);
    this.bufferedAmount += size;
    this.pending += size;
    if (message.type === 'ping' || this.pending >= 64 * 1024) {
      this.batches.push(this.pending);
      this.pending = 0;
      if (message.type !== 'ping') this.write({ type: 'ping' });
    }
  }

  private write(message: Outgoing) {
    this.writer.write(control(message)).catch(() => {
      if (!this.abort.signal.aborted) this.onerror?.();
    });
  }

  close() {
    if (this.readyState === 3) return;
    this.readyState = 3;
    this.abort.abort();
    void this.writer.abort().catch(() => {});
  }
}

export const transport = { unary, upload, View };
