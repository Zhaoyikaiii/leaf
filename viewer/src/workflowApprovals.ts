import type {WorkflowRecord} from './mygo'
import {parseApprovalPrompt} from './workflows.ts'

type Decision = 'approve' | 'reject'
type Source = 'menu' | 'designer'

export const approvalKey = (terminal: string, signature: string) => JSON.stringify([terminal, signature])

// The menu (including its toasts) and the designer poll independently. Keep
// each decision until neither view can still submit the old prompt.
export function createWorkflowApprovals(sendKeys: (terminal: string, keys: string[]) => Promise<void>) {
  const visible = new Map<Source, Set<string>>()
  const decisions = new Map<string, {state: Decision | 'sent'}>()
  const listeners = new Set<() => void>()
  const notify = () => listeners.forEach(listener => listener())
  const active = (key: string) => visible.get('menu')?.has(key) || visible.get('designer')?.has(key)

  return {
    observe(source: Source, records: WorkflowRecord[] = []) {
      const keys = new Set<string>()
      for (const r of records) {
        if (r.status === 'blocked' && r.terminal && !r.finished_at) {
          keys.add(approvalKey(r.terminal, parseApprovalPrompt(r.output).signature))
        }
      }
      visible.set(source, keys)
      const before = decisions.size
      for (const key of decisions.keys()) if (!active(key)) decisions.delete(key)
      if (decisions.size !== before) notify()
    },
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => { listeners.delete(listener) }
    },
    state: (key: string) => decisions.get(key)?.state,
    async submit(terminal: string, signature: string, kind: Decision) {
      const key = approvalKey(terminal, signature)
      if (!active(key) || decisions.has(key)) return false
      // Claim synchronously, before another button or a second click can send.
      const pending = {state: kind}
      decisions.set(key, pending)
      notify()
      try {
        await sendKeys(terminal, [kind === 'approve' ? 'enter' : 'esc'])
      } catch {
        if (decisions.get(key) === pending) decisions.delete(key)
        notify()
        return false
      }
      if (decisions.get(key) !== pending) return false
      decisions.set(key, {state: 'sent'})
      notify()
      return true
    },
  }
}
