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

export async function api<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(path,{signal,headers:{Accept:'application/json'}})
  if (!response.ok) throw Error(await failure(response))
  return response.json() as Promise<T>
}

export async function post(action:'reindex'|'vectors'|'library', data: Record<string,string> = {}) {
  const response = await fetch('/api/'+action,{method:'POST',headers:{'Content-Type':'application/json','X-Leaf-Request':'1'},body:JSON.stringify(data)})
  if (!response.ok) throw Error(await failure(response))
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
