import type {AgentProvider, HerdrInfo} from './api'
import type {ProxyInfo} from './mygo'
import {tr} from './i18n.ts'

// Derive UI labels from status fields. Keep terminal content, commands and
// provider errors intact instead of matching text inside arbitrary output.
export function herdrSummary(info?: HerdrInfo | null) {
  if (!info) return ''
  if (!info.available) return tr('未检测到 Herdr (hc)')
  if (!info.machines) return info.summary || tr('Herdr 已就绪')
  return tr('{0} · {1} 台机器 · 当前工作区 {2} 个会话', info.core_name || 'Herdr', info.machines.length, info.terminals?.length ?? 0)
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
