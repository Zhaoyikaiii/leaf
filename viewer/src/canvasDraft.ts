import {tr} from './i18n.ts'
import type {Document} from './api'
import type {EditConflict, LintIssue, SaveResult} from './mygo'

type Recovery = {content: string; hash: string}
interface Snapshot {
  doc?: Document; dirty: boolean; busy: boolean; uploads: number
  conflict?: EditConflict; recover?: Recovery; loadError?: string; error?: string; issues?: LintIssue[]
}
interface Services {
  read: (path: string, signal: AbortSignal) => Promise<Document>
  write: (path: string, content: string, hash: string) => Promise<SaveResult>
  copy: (path: string, content: string) => Promise<string>
  lint: (path: string, content: string, signal: AbortSignal) => Promise<LintIssue[]>
  delay: () => number; refresh: () => void; report: (message: string) => void
}
const msg = (e: unknown) => (e instanceof Error ? e.message : String(e))

export function canvasDrafts(root: string, services: Services) {
  const sessions = new Map<string, CanvasDraft>()
  const get = (path: string) => {
    let s = sessions.get(path)
    if (!s) sessions.set(path, (s = createSession(root, path, services, () => sessions.delete(path))))
    return s
  }
  const unsaved = () => {
    for (const [p, s] of sessions) if (s.pending()) return p
    return undefined
  }
  async function sourceHash(path: string) {
    const src = sessions.get(path)
    if (src) {
      await src.save()
      if (src.pending()) throw Error(tr('请先在源卡片中处理未保存的修改或冲突'))
      const doc = src.snapshot().doc
      if (doc) return doc.content_hash
    }
    const disk = await services.read(path, new AbortController().signal)
    if (sessions.get(path)?.pending()) throw Error(tr('请先在源卡片中处理未保存的修改或冲突'))
    return disk.content_hash
  }
  return {get, unsaved, sourceHash, reloadOpen: (path: string) => sessions.get(path)?.load()}
}

