import {isMyGo} from 'mygo-runtime'
import {Desktop, Library, events, type QueryRequest} from './mygo'

declare const LEAF_API_ORIGIN: string

// Choose the transport once. A failed desktop call must never reach a Web server.
export const native = isMyGo()

export function onMenuCommand(listener: (command: string) => void) {
  if (native) return events.leafCommand.on(listener)
}

export interface Status {
  root: string
  name: string
  indexing: boolean
  revision: number
  error?: string
  watchError?: string
  vectors: {enabled: boolean; indexed: number; total: number; busy: boolean; error?: string}
}
export type {QueryItem as SearchItem} from './mygo'
export interface NoteLink {
  kind: string
  raw: string
  target?: string
  status: string
  fragment?: string
  fragmentStatus?: string
  targetLine?: number
}
export interface Document {
  content_hash: string
  entity?: string
  path: string
  title: string
  content: string
  links?: NoteLink[]
  headings?: {text: string; level: number; line: number}[]
}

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

export function post<T = unknown>(
  action: 'reindex' | 'vectors' | 'query',
  data: QueryRequest = {},
  signal?: AbortSignal
): Promise<T> {
  if (!native) return webPost<T>(action, data, signal)
  if (action === 'query') return Library.query.with({signal})(data) as Promise<T>
  return Library[action].with({signal})() as Promise<T>
}

export async function openFolder(root: string, signal?: AbortSignal) {
  if (native) return Desktop.chooseFolder.with({signal})()
  const opened = await webPost<{root: string}>('library', {root}, signal)
  return opened.root
}

export function webPost<T>(action: string, data: object, signal?: AbortSignal) {
  return request<T>('/api/' + action, {
    method: 'POST',
    headers: {'Content-Type': 'application/json', 'X-Leaf-Request': '1'},
    body: JSON.stringify(data),
    signal,
  })
}

async function request<T>(path: string, options: RequestInit): Promise<T> {
  const response = await fetch(LEAF_API_ORIGIN + path, options)
  if (!response.ok) throw Error(await failure(response))
  return response.json() as Promise<T>
}

async function failure(response: Response) {
  try {
    const detail = await response.json()
    if (detail.issues?.length)
      return detail.issues
        .map((i: {path: string; line: number; message: string}) => i.path + ' · ' + i.line + ' · ' + i.message)
        .join('\n')
    if (typeof detail.error === 'string') return detail.error
    if (typeof detail.message === 'string') return detail.message
  } catch {
    /* HTTP status remains available for non-JSON errors. */
  }
  return '请求失败（HTTP ' + response.status + '）'
}
export function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error)
}

export function editDocument(root: string, note: import('./mygo').EditRequest) {
  return native ? Library.editNote(root, note) : webPost<import('./mygo').SaveResult>('canvas/edit', {root, note})
}
export function createDocument(root: string, note: import('./mygo').CreateRequest) {
  return native ? Library.createNote(root, note) : webPost<import('./mygo').EditResult>('canvas/create', {root, note})
}

export function workspaceInfo(root: string, signal: AbortSignal) {
  return native
    ? Library.workspace.with({signal})(root)
    : webPost<import('./mygo').Workspace>('canvas/workspace', {root, note: {}}, signal)
}

export function viewPaths(root: string, view: import('./mygo').ViewRequest, signal: AbortSignal) {
  return native
    ? Library.viewPaths.with({signal})(root, view)
    : webPost<string[]>('canvas/view-paths', {root, note: view}, signal)
}

export function inspectSchema(root: string, signal: AbortSignal) {
  return native
    ? Library.inspectSchema.with({signal})(root)
    : webPost<import('./mygo').SchemaOverview>('canvas/schema', {root, note: {}}, signal)
}

export function explainNoteSchema(root: string, path: string, signal: AbortSignal) {
  return native
    ? Library.explainNote.with({signal})(root, path)
    : webPost<import('./mygo').NoteSchemaExplanation>('canvas/explain', {root, note: {path}}, signal)
}

export function createCanvasNote(root: string, note: import('./mygo').CanvasNoteRequest) {
  return native
    ? Library.createCanvasNote(root, note)
    : webPost<import('./mygo').EditResult>('canvas/new', {root, note})
}

export function lintDocument(root: string, note: import('./mygo').LintRequest, signal: AbortSignal) {
  return native
    ? Library.lintVault.with({signal})(root, note)
    : webPost<import('./mygo').LintIssue[]>('canvas/lint', {root, note}, signal)
}

export function uploadAsset(root: string, folder: string, name: string, data: string) {
  return native
    ? Library.saveAsset(root, folder, name, data)
    : webPost<string>('canvas/upload', {root, note: {folder, name, data}})
}

export function readAsset(root: string, origin: string, target: string, wiki: boolean, signal: AbortSignal) {
  return native
    ? Library.readAsset.with({signal})(root, origin, target, wiki)
    : webPost<string>('canvas/asset', {root, note: {origin, target, wiki}}, signal)
}
