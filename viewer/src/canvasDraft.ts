import type {Document} from './api'
import type {EditConflict, LintIssue, SaveResult} from './mygo'

type Recovery = {content: string; hash: string}
interface Snapshot {
  doc?: Document
  dirty: boolean
  busy: boolean
  uploads: number
  conflict?: EditConflict
  recover?: Recovery
  loadError?: string
  error?: string
  issues?: LintIssue[]
}
interface Services {
  read: (path: string, signal: AbortSignal) => Promise<Document>
  write: (path: string, content: string, hash: string) => Promise<SaveResult>
  copy: (path: string, content: string) => Promise<string>
  lint: (path: string, content: string, signal: AbortSignal) => Promise<LintIssue[]>
  delay: () => number
  refresh: () => void
  report: (message: string) => void
}
const message = (e: unknown) => (e instanceof Error ? e.message : String(e))

// One queue per vault and path, shared by all cards (including other groups).
// A queue outlives its last subscriber only while it has work or unresolved edits.
export function canvasDrafts(root: string, services: Services) {
  const sessions = new Map<string, CanvasDraft>()
  function get(path: string) {
    let session = sessions.get(path)
    if (!session) {
      session = createSession(root, path, services, () => sessions.delete(path))
      sessions.set(path, session)
    }
    return session
  }
  function unsaved() {
    for (const [path, session] of sessions) if (session.pending()) return path
  }
  // Choosing a link target in a dialog need not mount an editor for it.
  async function sourceHash(path: string) {
    const source = sessions.get(path)
    if (source) {
      await source.save()
      if (source.pending()) throw Error('请先在源卡片中处理未保存的修改或冲突')
      const doc = source.snapshot().doc
      if (doc) return doc.content_hash
    }
    const disk = await services.read(path, new AbortController().signal)
    if (sessions.get(path)?.pending()) throw Error('请先在源卡片中处理未保存的修改或冲突')
    return disk.content_hash
  }
  return {get, unsaved, sourceHash, reloadOpen: (path: string) => sessions.get(path)?.load()}
}