export type CanvasDraft = ReturnType<typeof createSession>
function createSession(root: string, path: string, services: Services, release: () => void) {
  const cache = 'wuwei.draft.v1.' + JSON.stringify([root, path]), listeners = new Set<() => void>()
  let base: Document | undefined, revision: number | undefined, released = false
  let state: Snapshot = {dirty: false, busy: false, uploads: 0}, writing: Promise<void> | undefined
  let loading: AbortController | undefined, checking: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined, lintTimer: ReturnType<typeof setTimeout> | undefined
  const pending = () => !!(state.dirty || state.busy || state.uploads || state.recover || state.conflict)

  const collect = () => {
    if (released || listeners.size || pending()) return
    released = true; loading?.abort(); checking?.abort(); clearTimeout(timer); clearTimeout(lintTimer); release()
  }
  const publish = (patch: Partial<Snapshot>) => {
    state = {...state, ...patch}; state.dirty = state.doc?.content !== base?.content
    for (const fn of listeners) fn()
    if (!listeners.size && (state.error || state.conflict)) services.report(tr('有未处理的修改 · {0}', path))
    collect()
  }
  const cacheDraft = () => {
    if (state.recover || !base || !state.doc) return
    try {
      state.dirty || state.busy || state.conflict
        ? localStorage.setItem(cache, JSON.stringify({content: state.doc.content, hash: state.conflict ? '' : base.content_hash}))
        : localStorage.removeItem(cache)
    } catch { services.report(tr('本地草稿空间不足，关闭前请确认已保存到磁盘')) }
  }
  const recovery = (doc: Document) => {
    try {
      const s = JSON.parse(localStorage.getItem(cache) || 'null') as Recovery | null
      if (s && typeof s.content === 'string' && s.content !== doc.content) return s
    } catch {}
    return undefined
  }
  const check = () => {
    clearTimeout(lintTimer); checking?.abort()
    const doc = state.doc
    if (!doc || !listeners.size) return
    const ctl = (checking = new AbortController())
    lintTimer = setTimeout(async () => {
      try { const issues = await services.lint(path, doc.content, ctl.signal); if (!ctl.signal.aborted) publish({issues: issues.filter((i) => i.path === path)}) }
      catch (e) { if (!ctl.signal.aborted) services.report(tr('校验失败 · {0}', msg(e))) }
    }, 750)
  }
  const conflictWith = (disk: Document, proposed: string): EditConflict => {
    const cur = disk.content.split('\n'), next = proposed.split('\n'); let i = 0
    while (i < cur.length && cur[i] === next[i]) i++
    return {path, content_hash: disk.content_hash, current_content: disk.content, difference: {start_line: i + 1, current: cur.slice(i).join('\n'), proposed: next.slice(i).join('\n')}}
  }
  const schedule = () => {
    clearTimeout(timer)
    if (state.dirty && !state.busy && !state.error && !state.conflict && !state.recover) timer = setTimeout(() => void save(), services.delay())
  }
  const reset = (doc: Document) => {
    clearTimeout(timer); base = doc
    publish({doc, recover: undefined, conflict: undefined, error: '', issues: undefined}); cacheDraft(); check()
  }
  const replace = (content: string) => {
    if (state.recover || !state.doc || state.doc.content === content) return
    publish({doc: {...state.doc, content}, error: '', issues: undefined}); cacheDraft(); schedule(); check()
  }
  async function load(next?: number) {
    if (next !== undefined && next === revision) return
    revision = next; loading?.abort()
    const ctl = (loading = new AbortController())
    try {
      const doc = await services.read(path, ctl.signal)
      if (ctl.signal.aborted || state.busy) return
      if (!base || state.recover || !pending()) {
        const rec = state.recover ?? (!base ? recovery(doc) : undefined)
        base = doc; publish({doc, loadError: '', recover: rec?.content === doc.content ? undefined : rec}); cacheDraft()
      } else if (doc.content_hash === base.content_hash) {
        base = doc; publish({doc: {...doc, content: state.doc!.content}, loadError: ''})
      } else if (doc.content === state.doc?.content) reset(doc)
      else { clearTimeout(timer); publish({conflict: conflictWith(doc, state.doc!.content), loadError: ''}) }
    } catch (e) { if (!ctl.signal.aborted) publish({loadError: msg(e)}) }
  }
  function recover(restore: boolean) {
    const saved = state.recover
    if (!saved || !base) return
    if (!restore) return reset(base)
    publish({recover: undefined, conflict: saved.hash === base.content_hash ? undefined : conflictWith(base, saved.content)}); replace(saved.content)
  }
  function discard() {
    if (!base || state.busy) return
    const disk = state.conflict
    reset(disk ? {...base, content: disk.current_content, content_hash: disk.content_hash} : base)
    if (disk) services.refresh()
  }
  async function write(expected: string, copy: boolean) {
    const content = state.doc!.content
    loading?.abort(); clearTimeout(timer); publish({busy: true, error: ''})
    try {
      if (copy) {
        await services.copy(path, content)
        if (content === state.doc!.content) { const d = state.conflict; reset(d ? {...base!, content: d.current_content, content_hash: d.content_hash} : base!) }
      } else {
        const res = await services.write(path, content, expected)
        if (res.conflict) return publish({conflict: res.conflict})
        base = {...base!, content, content_hash: res.content_hash}
        publish({doc: {...base, content: state.doc!.content}, conflict: undefined})
      }
      services.refresh()
    } catch (e) { publish({error: msg(e)}) }
    finally { publish({busy: false}); cacheDraft(); schedule() }
  }
  async function save(action: 'save' | 'overwrite' | 'copy' = 'save') {
    if (writing) await writing
    if (!base || state.busy || state.recover || (!state.dirty && !state.conflict) || (state.conflict && action === 'save')) return
    writing = write(state.conflict?.content_hash ?? base.content_hash, action === 'copy')
    await writing; writing = undefined
  }
  return {
    subscribe: (fn: () => void) => { listeners.add(fn); return () => { listeners.delete(fn); queueMicrotask(collect) } },
    snapshot: () => state, pending, load, replace, save, recover, discard, check,
    uploading: (delta: number) => publish({uploads: state.uploads + delta}),
  }
}
