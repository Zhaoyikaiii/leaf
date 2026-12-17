import {defaultHerdrAgent, herdrAgents} from './agentModels'
import {useEffect, useRef, useState} from 'react'
import {agentApi, errorText, onAgentEvent, type AgentProvider} from './api'
import {applyAgentEvent, beginAgentTurn, type AgentCardState} from './agentState'
import {useDesk} from './desk'
import {tr} from './i18n.ts'

const uid = () => 'wf-text-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2)

function newSession(provider: string): AgentCardState {
  const id = uid()
  return {
    id, tabId: id, provider, runtime: 'herdr', policy: 'ask', sendContext: false,
    agentName: '', status: 'idle', messages: [], permissions: [], error: '',
  }
}

// Herdr text turns shared by the prompt editor and run suggestions.
export function useWorkflowTextAgent(initialProvider?: string) {
  const {root} = useDesk()
  const [providers, setProviders] = useState<AgentProvider[]>()
  const [card, setCard] = useState(() => newSession(''))
  const [sessionRoot, setSessionRoot] = useState(root)
  const [error, setError] = useState('')
  const pending = useRef<Promise<unknown> | null>(null)
  const started = useRef('')
  const busy = !!card.turnId

  // Discard the previous vault's conversation before consumers can submit another turn.
  if (root !== sessionRoot) {
    setSessionRoot(root)
    setProviders(undefined)
    setCard(newSession(''))
    setError('')
  }

  useEffect(() => {
    let alive = true
    Promise.all([agentApi.providers(), agentApi.config()]).then(([list, config]) => {
      if (!alive) return
      const choices = herdrAgents(list)
      const initial = defaultHerdrAgent(choices, initialProvider || config.default_provider)
      setProviders(choices)
      if (initial) setCard(prev => !prev.provider && !prev.messages.length && !prev.turnId ? {...prev, provider: initial} : prev)
    }).catch(e => { if (alive) { setError(errorText(e)); setProviders([]) } })
    return () => { alive = false }
  }, [root, initialProvider])

  useEffect(() => {
    const id = card.id
    const unsubscribe = onAgentEvent(event => {
      if (event.card_id !== id) return
      const disconnected = event.type === 'status' && event.status === 'disconnected'
      const incomplete = event.type === 'turn_done' && event.stop_reason && !['end_turn', 'cancelled'].includes(event.stop_reason)
      const error = event.error || (disconnected ? tr('会话已断开') : incomplete ? tr('回复未完成，请重试') : '')
      setCard(prev => applyAgentEvent(prev, {...event, error}))
    })
    return () => {
      unsubscribe()
      if (started.current === id) {
        void Promise.resolve(pending.current).catch(() => {}).then(() => agentApi.close(id).catch(() => {}))
        pending.current = null
        started.current = ''
      }
    }
  }, [card.id])

  function reset(provider = card.provider) {
    if (busy) return
    setCard(newSession(provider))
    setError('')
  }

  async function send(request: string, text: string, onStart?: (turn: string) => void) {
    if (!request || busy || pending.current || !root || !card.provider) return false
    const turn = uid()
    onStart?.(turn)
    setError('')
    setCard(prev => beginAgentTurn(prev, turn, request))
    started.current = card.id
    try {
      pending.current = agentApi.prompt({
        card_id: card.id, vault_root: root, turn_id: turn, provider: card.provider,
        policy: 'ask', herdr_text: true, send_context: false, text,
      })
      await pending.current
      return true
    } catch (e) {
      setCard(prev => applyAgentEvent(prev, {
        card_id: card.id, turn_id: turn, generation: prev.generation ?? 0, session_id: prev.sessionId,
        type: 'error', error: errorText(e),
      }))
      return false
    } finally { if (started.current === card.id) pending.current = null }
  }

  async function cancel() {
    if (!card.turnId) return
    try {
      await pending.current
      await agentApi.cancel(card.id, card.turnId)
    } catch (e) { if (started.current === card.id) setError(errorText(e)) }
  }

  return {providers, card, busy, error, reset, send, cancel}
}
