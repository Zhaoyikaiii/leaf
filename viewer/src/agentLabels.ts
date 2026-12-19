import type {AgentProvider, HerdrInfo, HerdrTerminal} from './api'
import type {ProxyInfo} from './mygo'
import type {AgentCardState} from './agentState'
import {tr} from './i18n.ts'

// Derive UI labels from status fields. Keep terminal content, commands and
// provider errors intact instead of matching text inside arbitrary output.
export function herdrSummary(info?: HerdrInfo | null) {
  if (!info) return ''
  if (!info.available) return tr('未检测到 Herdr (hc)')
  if (!info.machines) return info.summary || tr('Herdr 已就绪')
  return tr('{0} · {1} 台机器 · 当前工作区 {2} 个会话', info.core_name || 'Herdr', info.machines.length, info.terminals?.length ?? 0)
}

type TerminalCard = Pick<AgentCardState, 'terminal' | 'status' | 'permissions' | 'turnId'>
export const terminalOrder = ['blocked', 'working', 'error', 'unknown', 'idle'] as const
type TerminalGroup = typeof terminalOrder[number]

export function terminalLabels() {
  return {
    blocked: tr('等待确认'), working: tr('运行中'), error: tr('异常'), unknown: tr('状态未知'), idle: tr('空闲'),
    connecting: tr('连接中'), connected: tr('已连接'), disconnected: tr('已断开'), cancelling: tr('停止中'),
  }
}

function terminalGroup(status: string | undefined, waiting: boolean, running: boolean): TerminalGroup {
  if (status === 'blocked' || waiting) return 'blocked'
  if (status === 'working' || status === 'running' || running) return 'working'
  if (status === 'error') return 'error'
  return status === 'idle' || status === 'done' ? 'idle' : 'unknown'
}

export function terminalHeading(card: TerminalCard & Pick<AgentCardState, 'agentName'>, live?: HerdrTerminal) {
  const name = live?.title || live?.name || card.agentName || live?.program || card.terminal
  const group = terminalGroup(live?.status, card.status === 'blocked' || !!card.permissions.length,
    card.status === 'running' || !!card.turnId)
  const state = card.status === 'disconnected' || live?.state === 'finished' ? 'disconnected'
    : group === 'blocked' ? group
    : card.status === 'connecting' || card.status === 'cancelling' || card.status === 'error' ? card.status
    : group === 'unknown' && !live?.status && card.status === 'ready' ? 'connected' : group
  return {name, state, label: terminalLabels()[state]}
}

export function isLiveTerminal({address, state}: HerdrTerminal) {
  return !!address && (!state || state === 'live')
}

// The sidebar and its badge must agree even when a session receives a
// permission request before the next workspace snapshot arrives.
export function groupTerminals(terminals: HerdrTerminal[], cards: TerminalCard[]) {
  const waiting = new Set(cards.filter(c => c.status === 'blocked' || c.permissions.length).map(c => c.terminal))
  const running = new Set(cards.filter(c => c.turnId || ['running', 'connecting', 'cancelling'].includes(c.status)).map(c => c.terminal))
  const unique = new Map<string, {group: TerminalGroup; term: HerdrTerminal}>()
  for (const term of terminals) {
    if (!isLiveTerminal(term)) continue
    const {address, status} = term
    const group = terminalGroup(status, waiting.has(address), running.has(address))
    const prev = unique.get(address)
    if (!prev || terminalOrder.indexOf(group) < terminalOrder.indexOf(prev.group)) unique.set(address, {group, term})
  }
  const groups: Record<TerminalGroup, HerdrTerminal[]> = {blocked: [], working: [], error: [], unknown: [], idle: []}
  for (const {group, term} of unique.values()) groups[group].push(term)
  return groups
}

export function terminalActivity(info: HerdrInfo | null, cards: TerminalCard[]) {
  const {working, blocked} = groupTerminals(info?.terminals || [], cards)
  const summary = [
    working.length && working.length + ' ' + tr('运行中'),
    blocked.length && blocked.length + ' ' + tr('等待确认'),
  ].filter(Boolean).join(' · ')
  return {running: working.length, pending: blocked.length, summary}
}

export function proxySummary(info: ProxyInfo) {
  const address = info.https || info.http || info.socks
  switch (info.source) {
    case 'none': return tr('未检测到代理（直连）')
    case 'custom': return tr('自定义代理 · {0}', address)
    case 'system': return tr('已识别系统代理 · {0}', address)
    case 'env': return tr('环境变量代理 · {0}', address)
    default: return info.summary
  }
}

export const providerName = (p: Pick<AgentProvider, 'id' | 'name'>) => p.id === 'herdr:shell' ? tr('Herdr · 终端 Shell') : p.name

export function providerDetail(p: AgentProvider) {
  if (p.custom_command) return p.available ? tr('使用自定义命令') : tr('未找到自定义命令: {0}', p.custom_command)
  if (!p.available) return tr('未检测到 {0}', p.command)
  return p.detail || tr('已检测到本机 {0}', p.command.split(/[\\/]/).at(-1) || p.command)
}
