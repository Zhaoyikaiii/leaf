import {isMyGo} from 'mygo-runtime'
import {
  Agent, Desktop, Library, events,
  type CanvasNoteRequest, type Config, type CreateRequest, type EditRequest, type EditResult,
  type Event, type HerdrFrame, type HerdrTerminal, type HerdrWatchRequest, type IndexEvent, type LintIssue, type LintRequest, type NoteSchemaExplanation,
  type PromptRequest, type ProviderInfo, type ProxyInfo, type QueryRequest, type SaveResult,
  type SchemaOverview, type SessionInfo, type StartRequest, type ViewRequest, type Workspace,
} from './mygo'

declare const LEAF_API_ORIGIN: string
export const native = isMyGo()

export type AgentRuntime = 'acp' | 'herdr' | (string & {})
export type {HerdrTerminal}
export interface HerdrInfo { available: boolean; app_available: boolean; core_name?: string; summary?: string; terminals?: HerdrTerminal[] }
export type AgentProvider = Omit<ProviderInfo, 'runtime'> & {runtime?: AgentRuntime}
export type AgentStartRequest = Omit<StartRequest, 'terminal'> & {terminal?: string}
export type AgentPromptRequest = Omit<PromptRequest, 'terminal'> & {terminal?: string}
export type AgentSessionInfo = Omit<SessionInfo, 'runtime' | 'terminal'> & {runtime?: AgentRuntime; terminal?: string}
export type AgentStreamEvent = Omit<Event, 'runtime' | 'terminal'> & {runtime?: AgentRuntime; terminal?: string}

export interface Status {
  root: string; name: string; indexing: boolean; revision: number; error?: string; watchError?: string
  vectors: {enabled: boolean; indexed: number; total: number; busy: boolean; error?: string}
}
export type {QueryItem as SearchItem} from './mygo'
export interface NoteLink { kind: string; raw: string; target?: string; status: string; fragment?: string; fragmentStatus?: string; targetLine?: number }
export interface Document { content_hash: string; entity?: string; path: string; title: string; content: string; links?: NoteLink[]; headings?: {text: string; level: number; line: number}[] }

export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const copyText = async (text: string) => { if (native) return Desktop.copyPath(text); await navigator.clipboard.writeText(text) }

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
  return `请求失败（HTTP ${res.status}）`
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetch(LEAF_API_ORIGIN + path, options)
  if (!res.ok) throw Error(await failure(res))
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const webPost = <T>(action: string, data: object, signal?: AbortSignal) =>
  request<T>('/api/' + action, {method: 'POST', headers: {'Content-Type': 'application/json', 'X-Leaf-Request': '1'}, body: JSON.stringify(data), signal})

export function api<T>(path: string, signal?: AbortSignal): Promise<T> {
  if (!native) return request<T>(path, {signal})
  if (path === '/api/status') return Library.status.with({signal})() as Promise<T>
  if (path === '/api/graph') return Library.graph.with({signal})() as Promise<T>
  if (path.startsWith('/api/note?')) {
    const note = new URLSearchParams(path.slice('/api/note?'.length)).get('path')
    if (note) return Library.note.with({signal})(note) as Promise<T>
  }
  return Promise.reject(new Error('不支持的读取请求'))
}

export const post = <T = unknown>(action: 'reindex' | 'vectors' | 'query', data: QueryRequest = {}, signal?: AbortSignal): Promise<T> =>
  !native ? webPost<T>(action, data, signal) : ((action === 'query' ? Library.query.with({signal})(data) : Library[action].with({signal})()) as Promise<T>)

export const openFolder = async (root: string, signal?: AbortSignal) =>
  native ? Desktop.chooseFolder.with({signal})() : (await webPost<{root: string}>('library', {root}, signal)).root

const canvasRpc = <T>(ep: string, root: string, note: object, desktopCall: () => Promise<T>, signal?: AbortSignal) =>
  native ? desktopCall() : webPost<T>('canvas/' + ep, {root, note}, signal)

export const editDocument = (root: string, note: EditRequest) => canvasRpc<SaveResult>('edit', root, note, () => Library.editNote(root, note))
export const createDocument = (root: string, note: CreateRequest) => canvasRpc<EditResult>('create', root, note, () => Library.createNote(root, note))
export const createCanvasNote = (root: string, note: CanvasNoteRequest) => canvasRpc<EditResult>('new', root, note, () => Library.createCanvasNote(root, note))
export const workspaceInfo = (root: string, s: AbortSignal) => canvasRpc<Workspace>('workspace', root, {}, () => Library.workspace.with({signal: s})(root), s)
export const viewPaths = (root: string, view: ViewRequest, s: AbortSignal) => canvasRpc<string[]>('view-paths', root, view, () => Library.viewPaths.with({signal: s})(root, view), s)
export const inspectSchema = (root: string, s: AbortSignal) => canvasRpc<SchemaOverview>('schema', root, {}, () => Library.inspectSchema.with({signal: s})(root), s)
export const explainNoteSchema = (root: string, path: string, s: AbortSignal) => canvasRpc<NoteSchemaExplanation>('explain', root, {path}, () => Library.explainNote.with({signal: s})(root, path), s)
export const lintDocument = (root: string, note: LintRequest, s: AbortSignal) => canvasRpc<LintIssue[]>('lint', root, note, () => Library.lintVault.with({signal: s})(root, note), s)
export const uploadAsset = (root: string, folder: string, name: string, data: string) => canvasRpc<string>('upload', root, {folder, name, data}, () => Library.saveAsset(root, folder, name, data))
export const readAsset = (root: string, origin: string, target: string, wiki: boolean, s: AbortSignal) => canvasRpc<string>('asset', root, {origin, target, wiki}, () => Library.readAsset.with({signal: s})(root, origin, target, wiki), s)

