import {createContext, useContext, useEffect, useMemo, useRef, useState} from 'react'
import {canvasDrafts} from './canvasDraft'
import type {CanvasNoteRequest, Workspace} from './mygo'
import {
  api,
  createCanvasNote,
  createDocument,
  editDocument,
  errorText,
  lintDocument,
  workspaceInfo,
  type Document,
} from './api'
import type {GlobalNode} from './globalTypes'
import type {Placement} from './walkState'
import {ext, readSchema, wikiPath} from './vault'

const defaults = {folder: 'Attachments', font: 16, width: 760, delay: 900}
type Preferences = typeof defaults
const empty: Workspace = {schema: '', views: [], folders: [], tags: [], relations: [], aliases: {}}
export type FileAction = 'create' | 'mkdir' | 'move' | 'folder' | 'archive' | 'trash' | 'settings' | 'replace' | 'save_ai'
export interface AISavePayload {
  body: string
  sourcePath?: string
  provider?: string
  onSaved?: (path: string) => void
}
export interface JobPreset {
  taskFolder?: string
  relation?: string
  reverse?: boolean
  entity?: string
  title?: string
}
export interface Job {
  action: FileAction
  path: string
  destination?: string
  placement?: Placement
  missing?: boolean
  aiSave?: AISavePayload
  preset?: JobPreset
}
export function readNote(path: string, signal?: AbortSignal) {
  return api<Document>('/api/note?' + new URLSearchParams({path}), signal)
}
export function useWorkspace(
  root: string,
  revision: number,
  nodes: GlobalNode[],
  refresh: () => void,
  searchTag: (tag: string) => void,
  canvasOpen: (path: string) => void,
  openCreated: (path: string, placement: Placement) => void,
  openSchema: (explainPath?: string) => void = () => {}
) {
  const [info, setInfo] = useState(empty)
  const [created, setCreated] = useState('')
  const [job, setJob] = useState<Job | null>(null)
  const [issue, setIssue] = useState('')
  const [prefs, setPrefs] = useState<Preferences>(() => {
    try {
      return {...defaults, ...JSON.parse(localStorage.getItem('leaf.writing') || '{}')}
    } catch {
      return defaults
    }
  })
  const current = useRef({prefs, canvasOpen})
  current.current = {prefs, canvasOpen}
  const drafts = useMemo(
    () =>
      canvasDrafts(root, {
        read: readNote,
        write: (path, content, expected_hash) => editDocument(root, {path, content, expected_hash}),
        async copy(path, content) {
          const result = await createDocument(root, {
            path: path.replace(ext, '') + ' 副本 ' + Date.now() + '.md',
            content,
          })
          current.current.canvasOpen(result.path)
          return result.path
        },
        lint: (path, content, signal) => lintDocument(root, {path, content}, signal),
        delay: () => current.current.prefs.delay,
        refresh,
        report: setIssue,
      }),
    [root]
  )
  const schema = useMemo(() => readSchema(info.schema), [info.schema])
  useEffect(() => {
    setInfo(empty)
    setCreated('')
    setJob(null)
    setIssue('')
  }, [root])
  useEffect(() => {
    if (!root) return
    const ctl = new AbortController()
    workspaceInfo(root, ctl.signal)
      .then((v) => {
        if (!ctl.signal.aborted) setInfo(v)
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setIssue(errorText(e))
      })
    return () => ctl.abort()
  }, [root, revision])
  function clean() {
    const path = drafts.unsaved()
    if (!path) return true
    canvasOpen(path)
    setIssue('请先保存或处理未保存的笔记 · ' + path)
    return false
  }
  function file(action: FileAction, path = '', destination?: string) {
    if (['move', 'folder', 'trash', 'archive', 'replace'].includes(action) && !clean()) return
    setJob({action, path, destination})
  }
  function newNote(path: string, placement: Placement = {}, preset?: JobPreset) {
    setJob({action: 'create', path, placement, preset})
  }
  function supersedeNote(sourcePath: string, entity?: string) {
    const rel = schema.supersession_relation
    if (!rel) return
    const stem = sourcePath.replace(ext, '')
    const match = stem.match(/^(.*)-v(\d+)$/)
    const nextPath = match ? `${match[1]}-v${Number(match[2]) + 1}.md` : `${stem}-v2.md`
    setJob({
      action: 'create',
      path: nextPath,
      placement: {from: sourcePath},
      preset: {
        relation: rel,
        reverse: true,
        entity: entity && entity !== 'note' ? entity : undefined,
        title: '写新版替代旧笔记',
      },
    })
  }
  function saveAINote(aiSave: AISavePayload) {
    setJob({action: 'save_ai', path: aiSave.sourcePath || '', aiSave})
  }
  async function create(req: CanvasNoteRequest, placement: Placement = {}) {
    if (req.source) req = {...req, expected_hash: await drafts.sourceHash(req.source)}
    try {
      const result = await createCanvasNote(root, req)
      setCreated(result.path)
      openCreated(result.path, placement)
      refresh()
      return result.path
    } catch (e) {
      if (req.source) void drafts.reloadOpen(req.source)
      throw e
    }
  }
  async function missing(target: string, origin: string, card = origin) {
    const path = wikiPath(target, origin)
    if (!path) {
      setIssue('链接不在当前库内')
      return
    }
    const placement = {from: card}
    if (schema.entities?.length) {
      setJob({action: 'create', path, placement, missing: true})
      return
    }
    try {
      await create({path}, placement)
    } catch (e) {
      setIssue(errorText(e))
    }
  }
  function savePrefs(value: Preferences) {
    localStorage.setItem('leaf.writing', JSON.stringify(value))
    setPrefs(value)
  }
  return {
    root,
    revision,
    info,
    created,
    setCreated,
    schema,
    nodes,
    prefs,
    savePrefs,
    clean,
    file,
    job,
    dismiss: () => setJob(null),
    newNote,
    supersedeNote,
    saveAINote,
    openSchema,
    create,
    missing,
    issue,
    setIssue,
    refresh,
    searchTag,
    drafts,
  }
}
export const Desk = createContext<ReturnType<typeof useWorkspace> | null>(null)
export const useDesk = () => useContext(Desk)!
