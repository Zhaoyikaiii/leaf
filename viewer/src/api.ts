import {tr} from './i18n.ts'
import {selectedModel} from './agentModels.ts'
import {isMyGo} from 'mygo-runtime'
import {
  Agent, Desktop, Library, events,
  type AddMachineRequest, type AgentUsageSnapshot, type BindHerdrRequest, type CanvasNoteRequest, type CapabilityCatalog, type Config, type CreateRequest, type EditRequest, type EditResult, type WorkflowPauseRequest, type WorkflowReviewRequest,
  type Event, type GitActionResult, type GitDiffFile, type GitDiffResult, type GitFileStatus, type GitStatus, type HerdrFrame, type HerdrMachine, type HerdrStatus, type HerdrTemplate, type HerdrTerminal, type HerdrWatchRequest,
  type IndexEvent, type KillIdleHerdrRequest, type LintIssue, type LintRequest, type MCPInfo, type NoteSchemaExplanation,
  type ModelChoice, type PromptRequest, type ProviderInfo, type ProviderUsage, type QueryRequest, type SaveResult,
  type SchemaOverview, type SessionInfo, type SpawnHerdrRequest, type StartRequest, type UsageBucket, type ViewRequest, type ViewRule, type Workspace,
  type WorkspaceTerminalSnapshot, type WorkflowView, type WorkflowPlan, type WorkflowRunRequest, type WorkflowSave, type WorkflowSimulation,
  type WorkflowFollowUpRequest, type WorkflowFollowUpState,
} from './mygo.ts'

declare const WUWEI_API_ORIGIN: string
export const native = isMyGo()

export type AgentRuntime = 'herdr' | (string & {})
export type {AddMachineRequest, AgentUsageSnapshot, BindHerdrRequest, GitActionResult, GitDiffFile, GitDiffResult, GitFileStatus, GitStatus, HerdrMachine, HerdrTemplate, HerdrTerminal, MCPInfo, ProviderUsage, SpawnHerdrRequest, UsageBucket, WorkspaceTerminalSnapshot}
export type HerdrInfo = HerdrStatus
export type AgentProvider = Omit<ProviderInfo, 'runtime'> & {runtime?: AgentRuntime}
export type AgentStartRequest = Omit<StartRequest, 'terminal'> & {terminal?: string}
export type AgentPromptRequest = Omit<PromptRequest, 'terminal'> & {terminal?: string}
export type AgentSessionInfo = Omit<SessionInfo, 'runtime' | 'terminal'> & {runtime?: AgentRuntime; terminal?: string}
export type AgentStreamEvent = Omit<Event, 'runtime' | 'terminal'> & {runtime?: AgentRuntime; terminal?: string}

export interface Status {
  root: string; name: string; indexing: boolean; revision: number; error?: string; watchError?: string
  has_workflows: boolean
  vectors: {enabled: boolean; indexed: number; total: number; busy: boolean; error?: string}
}
export type {QueryItem as SearchItem} from './mygo'
export interface NoteLink { kind: string; raw: string; target?: string; status: string; fragment?: string; fragmentStatus?: string; targetLine?: number }
export interface Document { content_hash: string; entity?: string; path: string; title: string; content: string; links?: NoteLink[]; headings?: {text: string; level: number; line: number}[] }

export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const copyText = async (text: string) => { if (native) return Desktop.copyPath(text); await navigator.clipboard.writeText(text) }
export const revealInFinder = (relPath: string) => (native ? Desktop.revealPath(relPath) : webPost<void>('reveal', {path: relPath}))

export function readStorage<T>(key: string, fallback: T, session = false): T {
  try { const raw = (session && !native ? sessionStorage : localStorage).getItem(key); return raw ? (JSON.parse(raw) as T) : fallback }
  catch { return fallback }
}