const extAgent = Agent as unknown as Record<string, ((...args: unknown[]) => Promise<unknown>) | undefined>
const callExt = <T>(name: string, args: unknown[], fallback?: T): Promise<T> =>
  extAgent[name] ? (extAgent[name]!(...args) as Promise<T>) : fallback !== undefined ? Promise.resolve(fallback) : Promise.reject(Error('当前环境不支持 ' + name))

export const agentApi = {
  providers: () => (native ? (Agent.providers() as Promise<AgentProvider[]>) : request<AgentProvider[]>('/api/agent/providers')),
  proxy: () => (native ? Agent.proxy() : request<ProxyInfo>('/api/agent/proxy')),
  config: () => (native ? Agent.config() : request<Config>('/api/agent/config')),
  saveConfig: (cfg: Config) => (native ? Agent.saveConfig(cfg) : webPost<void>('agent/config', cfg)),
  start: (req: AgentStartRequest) => (native ? (Agent.start(req as StartRequest) as Promise<AgentSessionInfo>) : webPost<AgentSessionInfo>('agent/start', req)),
  prompt: (req: AgentPromptRequest) => (native ? Agent.prompt(req as PromptRequest) : webPost<void>('agent/prompt', req)),
  cancel: (card_id: string, turn_id: string) => (native ? Agent.cancel(card_id, turn_id) : webPost<void>('agent/cancel', {card_id, turn_id})),
  setPolicy: (card_id: string, policy: string) => (native ? Agent.setPolicy(card_id, policy) : webPost<void>('agent/policy', {card_id, policy})),
  respondPermission: (request_id: string, option_id: string) => (native ? Agent.respondPermission(request_id, option_id) : webPost<void>('agent/permission', {request_id, option_id})),
  close: (card_id: string) => (native ? Agent.close(card_id) : webPost<void>('agent/close', {card_id})),
  herdr: (root: string) => (native ? callExt<HerdrInfo>('herdr', [root], {available: false, app_available: false}) : request<HerdrInfo>('/api/agent/herdr?' + new URLSearchParams({root}))),
  watchHerdr: (req: HerdrWatchRequest, signal?: AbortSignal) => native ? Agent.watchHerdr.with({signal})(req) : webPost<HerdrFrame>('agent/herdr/watch', req, signal),
  focusHerdr: (terminal: string, mode: 'focus' | 'peek') => (native ? callExt<void>('focusHerdr', [terminal, mode]) : webPost<void>('agent/herdr/focus', {terminal, mode})),
  sendHerdrKeys: (terminal: string, keys: string[]) => (native ? callExt<void>('sendHerdrKeys', [terminal, keys]) : webPost<void>('agent/herdr/keys', {terminal, keys})),
}

let sharedES: EventSource | null = null
const agentSubs = new Set<(ev: AgentStreamEvent) => void>(), indexSubs = new Set<(ev: IndexEvent) => void>()
function ensureWebSSE() {
  if (sharedES || typeof EventSource === 'undefined') return
  const es = (sharedES = new EventSource(LEAF_API_ORIGIN + '/api/events'))
  es.addEventListener('agent', (e) => { try { const d = JSON.parse((e as MessageEvent).data); agentSubs.forEach((fn) => fn(d)) } catch {} })
  es.addEventListener('index', (e) => { try { const d = JSON.parse((e as MessageEvent).data); indexSubs.forEach((fn) => fn(d)) } catch {} })
  es.onmessage = (e) => {
    try { const d = JSON.parse(e.data); if (d?.card_id) agentSubs.forEach((fn) => fn(d)); else if (d?.root !== undefined) indexSubs.forEach((fn) => fn(d)) } catch {}
  }
}
const releaseWebSSE = () => { if (!agentSubs.size && !indexSubs.size && sharedES) { sharedES.close(); sharedES = null } }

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
}

const extDesktop = Desktop as unknown as {
  consumeWorkspaceActions?: () => Promise<WorkspaceGroupEvent[]>
  syncWorkspaceState?: (snap: WorkspaceStateSync) => Promise<void>
}
const extEvents = events as unknown as {leafWorkspace?: {on: (fn: (ev: WorkspaceGroupEvent) => void) => () => void}}

export const syncWorkspaceState = (snap: WorkspaceStateSync): Promise<void> =>
  native && extDesktop.syncWorkspaceState ? extDesktop.syncWorkspaceState(snap) : Promise.resolve()
export const consumeWorkspaceActions = (): Promise<WorkspaceGroupEvent[]> =>
  native && extDesktop.consumeWorkspaceActions ? extDesktop.consumeWorkspaceActions() : Promise.resolve([])
export const onWorkspaceAction = (fn: (ev: WorkspaceGroupEvent) => void) =>
  native && extEvents.leafWorkspace ? extEvents.leafWorkspace.on(fn) : undefined

export const onMenuCommand = (fn: (cmd: string) => void) => (native ? events.leafCommand.on(fn) : undefined)
export function onAgentEvent(fn: (ev: AgentStreamEvent) => void) {
  if (native) return events.leafAgent.on(fn as (ev: Event) => void)
  agentSubs.add(fn); ensureWebSSE(); return () => { agentSubs.delete(fn); releaseWebSSE() }
}
export function onIndexEvent(fn: (ev: IndexEvent) => void) {
  if (native) return events.leafIndex.on(fn)
  indexSubs.add(fn); ensureWebSSE(); return () => { indexSubs.delete(fn); releaseWebSSE() }
}