export type CanvasDraft = ReturnType<typeof createSession>
function createSession(root: string, path: string, services: Services, release: () => void) {
  const cache = 'leaf.draft.v1.' + JSON.stringify([root, path])
  const listeners = new Set<() => void>()
  let base: Document | undefined
  let state: Snapshot = {dirty: false, busy: false, uploads: 0}
  let revision: number | undefined
  let loading: AbortController | undefined
  let checking: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let lintTimer: ReturnType<typeof setTimeout> | undefined
  let writing: Promise<void> | undefined
  const pending = () => !!(state.dirty || state.busy || state.uploads || state.recover || state.conflict)
  let released = false
  function collect() {
    if (released || listeners.size || pending()) return
    released = true
    loading?.abort()
    checking?.abort()
    clearTimeout(timer)
    clearTimeout(lintTimer)
    release()
  }
  function publish(patch: Partial<Snapshot>) {
    state = {...state, ...patch}
    state.dirty = state.doc?.content !== base?.content
    for (const listener of listeners) listener()
    if (!listeners.size && (state.error || state.conflict)) services.report('有未处理的修改 · ' + path)
    collect()
  }
  function cacheDraft() {
    if (state.recover || !base || !state.doc) return
    try {
      // Recovering an older draft does not acknowledge the current disk
      // version. Keep requiring an explicit decision after another reload.
      if (state.dirty || state.busy || state.conflict)
        localStorage.setItem(
          cache,
          JSON.stringify({content: state.doc.content, hash: state.conflict ? '' : base.content_hash})
        )
      else localStorage.removeItem(cache)
    } catch {
      services.report('本地草稿空间不足，关闭前请确认已保存到磁盘')
    }
  }
  function recovery(doc: Document) {
    try {
      const saved = JSON.parse(localStorage.getItem(cache) || 'null') as Recovery | null
      if (saved && typeof saved.content === 'string' && saved.content !== doc.content) return saved
    } catch {}
  }
  function check() {
    clearTimeout(lintTimer)
    checking?.abort()
    const doc = state.doc
    if (!doc || !listeners.size) return
    const ctl = (checking = new AbortController())
    lintTimer = setTimeout(async () => {
      try {
        const issues = await services.lint(path, doc.content, ctl.signal)
        if (!ctl.signal.aborted) publish({issues: issues.filter((i) => i.path === path)})
      } catch (e) {
        if (!ctl.signal.aborted) services.report('校验失败 · ' + message(e))
      }
    }, 750)
  }
  function conflictWith(disk: Document, proposed: string): EditConflict {
    const current = disk.content.split('\n'),
      next = proposed.split('\n')
    let i = 0
    while (i < current.length && current[i] === next[i]) i++
    return {
      path,
      content_hash: disk.content_hash,
      current_content: disk.content,
      difference: {start_line: i + 1, current: current.slice(i).join('\n'), proposed: next.slice(i).join('\n')},
    }
  }
  async function load(next?: number) {
    if (next !== undefined && next === revision) return
    revision = next
    loading?.abort()
    const ctl = (loading = new AbortController())
    try {
      const doc = await services.read(path, ctl.signal)
      if (ctl.signal.aborted || state.busy) return
      if (!base || state.recover || !pending()) {
        const recover = state.recover ?? (!base ? recovery(doc) : undefined)
        base = doc
        publish({doc, loadError: '', recover: recover?.content === doc.content ? undefined : recover})
        cacheDraft()
      } else if (doc.content_hash === base.content_hash) {
        base = doc
        publish({doc: {...doc, content: state.doc!.content}, loadError: ''})
      } else if (doc.content === state.doc?.content) {
        reset(doc)
      } else {
        clearTimeout(timer)
        publish({conflict: conflictWith(doc, state.doc!.content), loadError: ''})
      }
    } catch (e) {
      if (!ctl.signal.aborted) publish({loadError: message(e)})
    }
  }
  function schedule() {
    clearTimeout(timer)
    if (state.dirty && !state.busy && !state.error && !state.conflict && !state.recover)
      timer = setTimeout(() => void save(), services.delay())
  }
  function replace(content: string) {
    if (state.recover || !state.doc || state.doc.content === content) return
    publish({doc: {...state.doc, content}, error: '', issues: undefined})
    cacheDraft()
    schedule()
    check()
  }
  function reset(doc: Document) {
    clearTimeout(timer)
    base = doc
    publish({doc, recover: undefined, conflict: undefined, error: '', issues: undefined})
    cacheDraft()
    check()
  }
  function recover(restore: boolean) {
    const saved = state.recover
    if (!saved || !base) return
    if (!restore) return reset(base)
    publish({
      recover: undefined,
      conflict: saved.hash === base.content_hash ? undefined : conflictWith(base, saved.content),
    })
    replace(saved.content)
  }
  function discard() {
    if (!base || state.busy) return
    const disk = state.conflict
    reset(disk ? {...base, content: disk.current_content, content_hash: disk.content_hash} : base)
    if (disk) services.refresh()
  }
  async function write(expected: string, copy: boolean) {
    const content = state.doc!.content
    loading?.abort()
    clearTimeout(timer)
    publish({busy: true, error: ''})
    try {
      if (copy) {
        await services.copy(path, content)
        if (content === state.doc!.content) {
          const disk = state.conflict
          reset(disk ? {...base!, content: disk.current_content, content_hash: disk.content_hash} : base!)
        }
      } else {
        const result = await services.write(path, content, expected)
        if (result.conflict) {
          publish({conflict: result.conflict})
          return
        }
        base = {...base!, content, content_hash: result.content_hash}
        publish({doc: {...base, content: state.doc!.content}, conflict: undefined})
      }
      services.refresh()
    } catch (e) {
      publish({error: message(e)})
    } finally {
      publish({busy: false})
      cacheDraft()
      schedule()
    }
  }
  async function save(action: 'save' | 'overwrite' | 'copy' = 'save') {
    if (writing) await writing
    if (
      !base ||
      state.busy ||
      state.recover ||
      (!state.dirty && !state.conflict) ||
      (state.conflict && action === 'save')
    )
      return
    writing = write(state.conflict?.content_hash ?? base.content_hash, action === 'copy')
    await writing
    writing = undefined
  }
  return {
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
        // A transfer between groups can mount the new card in the same commit.
        queueMicrotask(collect)
      }
    },
    snapshot: () => state,
    pending,
    load,
    replace,
    save,
    recover,
    discard,
    check,
    uploading(delta: number) {
      publish({uploads: state.uploads + delta})
    },
  }
}
