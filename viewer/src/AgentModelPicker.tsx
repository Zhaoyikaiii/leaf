import {useEffect, useId, useRef, useState, useSyncExternalStore} from 'react'
import {chooseModel, modelKey, presetsForAgent, selectedModel, subscribeModels, validModelId} from './agentModels'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {agentApi} from './api'
import type {ModelChoice} from './mygo'

// Herdr launches the selected CLI with --model. Opening the menu never starts a session.
export function AgentModelPicker({root, provider, disabled, hint, onStorageError}: {
  root: string; provider: string; disabled?: boolean; hint?: string; onStorageError?: () => void
}) {
  const key = modelKey(root, provider)
  const id = useId()
  const anchor = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const value = useSyncExternalStore(subscribeModels, () => selectedModel(root, provider))
  const [draft, setDraft] = useState(value)
  const [invalid, setInvalid] = useState(false)
  const [catalog, setCatalog] = useState<{key: string; models?: ModelChoice[]}>()
  const supported = provider === 'herdr:agy' || provider === 'herdr:codex'
  const loading = catalog?.key === key && !catalog.models
  const choices = catalog?.key === key ? catalog.models : undefined
  const models = choices?.length ? choices.map(m => ({value: m.id, label: m.name})) : presetsForAgent(provider)
  async function load() {
    if (!supported || loading) return
    const request = {key}
    setCatalog(request)
    const models = await agentApi.herdrModels(provider).catch(() => [])
    setCatalog(prev => prev === request ? {key, models: Array.isArray(models) ? models : []} : prev)
  }
  const title = value || tr('默认模型')
  const display = models.find(m => m.value === value)?.label || title
  useEffect(() => { menu.current?.hidePopover() }, [key])
  function select(model: string) {
    if (!validModelId(model)) {
      setInvalid(true)
      return
    }
    if (!disabled && !chooseModel(key, model)) onStorageError?.()
    menu.current?.hidePopover()
    anchor.current?.focus({preventScroll: true})
  }
  if (!provider?.startsWith('herdr:') || provider === 'herdr:shell' || provider === 'herdr:terminal') return null
  return <>
    <button type="button" className="agent-model-button" disabled={disabled || !root} ref={anchor} onClick={() => { setDraft(value); setInvalid(false) }}
      aria-label={tr('选择模型') + ' · ' + provider + ' · ' + title} aria-description={hint}
      title={hint || provider + ' · ' + title} popoverTarget={id}>
      <span>{display}</span><Icon name="down" />
    </button>
    <div id={id} ref={menu} popover="auto" role="dialog" aria-label={tr('选择模型')} className="agent-model-menu" onToggle={e => {
      if (e.newState !== 'open' || !anchor.current) return
      const rect = anchor.current.getBoundingClientRect()
      const el = e.currentTarget
      const above = rect.top > innerHeight / 2
      el.style.left = Math.max(8, Math.min(rect.left, innerWidth - el.offsetWidth - 8)) + 'px'
      el.style.top = above ? 'auto' : rect.bottom + 5 + 'px'
      el.style.bottom = above ? innerHeight - rect.top + 5 + 'px' : 'auto'
      el.style.maxHeight = Math.max(120, Math.min(380, (above ? rect.top : innerHeight - rect.bottom) - 14)) + 'px'
      if (!choices) void load()
    }}>
      <div className="agent-model-head"><strong>{tr('选择模型')} · {provider}</strong>
        {supported && <button type="button" className="icon-button" aria-label={tr('刷新模型列表')} disabled={loading} onClick={() => void load()}><Icon name="refresh" /></button>}
      </div>
      {loading && <p role="status">{tr('正在读取智能体模型…')}</p>}
      {choices?.length === 0 && <p role="status">{tr('未能读取模型列表，已显示预设。')}</p>}
      <button type="button" className="agent-model-option" aria-pressed={!value} onClick={() => select('')}>
        <span>{tr('默认模型')}</span>
        {!value && <Icon name="check" />}
      </button>
      {models.map(m => <button className="agent-model-option" type="button" key={m.value} aria-pressed={value === m.value} onClick={() => select(m.value)}>
        <span>{m.label}{m.label !== m.value && <small>{m.value}</small>}</span>
        {value === m.value && <Icon name="check" />}
      </button>)}
      <div className="herdr-model-entry" title={hint && tr('实际可用模型取决于智能体和账号。')}>
        <input aria-label={tr('模型 ID')} placeholder={tr('自定义模型 ID')} value={draft} aria-invalid={invalid}
          aria-describedby={invalid ? id + '-error' : undefined} onChange={e => { setDraft(e.target.value); setInvalid(false) }}
          onKeyDown={e => { if (e.key === 'Enter' && !e.nativeEvent.isComposing && e.keyCode !== 229) { e.preventDefault(); select(draft) } }} />
        <button type="button" className="plain-button" onClick={() => select(draft)}>{tr('应用')}</button>
      </div>
      {invalid && <p id={id + '-error'} role="alert">{tr('模型 ID 最多 128 个字符，须以英文字母或数字开头，只能包含英文字母、数字和 . _ : @ / + -。')}</p>}
      {!hint && <p>{tr('实际可用模型取决于智能体和账号。')}</p>}
    </div>
  </>
}
