import type {AgentProvider} from './api'

const modelPresets: Record<string, {value: string; label: string}[]> = {
  agy: [
    {value: 'gemini-4-neon-high', label: 'Neon High'},
    {value: 'gemini-4-neon-medium', label: 'Neon Med'},
    {value: 'gemini-4-carbon-high', label: 'Carbon High'},
    {value: 'claude-sonnet-5-5-high', label: 'Sonnet 5.5'},
    {value: 'claude-opus-5-5-high', label: 'Opus 5.5'},
  ],
  antigravity: [
    {value: 'gemini-4-neon-high', label: 'Neon High'},
    {value: 'gemini-4-neon-medium', label: 'Neon Med'},
    {value: 'claude-sonnet-5-5-high', label: 'Sonnet 5.5'},
    {value: 'claude-opus-5-5-high', label: 'Opus 5.5'},
  ],
  codex: [
    {value: 'gpt-5.4', label: 'GPT-5.4'},
    {value: 'gpt-5.3-codex', label: '5.3 Codex'},
    {value: 'gpt-5.2-codex', label: '5.2 Codex'},
    {value: 'o3', label: 'o3'},
  ],
  claude: [
    {value: 'sonnet', label: 'Sonnet'},
    {value: 'opus', label: 'Opus'},
    {value: 'haiku', label: 'Haiku'},
  ],
  gemini: [
    {value: 'gemini-2.5-pro', label: '2.5 Pro'},
    {value: 'gemini-2.5-flash', label: '2.5 Flash'},
  ],
}
export function presetsForAgent(agent?: string) {
  const key = (agent || '').trim().toLowerCase().replace(/^herdr:/, '').replace(/\.exe$/, '')
  return modelPresets[key] || []
}

export function herdrAgents(list: AgentProvider[]) {
  return (list || []).filter(p => p.available && p.runtime === 'herdr' && p.id.startsWith('herdr:') &&
    !['herdr:shell', 'herdr:terminal'].includes(p.id))
}

// Old traces retain the original name. Resolve only the agent for the next request.
export function herdrAgentId(list: AgentProvider[], preferred?: string) {
  const agents = herdrAgents(list)
  const id = preferred === 'codex' || preferred === 'gemini' ? 'herdr:' + preferred : preferred
  return agents.find(p => p.id === id)?.id ??
    (id === 'herdr:gemini' ? agents.find(p => p.id === 'herdr:agy')?.id : undefined) ?? ''
}

export function defaultHerdrAgent(list: AgentProvider[], preferred?: string) {
  return herdrAgentId(list, preferred) || herdrAgents(list)[0]?.id || ''
}

export const modelKey = (root: string, provider: string) => 'wuwei.herdr.model:' + JSON.stringify([root, provider])
const memory = new Map<string, string>()
const listeners = new Set<() => void>()

export function subscribeModels(listener: () => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

export function validModelId(id: string) {
  return typeof id === 'string' && (id === '' || /^[A-Za-z0-9][A-Za-z0-9._:@/+-]{0,127}$/.test(id))
}

export function selectedModel(root: string, provider: string) {
  if (!root || !provider?.startsWith('herdr:') || provider === 'herdr:shell' || provider === 'herdr:terminal') return ''
  const key = modelKey(root, provider)
  let id = memory.get(key)
  try { id ??= localStorage.getItem(key) ?? '' } catch { return '' }
  return validModelId(id) ? id : ''
}

export function chooseModel(key: string, id: string) {
  if (!validModelId(id)) return false
  try {
    if (id) localStorage.setItem(key, id)
    else localStorage.removeItem(key)
    memory.delete(key)
  } catch { memory.set(key, id) }
  listeners.forEach(fn => fn())
  return !memory.has(key)
}