async function failure(res: Response) {
  try {
    const d = await res.json()
    if (d.issues?.length) return d.issues.map((i: {path: string; line: number; message: string}) => `${i.path} · ${i.line} · ${i.message}`).join('\n')
    if (typeof d.error === 'string') return d.error
    if (typeof d.message === 'string') return d.message
  } catch {}
  return tr('请求失败（HTTP {0}）', res.status)
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetch(WUWEI_API_ORIGIN + path, options)
  if (!res.ok) throw Object.assign(Error(await failure(res)), {status: res.status})
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const webPost = <T>(action: string, data: object, signal?: AbortSignal, keepalive = false) => {
  const body = JSON.stringify(data)
  return request<T>('/api/' + action, {
    method: 'POST', headers: {'Content-Type': 'application/json', 'X-Wuwei-Request': '1'}, body, signal,
    keepalive: keepalive && new TextEncoder().encode(body).byteLength <= 60 * 1024,
  })
}

let lastOpenedRoot: string | undefined
let rootRequest = 0, openingFolder = false

export function api<T>(path: string, signal?: AbortSignal): Promise<T> {
  // Another tab can change the vault. Ignore polls that overlap a local switch.
  if (!native && path === '/api/status') {
    const id = openingFolder ? undefined : ++rootRequest
    return request<Status>(path, {signal}).then(status => {
      if (!signal?.aborted && id === rootRequest) lastOpenedRoot = status.root
      return status as T
    })
  }
  if (!native) return request<T>(path, {signal})
  if (path === '/api/status') return Library.status.with({signal})() as Promise<T>
  if (path === '/api/graph') return Library.graph.with({signal})() as Promise<T>
  if (path.startsWith('/api/note?')) {
    const note = new URLSearchParams(path.slice('/api/note?'.length)).get('path')
    if (note) return Library.note.with({signal})(note) as Promise<T>
  }
  return Promise.reject(new Error(tr('不支持的读取请求')))
}

export const post = <T = unknown>(action: 'reindex' | 'vectors' | 'query', data: QueryRequest = {}, signal?: AbortSignal): Promise<T> =>
  !native ? webPost<T>(action, data, signal) : ((action === 'query' ? Library.query.with({signal})(data) : Library[action].with({signal})()) as Promise<T>)

export async function openFolder(root: string, signal?: AbortSignal) {
  if (native) return Desktop.chooseFolder.with({signal})()
  const id = ++rootRequest
  openingFolder = true
  try {
    const opened = await webPost<{root: string}>('library', {root}, signal)
    if (id === rootRequest && !signal?.aborted) {
      const changed = lastOpenedRoot !== undefined && opened.root !== lastOpenedRoot
      lastOpenedRoot = opened.root
      if (sharedES && (sharedES.readyState === EventSource.CLOSED || changed)) reconnectEvents()
    }
    return opened.root
  } finally {
    if (id === rootRequest) openingFolder = false
  }
}

const canvasRpc = <T>(ep: string, root: string, note: object, desktopCall: () => Promise<T>, signal?: AbortSignal) =>
  native ? desktopCall() : webPost<T>('canvas/' + ep, {root, note}, signal)

export const editDocument = (root: string, note: EditRequest) => canvasRpc<SaveResult>('edit', root, note, () => Library.editNote(root, note))
export const createDocument = (root: string, note: CreateRequest) => canvasRpc<EditResult>('create', root, note, () => Library.createNote(root, note))
export const createCanvasNote = (root: string, note: CanvasNoteRequest) => canvasRpc<EditResult>('new', root, note, () => Library.createCanvasNote(root, note))
export const workspaceInfo = (root: string, s: AbortSignal) => canvasRpc<Workspace>('workspace', root, {}, () => Library.workspace.with({signal: s})(root), s)
export const viewPaths = (root: string, view: ViewRequest, s: AbortSignal) => canvasRpc<string[]>('view-paths', root, view, () => Library.viewPaths.with({signal: s})(root, view), s)
export const saveSharedView = (root: string, view: ViewRule) =>
  native ? Library.saveSharedView(root, view) : webPost<ViewRule[]>('views', {root, view})
export const deleteSharedView = (root: string, name: string) =>
  native ? Library.deleteSharedView(root, name) : webPost<ViewRule[]>('views/delete', {root, name})
export const workflowApi = {
  followUp: (req: WorkflowFollowUpRequest) => native ? Library.workflowFollowUp(req)
    : webPost<WorkflowFollowUpState>('workflows/follow-up', req, undefined, !!req.content),
  load: (root: string, signal: AbortSignal) => native ? Library.workflows.with({signal})(root)
    : request<WorkflowView>('/api/workflows?' + new URLSearchParams({root}), {signal}),
  save: (req: WorkflowSave) => native ? Library.saveWorkflows(req)
    : request<WorkflowView>('/api/workflows', {method: 'PUT', headers: {'Content-Type': 'application/json', 'X-Wuwei-Request': '1'}, body: JSON.stringify(req)}),
  simulate: (req: WorkflowSimulation) => native ? Library.simulateWorkflow(req) : webPost<WorkflowPlan>('workflows/simulate', req),
  run: (req: WorkflowRunRequest) => native ? Library.runWorkflow(req) : webPost<WorkflowPlan>('workflows/run', req),
  setAcknowledged: (req: WorkflowReviewRequest) => native ? Library.setWorkflowAcknowledged(req) : webPost<WorkflowView>('workflows/review', req),
  setPaused: (req: WorkflowPauseRequest) => native ? Library.setWorkflowPaused(req) : webPost<WorkflowView>('workflows/pause', req),
}
export const inspectSchema = (root: string, s: AbortSignal) => canvasRpc<SchemaOverview>('schema', root, {}, () => Library.inspectSchema.with({signal: s})(root), s)
export const explainNoteSchema = (root: string, path: string, s: AbortSignal) => canvasRpc<NoteSchemaExplanation>('explain', root, {path}, () => Library.explainNote.with({signal: s})(root, path), s)
export const lintDocument = (root: string, note: LintRequest, s: AbortSignal) => canvasRpc<LintIssue[]>('lint', root, note, () => Library.lintVault.with({signal: s})(root, note), s)
export const uploadAsset = (root: string, folder: string, name: string, data: string) => canvasRpc<string>('upload', root, {folder, name, data}, () => Library.saveAsset(root, folder, name, data))
export const readAsset = (root: string, origin: string, target: string, wiki: boolean, s: AbortSignal) => canvasRpc<string>('asset', root, {origin, target, wiki}, () => Library.readAsset.with({signal: s})(root, origin, target, wiki), s)

export const agentApi = {
  capabilityCatalog: (kind: 'mcp' | 'skill', machine = '') => {
    if (native && !machine) return Agent.capabilityCatalog(kind)
    const query = new URLSearchParams({kind})
    if (machine) query.set('machine', machine)
    return request<Record<string, CapabilityCatalog>>('/api/agent/capabilities?' + query)
  },
  herdrModels: (provider: string) => native ? Agent.herdrModels(provider) : request<ModelChoice[]>('/api/agent/herdr/models?' + new URLSearchParams({provider})),
  providers: () => (native ? (Agent.providers() as Promise<AgentProvider[]>) : request<AgentProvider[]>('/api/agent/providers')),
  config: () => (native ? Agent.config() : request<Config>('/api/agent/config')),
  saveConfig: async (cfg: Config) => {
    await (native ? Agent.saveConfig(cfg) : webPost<void>('agent/config', cfg))
  },
  mcpInfo: () => (native ? Agent.mcpInfo() : request<MCPInfo | null>('/api/mcp')),
  start: async (req: AgentStartRequest) => {
    if (req.group_id) await workspaceSync
    return native ? (Agent.start(req as StartRequest) as Promise<AgentSessionInfo>) : webPost<AgentSessionInfo>('agent/start', req)
  },
  prompt: async (req: AgentPromptRequest) => {
    if (req.group_id) await workspaceSync
    const model = req.model ?? selectedModel(req.vault_root || '', req.provider || '')
    const prompt = model && !req.terminal ? {...req, model} : req
    await (native ? Agent.prompt(prompt as PromptRequest) : webPost('agent/prompt', prompt))
  },
  cancel: async (card_id: string, turn_id: string) => {
    await (native ? Agent.cancel(card_id, turn_id) : webPost('agent/cancel', {card_id, turn_id}))
  },
  close: async (card_id: string) => {
    await (native ? Agent.close(card_id) : webPost('agent/close', {card_id}))
  },
  herdr: (root: string, group = '') => (native ? Agent.herdr(root, group) : request<HerdrInfo>('/api/agent/herdr?' + new URLSearchParams({root, group}))),
  usage: (signal?: AbortSignal) => (native ? Agent.usage.with({signal})() : request<AgentUsageSnapshot>('/api/agent/usage', {signal})),
  externalHerdr: (root: string, group = '') => (native ? Agent.externalHerdr(root, group) : request<HerdrTerminal[]>('/api/agent/herdr/external?' + new URLSearchParams({root, group}))),
  bindHerdr: (req: BindHerdrRequest) => (native ? Agent.bindHerdr(req) : webPost<HerdrTerminal>('agent/herdr/bind', req)),
  unbindHerdr: async (terminal: string) => {
    await (native ? Agent.unbindHerdr(terminal) : webPost('agent/herdr/unbind', {terminal}))
  },
  watchHerdr: (req: HerdrWatchRequest, signal?: AbortSignal) => (native ? Agent.watchHerdr.with({signal})(req) : webPost<HerdrFrame>('agent/herdr/watch', req, signal)),
  spawnHerdr: async (req: SpawnHerdrRequest) => {
    await workspaceSync
    return native ? Agent.spawnHerdr(req) : webPost<HerdrTerminal>('agent/herdr/spawn', req)
  },
  killIdleHerdr: (req: KillIdleHerdrRequest) => native ? Agent.killIdleHerdr(req) : webPost<boolean>('agent/herdr/kill-idle', req),
  killHerdr: async (terminal: string) => {
    await (native ? Agent.killHerdr(terminal) : webPost('agent/herdr/kill', {terminal}))
  },
  addHerdrMachine: (req: AddMachineRequest) => (native ? Agent.addHerdrMachine(req) : webPost<HerdrMachine>('agent/herdr/machine/add', req)),
  connectHerdrMachine: (name: string) => (native ? Agent.connectHerdrMachine(name) : webPost<HerdrMachine>('agent/herdr/machine/connect', {name})),
  removeHerdrMachine: async (name: string) => {
    await (native ? Agent.removeHerdrMachine(name) : webPost('agent/herdr/machine/remove', {name}))
  },
  focusHerdr: async (terminal: string, mode: 'focus' | 'peek') => {
    await (native ? Agent.focusHerdr(terminal, mode) : webPost('agent/herdr/focus', {terminal, mode}))
  },
  sendHerdrKeys: async (terminal: string, keys: string[]) => {
    await (native ? Agent.sendHerdrKeys(terminal, keys) : webPost('agent/herdr/keys', {terminal, keys}))
  },
}

export const gitApi = {
  status: (signal?: AbortSignal) => (native ? Desktop.gitStatus.with({signal})() : request<GitStatus>('/api/git/status', {signal})),
  diff: (signal?: AbortSignal) => (native ? Desktop.gitDiff.with({signal})() : request<GitDiffResult>('/api/git/diff', {signal})),
  pull: () => (native ? Desktop.gitPull() : webPost<GitActionResult>('git/pull', {})),
  commit: (message: string, files: string[] = []) => (native ? Desktop.gitCommit(message, files) : webPost<GitActionResult>('git/commit', {message, files})),
  push: () => (native ? Desktop.gitPush() : webPost<GitActionResult>('git/push', {})),
}

let sharedES: EventSource | null = null
const agentSubs = new Set<(ev: AgentStreamEvent) => void>()
const indexSubs = new Set<(ev: IndexEvent) => void>()
const herdrSubs = new Set<() => void>()
const workspaceSubs = new Set<(ev: WorkspaceGroupEvent) => void>()

function ensureWebSSE() {
  if (typeof EventSource === 'undefined') return
  if (sharedES?.readyState === EventSource.CLOSED) sharedES = null
  if (sharedES) return
  const es = (sharedES = new EventSource(WUWEI_API_ORIGIN + '/api/events'))
  es.addEventListener('agent', (e) => { try { const d = JSON.parse((e as MessageEvent).data); agentSubs.forEach((fn) => fn(d)) } catch {} })
  const onIndex = (e: MessageEvent) => { try { const d = JSON.parse(e.data); indexSubs.forEach((fn) => fn(d)) } catch {} }
  es.addEventListener('index', onIndex)
  es.addEventListener('index_error', onIndex)
  es.addEventListener('herdr', () => { herdrSubs.forEach((fn) => fn()) })
  es.addEventListener('workspace', (e) => { try { const d = JSON.parse((e as MessageEvent).data); workspaceSubs.forEach((fn) => fn(d)) } catch {} })
  es.onmessage = (e) => {
    try { const d = JSON.parse(e.data); if (d?.card_id) agentSubs.forEach((fn) => fn(d)); else if (d?.root !== undefined) indexSubs.forEach((fn) => fn(d)) } catch {}
  }
}
// An initial 409 before a vault opens permanently closes the browser's EventSource.
export function reconnectEvents() {
  if (native || !sharedES) return
  sharedES.close()
  sharedES = null
  ensureWebSSE()
}
const releaseWebSSE = () => {
  if (!agentSubs.size && !indexSubs.size && !herdrSubs.size && !workspaceSubs.size && sharedES) {
    sharedES.close(); sharedES = null
  }
}

export interface WorkspaceGroupEvent {
  root: string
  action?: string
  name?: string
  new_name?: string
  color?: number
  focus?: string
  paths?: string[]
  hops?: {from: string; to: string}[]
  replace?: boolean
  include_pinned?: boolean
}

export interface WorkspaceStateSync {
  available: boolean
  root: string
  selected_group: string
  groups: {
    id: string
    name: string
    color: number
    selected: boolean
    active_note: string
    cards: {path: string; pinned: boolean; minimized: boolean}[]
  }[]
  machines?: HerdrMachine[]
  terminals?: WorkspaceTerminalSnapshot[]
}

// Preserve publication order even when a previous bridge call is still in flight.
let workspaceSync = Promise.resolve()
let lastSnapshot = '', lastPublication = 0
export function syncWorkspaceState(snap: WorkspaceStateSync): Promise<void> {
  // Card dragging changes geometry on every frame, but not the context.
  const snapshot = JSON.stringify(snap), now = performance.now()
  if (snapshot === lastSnapshot && now - lastPublication < 10000) return workspaceSync
  lastSnapshot = snapshot
  lastPublication = now
  workspaceSync = workspaceSync.catch(() => {}).then(() =>
    native ? Desktop.syncWorkspaceState(snap) : webPost<void>('workspace/state', snap))
  void workspaceSync.catch(() => { if (snapshot === lastSnapshot) lastSnapshot = '' })
  return workspaceSync
}
export const consumeWorkspaceActions = (): Promise<WorkspaceGroupEvent[]> =>
  native ? Desktop.consumeWorkspaceActions() : request<WorkspaceGroupEvent[]>('/api/workspace/actions').catch(() => [])
export function onWorkspaceAction(fn: (ev: WorkspaceGroupEvent) => void) {
  if (native) return events.wuweiWorkspace.on(fn)
  workspaceSubs.add(fn); ensureWebSSE(); return () => { workspaceSubs.delete(fn); releaseWebSSE() }
}

export const onMenuCommand = (fn: (cmd: string) => void) => (native ? events.wuweiCommand.on(fn) : undefined)
export function onAgentEvent(fn: (ev: AgentStreamEvent) => void) {
  if (native) return events.wuweiAgent.on(fn as (ev: Event) => void)
  agentSubs.add(fn); ensureWebSSE(); return () => { agentSubs.delete(fn); releaseWebSSE() }
}
export function onHerdrEvent(fn: () => void) {
  if (native) return events.wuweiHerdr.on(() => fn())
  herdrSubs.add(fn); ensureWebSSE(); return () => { herdrSubs.delete(fn); releaseWebSSE() }
}
export function onIndexEvent(fn: (ev: IndexEvent) => void) {
  if (native) return events.wuweiIndex.on(fn)
  indexSubs.add(fn); ensureWebSSE(); return () => { indexSubs.delete(fn); releaseWebSSE() }
}
