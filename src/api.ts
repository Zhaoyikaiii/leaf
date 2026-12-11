declare const LEAF_API_ORIGIN: string

export interface Status {
  root: string
  name: string
  indexing: boolean
  revision: number
  error?: string
  vectors: {enabled: boolean; indexed: number; total: number; busy: boolean; error?: string}
}
export interface SearchItem {path: string; title: string; snippet: string; score?: number}
export interface NoteLink {kind:string; raw:string; target?:string; status:string; fragment?:string; fragmentStatus?:string; targetLine?:number}
export interface Document {path:string; title:string; content:string; links?:NoteLink[]; headings?:{text:string;level:number;line:number}[]}

export function api<T>(path: string, signal?: AbortSignal): Promise<T> {
  return request<T>(path, {signal})
}

export function post<T = unknown>(action: 'reindex' | 'vectors' | 'library' | 'query', data: object = {}, signal?: AbortSignal): Promise<T> {
  return request<T>('/api/'+action, {
    method:'POST',
    headers:{'Content-Type':'application/json','X-Leaf-Request':'1'},
    body:JSON.stringify(data),
    signal
  })
}

async function request<T>(path: string, options: RequestInit): Promise<T> {
  const response = await fetch(LEAF_API_ORIGIN+path, options)
  if (!response.ok) throw Error(await failure(response))
  return response.json() as Promise<T>
}

async function failure(response: Response) {
  try {
    const detail = await response.json()
    if (typeof detail.error === 'string') return detail.error
    if (typeof detail.message === 'string') return detail.message
  } catch { /* HTTP status remains available for non-JSON errors. */ }
  return '请求失败（HTTP '+response.status+'）'
}
export function errorText(error: unknown) { return error instanceof Error ? error.message : String(error) }
