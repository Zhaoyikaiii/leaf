import {useEffect, useEffectEvent, useRef, useState} from 'react'
import {errorText, native, workflowApi} from './api.ts'
import {decodeFollowUps, encodeFollowUps, mergeFollowUps} from './followUpHistory.ts'
import type {FollowUpThread, RunSuggestions} from './WorkflowSuggestions'

type Entry = {
  hash: string
  saved: string
  latest: string
  writing?: boolean
  // Keep other writers' turns across subsequent local saves without changing a live chat's context.
  server?: string
  timer?: ReturnType<typeof setTimeout>
  error?: string
}

export async function saveFollowUps(root: string, runId: string, entry: Entry) {
  const request = {root, causation_id: runId}
  let retried = false
  while (entry.saved !== entry.latest) {
    const local = entry.latest
    const content = entry.server ? mergeFollowUps(runId, entry.saved, local, entry.server) : local
    try {
      const result = await workflowApi.followUp({...request, expected_hash: entry.hash, content})
      entry.saved = local
      entry.server = content === local ? undefined : content
      entry.hash = result.content_hash
    } catch (e) {
      const conflict = typeof e === 'object' && e !== null && 'status' in e && e.status === 409
      if (retried || (!native && !conflict && !/冲突|conflict|hash|409/i.test(errorText(e)))) throw e
      retried = true
      const state = await workflowApi.followUp(request)
      if (state.content_hash === entry.hash) throw e
      // Validate before accepting the new hash. A malformed snapshot must never be overwritten.
      if (state.content) decodeFollowUps(state.content, runId, false)
      entry.server = state.content
      entry.hash = state.content_hash
    }
  }
}

// One writer per run, including runs that continue streaming in the background.
export function useFollowUpHistory(root: string, id: string, suggestions: Map<string, RunSuggestions>,
  chats: Map<string, FollowUpThread>, restore: (data: ReturnType<typeof decodeFollowUps>) => void) {
  const entries = useRef(new Map<string, Entry>())
  const [readError, setReadError] = useState<{root: string; id: string; message: string}>()
  const [, redraw] = useState(0)
  const loaded = useEffectEvent(restore)
  const failed = readError?.root === root && readError.id === id ? readError.message : ''
  useEffect(() => {
    if (!id || failed || entries.current.has(id)) return
    let live = true
    workflowApi.followUp({root, causation_id: id}).then(state => {
      if (!live) return
      const data = state.content ? decodeFollowUps(state.content, id) : undefined
      const saved = encodeFollowUps(id, data?.ideas.length ? data : undefined, data?.threads ?? [])
      if (data) loaded(data)
      entries.current.set(id, {hash: state.content_hash, saved, latest: saved})
      redraw(n => n + 1)
    }).catch(e => { if (live) setReadError({root, id, message: errorText(e)}) })
    return () => { live = false }
  }, [id, root, failed])

  async function flush(runId: string, entry: Entry) {
    clearTimeout(entry.timer)
    entry.timer = undefined
    if (entry.writing || entry.saved === entry.latest || entry.error) return
    entry.writing = true
    try { await saveFollowUps(root, runId, entry) }
    catch (e) { entry.error = errorText(e) }
    finally {
      entry.writing = false
      redraw(n => n + 1)
    }
  }

  useEffect(() => {
    for (const [runId, entry] of entries.current) {
      const threads = [...chats.values()].filter(t => t.runId === runId)
      const next = encodeFollowUps(runId, suggestions.get(runId), threads)
      if (next === entry.latest) continue
      entry.latest = next
      const live = threads.some(t => t.turns.length && !t.turns.at(-1)?.finished)
      if (!live) void flush(runId, entry)
      else entry.timer ??= setTimeout(() => void flush(runId, entry), 500)
      redraw(n => n + 1)
    }
  }, [chats, suggestions])

  useEffect(() => {
    const finish = () => {
      for (const [runId, entry] of entries.current) void flush(runId, entry)
    }
    window.addEventListener('pagehide', finish)
    return () => {
      window.removeEventListener('pagehide', finish)
      finish()
      entries.current.clear()
    }
  }, [root])

  const entry = entries.current.get(id)
  return {
    ready: !!entry, error: failed || entry?.error,
    saving: !!entry && (entry.writing || entry.saved !== entry.latest),
    retry() {
      if (!entry) setReadError(undefined)
      else { entry.error = undefined; void flush(id, entry); redraw(n => n + 1) }
    },
  }
}
