import {tr} from './i18n.ts'
import {createContext, useContext, useEffect, useMemo, useRef, useState} from 'react'
import {canvasDrafts} from './canvasDraft'
import {createWorkflowApprovals} from './workflowApprovals'
import type {CanvasNoteRequest, Workspace} from './mygo'
import {agentApi, api, createCanvasNote, createDocument, editDocument, errorText, lintDocument, readStorage, workspaceInfo, type Document} from './api'
import type {GlobalNode} from './globalTypes'
import type {SettingsTab} from './store'
import type {Placement} from './walkState'
import {ext, readSchema, wikiPath} from './vault'
import {defaults, sanitizePrefs, type Preferences} from './writingPreferences'

const empty: Workspace = {schema: '', views: [], folders: [], tags: [], relations: [], aliases: {}}
export type FileAction = 'create' | 'mkdir' | 'move' | 'folder' | 'archive' | 'trash' | 'replace' | 'save_ai'
export interface AISavePayload { body: string; sourcePath?: string; provider?: string; suggestedPath?: string; title?: string; onSaved?: (path: string) => void }
export interface JobPreset { taskFolder?: string; relation?: string; reverse?: boolean; entity?: string; title?: string }
export interface Job { action: FileAction; path: string; destination?: string; placement?: Placement; missing?: boolean; aiSave?: AISavePayload; preset?: JobPreset }

export const readNote = (path: string, signal?: AbortSignal) => api<Document>('/api/note?' + new URLSearchParams({path}), signal)

export function useWorkspace(
  root: string, groupId: string, revision: number, nodes: GlobalNode[], refresh: () => void, searchTag: (tag: string) => void,
  canvasOpen: (path: string) => void, openCreated: (path: string, placement: Placement) => void, openSchema: (explainPath?: string) => void,
  openSettings: (tab?: SettingsTab) => void
) {
  const [info, setInfo] = useState(empty), [created, setCreated] = useState('')
  const [job, setJob] = useState<Job | null>(null), [issue, setIssue] = useState('')
  const [prefs, setPrefs] = useState<Preferences>(() => sanitizePrefs(readStorage<Partial<Preferences>>('wuwei.writing', defaults)))
  const current = useRef({prefs, canvasOpen}); current.current = {prefs, canvasOpen}

  const approvals = useMemo(() => createWorkflowApprovals(agentApi.sendHerdrKeys), [root])
  const drafts = useMemo(() => canvasDrafts(root, {
    read: readNote,
    write: (path, content, expected_hash) => editDocument(root, {path, content, expected_hash}),
    async copy(path, content) {
      const res = await createDocument(root, {path: tr('{0} 副本 {1}.md', path.replace(ext, ''), Date.now()), content})
      current.current.canvasOpen(res.path); return res.path
    },
    lint: (path, content, signal) => lintDocument(root, {path, content}, signal),
    delay: () => current.current.prefs.delay, refresh, report: setIssue,
  }), [root])
  const schema = useMemo(() => readSchema(info.schema), [info.schema])

  useEffect(() => { setInfo(empty); setCreated(''); setJob(null); setIssue('') }, [root])
  useEffect(() => {
    if (!root) return
    const ctl = new AbortController()
    workspaceInfo(root, ctl.signal).then((v) => { if (!ctl.signal.aborted) setInfo(v) }).catch((e) => { if (!ctl.signal.aborted) setIssue(errorText(e)) })
    return () => ctl.abort()
  }, [root, revision])

  // 卡片位置变化不应通过 Desk 通知每篇正在阅读的笔记。
  return useMemo(() => {
    function clean() {
      const path = drafts.unsaved()
      if (!path) return true
      canvasOpen(path); setIssue(tr('请先保存或处理未保存的笔记 · {0}', path)); return false
    }
    const file = (action: FileAction, path = '', destination?: string) => {
      if (!['move', 'folder', 'trash', 'archive', 'replace'].includes(action) || clean()) setJob({action, path, destination})
    }
    const newNote = (path: string, placement: Placement = {}, preset?: JobPreset) => setJob({action: 'create', path, placement, preset})
    const supersedeNote = (sourcePath: string, entity?: string) => {
      const rel = schema.supersession_relation
      if (!rel) return
      const stem = sourcePath.replace(ext, ''), m = stem.match(/^(.*)-v(\d+)$/)
      setJob({action: 'create', path: m ? `${m[1]}-v${Number(m[2]) + 1}.md` : `${stem}-v2.md`, placement: {from: sourcePath}, preset: {relation: rel, reverse: true, entity: entity && entity !== 'note' ? entity : undefined, title: tr('写新版替代旧笔记')}})
    }
    const saveAINote = (aiSave: AISavePayload) => setJob({action: 'save_ai', path: aiSave.sourcePath || '', aiSave})
    async function create(req: CanvasNoteRequest, placement: Placement = {}) {
      if (req.source) req = {...req, expected_hash: await drafts.sourceHash(req.source)}
      try {
        const res = await createCanvasNote(root, req)
        setCreated(res.path); openCreated(res.path, placement); refresh(); return res.path
      } catch (e) { if (req.source) void drafts.reloadOpen(req.source); throw e }
    }
    async function missing(target: string, origin: string, card = origin) {
      const path = wikiPath(target, origin)
      if (!path) return setIssue(tr('链接不在当前库内'))
      const placement = {from: card}
      if (schema.entities?.length) return setJob({action: 'create', path, placement, missing: true})
      try { await create({path}, placement) } catch (e) { setIssue(errorText(e)) }
    }
    const savePrefs = (change: Partial<Preferences>) => {
      const next = {...current.current.prefs, ...change}
      try { localStorage.setItem('wuwei.writing', JSON.stringify(next)) }
      catch (e) { setIssue(tr('设置保存失败 · {0}', errorText(e))); return }
      current.current.prefs = next
      setPrefs(next)
    }
    return {
      root, groupId, revision, info, created, setCreated, schema, nodes, prefs, savePrefs, clean, file, job, dismiss: () => setJob(null),
      newNote, supersedeNote, saveAINote, openSchema, openSettings, create, missing, issue, setIssue, refresh, searchTag, drafts, approvals,
    }
  }, [root, groupId, revision, info, created, schema, nodes, prefs, job, openSchema, openSettings, issue, refresh, searchTag, drafts, approvals, canvasOpen, openCreated])
}
export const Desk = createContext<ReturnType<typeof useWorkspace> | null>(null)
export const useDesk = () => useContext(Desk)!
