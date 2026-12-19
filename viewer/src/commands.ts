import {tr} from './i18n.ts'

export type CommandCategory = 'ui' | 'canvas' | 'workspace' | 'workflow' | 'settings'

export type CommandId =
  | 'palette.open'
  | 'palette.commands'
  | 'sidebar.views'
  | 'sidebar.schema'
  | 'sidebar.workflows'
  | 'sidebar.terminal'
  | 'sidebar.settings'
  | 'canvas.graph'
  | 'canvas.filter'
  | 'note.create'
  | 'folder.create'
  | 'canvas.tile'
  | 'canvas.dockAll'
  | 'canvas.restoreAll'
  | 'canvas.back'
  | 'canvas.forward'
  | 'canvas.searchReplace'
  | 'group.new'
  | 'vault.switch'
  | 'vault.reindex'
  | 'workflow.designer'
  | 'workflow.runs'
  | 'settings.keybindings'
  | 'theme.toggle'
  | 'help.shortcuts'

export interface CommandDefinition {
  id: CommandId
  category: CommandCategory
  defaultShortcut: string
  icon: string
  keywords: string[]
  title: () => string
  description?: () => string
}

export interface CommandItem {
  id: string
  commandId?: CommandId
  category: CommandCategory
  title: string
  description?: string
  keywords?: string[]
  icon: string
  shortcut?: string
  badge?: string
  badgeTone?: 'neutral' | 'accent' | 'running' | 'warn' | 'danger'
  disabled?: boolean
  run: () => void
}

export type KeybindingOverrides = Partial<Record<CommandId, string>>

export const KEYBINDINGS_STORAGE_KEY = 'wuwei.keybindings.v1'

export const COMMAND_DEFS: readonly CommandDefinition[] = [
  {
    id: 'palette.open',
    category: 'ui',
    defaultShortcut: 'Mod+KeyK',
    icon: 'search',
    keywords: ['search', 'command', 'palette', 'find', 'quick open', 'sousuo', 'mingling', '搜索', '命令'],
    title: () => tr('打开搜索与命令面板'),
    description: () => tr('搜索笔记、关联关系或模糊执行快捷命令'),
  },
  {
    id: 'palette.commands',
    category: 'ui',
    defaultShortcut: 'Mod+Shift+KeyP',
    icon: 'bolt',
    keywords: ['command', 'palette', 'action', 'shortcut', 'mingling', '命令面板', '快捷命令'],
    title: () => tr('打开快捷命令面板'),
    description: () => tr('直接浏览并执行所有主界面、工作区与工作流命令'),
  },
  {
    id: 'sidebar.views',
    category: 'ui',
    defaultShortcut: 'Mod+Backslash',
    icon: 'groups',
    keywords: ['sidebar', 'views', 'folders', 'quick views', 'celan', '快捷视图', '目录', '侧栏'],
    title: () => tr('切换快捷视图侧栏'),
  },
  {
    id: 'sidebar.schema',
    category: 'ui',
    defaultShortcut: 'Mod+Shift+KeyS',
    icon: 'layers',
    keywords: ['schema', 'entity', 'structure', 'er', 'graph', 'jiegou', '结构', '实体', '关系图'],
    title: () => tr('打开 / 关闭知识库结构（Schema）'),
  },
  {
    id: 'sidebar.workflows',
    category: 'workflow',
    defaultShortcut: 'Mod+Shift+KeyW',
    icon: 'workflow',
    keywords: ['workflow', 'status', 'schedule', 'run', 'gzl', 'gongzuoliu', '工作流', '状态', '巡检'],
    title: () => tr('查看工作流实时状态'),
    description: () => tr('展开工作流侧栏查看运行中、待审批、定时计划与最近记录'),
  },
  {
    id: 'workflow.designer',
    category: 'workflow',
    defaultShortcut: 'Mod+Shift+KeyD',
    icon: 'workflow',
    keywords: ['workflow', 'designer', 'editor', 'automation', 'shejiqi', '工作流设计器', '编排'],
    title: () => tr('打开工作流可视化设计器'),
  },
  {
    id: 'workflow.runs',
    category: 'workflow',
    defaultShortcut: '',
    icon: 'clock',
    keywords: ['workflow', 'runs', 'history', 'trace', 'log', 'jilu', '运行记录', '历史'],
    title: () => tr('查看工作流执行历史'),
  },
  {
    id: 'sidebar.terminal',
    category: 'ui',
    defaultShortcut: 'Mod+KeyJ',
    icon: 'terminal',
    keywords: ['terminal', 'agent', 'ai', 'shell', 'herdr', 'zhongduan', '终端', '智能体'],
    title: () => tr('切换终端与 AI 面板'),
  },
  {
    id: 'sidebar.settings',
    category: 'settings',
    defaultShortcut: 'Mod+Comma',
    icon: 'settings',
    keywords: ['settings', 'preferences', 'config', 'shezhi', '设置', '偏好'],
    title: () => tr('打开应用设置'),
  },
  {
    id: 'settings.keybindings',
    category: 'settings',
    defaultShortcut: '',
    icon: 'code',
    keywords: ['shortcut', 'hotkey', 'keybinding', 'keyboard', 'kuaijiejian', '快捷键', '按键配置'],
    title: () => tr('自定义快捷键配置'),
    description: () => tr('查看、修改或重置任意命令的快捷键'),
  },
  {
    id: 'canvas.graph',
    category: 'ui',
    defaultShortcut: 'Mod+Shift+KeyG',
    icon: 'network',
    keywords: ['graph', 'mindmap', 'canvas', 'naotu', '脑图', '图谱'],
    title: () => tr('显示 / 隐藏背景脑图'),
  },
  {
    id: 'canvas.filter',
    category: 'canvas',
    defaultShortcut: 'Slash',
    icon: 'funnel',
    keywords: ['filter', 'canvas', 'shaixuan', '筛选', '过滤'],
    title: () => tr('筛选画布笔记'),
  },
  {
    id: 'note.create',
    category: 'canvas',
    defaultShortcut: 'Mod+KeyN',
    icon: 'plus',
    keywords: ['new', 'note', 'create', 'xinjian', '新建笔记'],
    title: () => tr('新建笔记'),
  },
  {
    id: 'folder.create',
    category: 'canvas',
    defaultShortcut: 'Mod+Shift+KeyN',
    icon: 'folder',
    keywords: ['new', 'folder', 'mkdir', 'directory', 'wenjianjia', '新建文件夹'],
    title: () => tr('新建文件夹'),
  },
  {
    id: 'canvas.tile',
    category: 'canvas',
    defaultShortcut: 'Alt+KeyT',
    icon: 'layoutGrid',
    keywords: ['tile', 'arrange', 'grid', 'layout', 'pingpu', '平铺', '整理卡片'],
    title: () => tr('平铺画布上的笔记卡片'),
  },
  {
    id: 'canvas.dockAll',
    category: 'canvas',
    defaultShortcut: 'Alt+KeyM',
    icon: 'dock',
    keywords: ['dock', 'minimize', 'hide', 'shouqi', '收起', '全部收起'],
    title: () => tr('全部卡片收起到 Dock'),
  },
  {
    id: 'canvas.restoreAll',
    category: 'canvas',
    defaultShortcut: 'Alt+Shift+KeyM',
    icon: 'expand',
    keywords: ['restore', 'expand', 'dock', 'zhankai', '展开', '全部展开'],
    title: () => tr('展开 Dock 中所有卡片'),
  },
  {
    id: 'canvas.back',
    category: 'canvas',
    defaultShortcut: 'Alt+ArrowLeft',
    icon: 'left',
    keywords: ['back', 'history', 'prev', 'houtui', '后退', '上一篇'],
    title: () => tr('访问历史：后退'),
  },
  {
    id: 'canvas.forward',
    category: 'canvas',
    defaultShortcut: 'Alt+ArrowRight',
    icon: 'right',
    keywords: ['forward', 'history', 'next', 'qianjin', '前进', '下一篇'],
    title: () => tr('访问历史：前进'),
  },
  {
    id: 'canvas.searchReplace',
    category: 'canvas',
    defaultShortcut: 'Mod+Shift+KeyH',
    icon: 'edit',
    keywords: ['replace', 'find', 'search', 'tihuan', '全库替换', '查找替换'],
    title: () => tr('全库查找与替换'),
  },
  {
    id: 'group.new',
    category: 'workspace',
    defaultShortcut: 'Alt+Digit0',
    icon: 'plus',
    keywords: ['group', 'workspace', 'tab', 'gongzuozu', '新建工作组', '工作区'],
    title: () => tr('新建工作组'),
  },
  {
    id: 'vault.switch',
    category: 'workspace',
    defaultShortcut: 'Mod+KeyO',
    icon: 'folderOpen',
    keywords: ['vault', 'library', 'workspace', 'switch', 'open', 'zhishiku', '切换知识库', '工作区'],
    title: () => tr('切换或新建知识库'),
  },
  {
    id: 'vault.reindex',
    category: 'workspace',
    defaultShortcut: '',
    icon: 'refresh',
    keywords: ['reindex', 'refresh', 'sync', 'index', 'suoyin', '重新索引'],
    title: () => tr('重新索引当前知识库'),
  },
  {
    id: 'theme.toggle',
    category: 'settings',
    defaultShortcut: 'Mod+Shift+KeyL',
    icon: 'moon',
    keywords: ['theme', 'dark', 'light', 'appearance', 'zhuti', '深色', '浅色', '外观'],
    title: () => tr('切换深色 / 浅色外观'),
  },
  {
    id: 'help.shortcuts',
    category: 'settings',
    defaultShortcut: 'Shift+Slash',
    icon: 'help',
    keywords: ['help', 'shortcuts', 'cheatsheet', 'bangzhu', '帮助', '快捷键说明'],
    title: () => tr('查看快捷键与帮助'),
  },
] as const

const DEF_BY_ID = new Map<CommandId, CommandDefinition>(COMMAND_DEFS.map(d => [d.id, d]))

export function categoryLabel(category: CommandCategory): string {
  switch (category) {
    case 'ui': return tr('界面与导航')
    case 'canvas': return tr('笔记与画布')
    case 'workspace': return tr('工作区')
    case 'workflow': return tr('工作流')
    case 'settings': return tr('设置与外观')
  }
}

export function isApplePlatform(
  platform = typeof document !== 'undefined' ? document.documentElement.dataset.platform : undefined,
  browserPlatform = typeof navigator !== 'undefined' ? navigator.platform : '',
): boolean {
  return platform === 'darwin' || (platform !== 'windows' && platform !== 'linux' && /Mac|iPhone|iPad/.test(browserPlatform))
}

const SPECIAL_KEY_LABELS: Record<string, string> = {
  ArrowLeft: '←',
  ArrowRight: '→',
  ArrowUp: '↑',
  ArrowDown: '↓',
  Backslash: '\\',
  Slash: '/',
  Comma: ',',
  Period: '.',
  Semicolon: ';',
  Quote: "'",
  BracketLeft: '[',
  BracketRight: ']',
  Minus: '-',
  Equal: '=',
  Backquote: '`',
  Space: 'Space',
  Enter: 'Enter',
  Backspace: '⌫',
  Delete: 'Del',
  Tab: 'Tab',
  Escape: 'Esc',
}

const ARIA_KEY_NAMES: Record<string, string> = {
  ArrowLeft: 'ArrowLeft',
  ArrowRight: 'ArrowRight',
  ArrowUp: 'ArrowUp',
  ArrowDown: 'ArrowDown',
  Backslash: '\\',
  Slash: '/',
  Comma: ',',
  Period: '.',
  Semicolon: ';',
  Quote: "'",
  BracketLeft: '[',
  BracketRight: ']',
  Minus: '-',
  Equal: '=',
  Backquote: '`',
  Space: 'Space',
  Enter: 'Enter',
  Backspace: 'Backspace',
  Delete: 'Delete',
  Tab: 'Tab',
  Escape: 'Escape',
}

const VALID_CODE = /^(Key[A-Z]|Digit[0-9]|F(?:[1-9]|1[0-2])|Arrow(?:Left|Right|Up|Down)|Backslash|Slash|Comma|Period|Semicolon|Quote|BracketLeft|BracketRight|Minus|Equal|Backquote|Space|Enter|Backspace|Delete|Tab)$/

export function normalizeCombo(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  const parts = trimmed.split('+').map(p => p.trim()).filter(Boolean)
  let mod = false, alt = false, shift = false, code = ''
  for (const p of parts) {
    const lower = p.toLowerCase()
    if (lower === 'mod' || lower === 'ctrl' || lower === 'control' || lower === 'cmd' || lower === 'meta') mod = true
    else if (lower === 'alt' || lower === 'option' || lower === 'opt') alt = true
    else if (lower === 'shift') shift = true
    else if (VALID_CODE.test(p)) code = p
    else if (/^[a-z]$/i.test(p)) code = 'Key' + p.toUpperCase()
    else if (/^[0-9]$/.test(p)) code = 'Digit' + p
    else if (p === '\\') code = 'Backslash'
    else if (p === '/') code = 'Slash'
    else if (p === ',') code = 'Comma'
    else if (p === '.') code = 'Period'
  }
  if (!code) return ''
  const out: string[] = []
  if (mod) out.push('Mod')
  if (alt) out.push('Alt')
  if (shift) out.push('Shift')
  out.push(code)
  return out.join('+')
}

export function eventToCombo(
  e: Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>,
  platform?: string,
  browserPlatform?: string,
): string | null {
  if (!e.code || !VALID_CODE.test(e.code)) return null
  const apple = isApplePlatform(platform, browserPlatform)
  const mod = apple ? e.metaKey : e.ctrlKey
  const parts: string[] = []
  if (mod) parts.push('Mod')
  if (e.altKey) parts.push('Alt')
  if (e.shiftKey) parts.push('Shift')
  parts.push(e.code)
  return parts.join('+')
}

export function matchesCombo(
  e: Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>,
  combo: string,
  platform?: string,
  browserPlatform?: string,
): boolean {
  const norm = normalizeCombo(combo)
  if (!norm) return false
  const parts = norm.split('+')
  const code = parts[parts.length - 1]
  if (e.code !== code) return false
  const wantMod = parts.includes('Mod')
  const wantAlt = parts.includes('Alt')
  const wantShift = parts.includes('Shift')
  const apple = isApplePlatform(platform, browserPlatform)
  const hasMod = apple ? (e.metaKey && !e.ctrlKey) : (e.ctrlKey && !e.metaKey)
  if (wantMod !== hasMod) return false
  if (!wantMod && (e.ctrlKey || e.metaKey)) return false
  return e.altKey === wantAlt && e.shiftKey === wantShift
}

export function formatCombo(combo: string, platform?: string, browserPlatform?: string): string {
  const norm = normalizeCombo(combo)
  if (!norm) return ''
  if (norm === 'Shift+Slash') return '?'
  const apple = isApplePlatform(platform, browserPlatform)
  const parts = norm.split('+')
  const code = parts.pop()!
  const keyText = code.startsWith('Key')
    ? code.slice(3)
    : code.startsWith('Digit')
      ? code.slice(5)
      : (SPECIAL_KEY_LABELS[code] ?? code)
  const mods: string[] = []
  if (parts.includes('Mod')) mods.push(apple ? '⌘' : 'Ctrl')
  if (parts.includes('Alt')) mods.push(apple ? '⌥' : 'Alt')
  if (parts.includes('Shift')) mods.push(apple ? '⇧' : 'Shift')
  if (apple) return mods.join('') + keyText
  return [...mods, keyText].join('+')
}

export function toAriaKeyShortcuts(combo: string, platform?: string, browserPlatform?: string): string | undefined {
  const norm = normalizeCombo(combo)
  if (!norm) return undefined
  const apple = isApplePlatform(platform, browserPlatform)
  const parts = norm.split('+')
  const code = parts.pop()!
  const keyText = code.startsWith('Key')
    ? code.slice(3)
    : code.startsWith('Digit')
      ? code.slice(5)
      : (ARIA_KEY_NAMES[code] ?? code)
  const mods: string[] = []
  if (parts.includes('Mod')) mods.push(apple ? 'Meta' : 'Control')
  if (parts.includes('Alt')) mods.push('Alt')
  if (parts.includes('Shift')) mods.push('Shift')
  return [...mods, keyText].join('+')
}

export function resolveShortcut(id: CommandId, overrides: KeybindingOverrides): string {
  if (Object.prototype.hasOwnProperty.call(overrides, id)) {
    return normalizeCombo(overrides[id] ?? '')
  }
  return DEF_BY_ID.get(id)?.defaultShortcut ?? ''
}

export function withShortcutHint(label: string, combo: string, platform?: string, browserPlatform?: string): string {
  const formatted = formatCombo(combo, platform, browserPlatform)
  return formatted ? `${label} (${formatted})` : label
}

export function findShortcutConflict(
  combo: string,
  targetId: CommandId,
  overrides: KeybindingOverrides,
): CommandId | null {
  const norm = normalizeCombo(combo)
  if (!norm) return null
  for (const def of COMMAND_DEFS) {
    if (def.id === targetId) continue
    if (resolveShortcut(def.id, overrides) === norm) return def.id
  }
  return null
}

export function parseStoredKeybindings(raw: string | null): KeybindingOverrides {
  if (!raw) return {}
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const out: KeybindingOverrides = {}
    for (const def of COMMAND_DEFS) {
      if (Object.prototype.hasOwnProperty.call(parsed, def.id)) {
        const val = parsed[def.id]
        if (typeof val === 'string') {
          const norm = normalizeCombo(val)
          if (norm !== def.defaultShortcut) out[def.id] = norm
        }
      }
    }
    return out
  } catch {
    return {}
  }
}

export function fuzzyScoreText(text: string, token: string): number | null {
  if (!token) return 1
  const hay = text.toLowerCase()
  const needle = token.toLowerCase()
  if (!hay) return null
  if (hay === needle) return 1000
  if (hay.startsWith(needle)) return 760 - Math.min(80, hay.length - needle.length)
  const idx = hay.indexOf(needle)
  if (idx >= 0) {
    const boundary = idx === 0 || /[\s/_.:·\-（(]/.test(hay[idx - 1])
    return (boundary ? 580 : 480) - Math.min(80, idx * 2)
  }
  let pos = 0
  let score = 240
  let consecutive = 0
  for (let i = 0; i < needle.length; i++) {
    const ch = needle[i]
    const found = hay.indexOf(ch, pos)
    if (found < 0) return null
    if (found === pos) {
      consecutive++
      score += 24 + consecutive * 8
    } else {
      consecutive = 0
      score -= Math.min(20, (found - pos) * 2)
    }
    pos = found + 1
  }
  return Math.max(10, score)
}

export function filterCommands(commands: readonly CommandItem[], rawQuery: string): CommandItem[] {
  const clean = rawQuery.replace(/^>\s*/, '').trim()
  if (!clean) return [...commands]
  const tokens = clean.split(/\s+/).filter(Boolean)
  const scored: {cmd: CommandItem; score: number; index: number}[] = []
  commands.forEach((cmd, index) => {
    const fields = [
      {text: cmd.title, weight: 1.35},
      {text: cmd.badge || '', weight: 1.0},
      {text: cmd.description || '', weight: 0.9},
      {text: categoryLabel(cmd.category), weight: 0.85},
      {text: cmd.id, weight: 0.8},
      ...(cmd.keywords ?? []).map(k => ({text: k, weight: 1.1})),
    ]
    let total = 0
    for (const token of tokens) {
      let best: number | null = null
      for (const f of fields) {
        const s = fuzzyScoreText(f.text, token)
        if (s !== null) {
          const weighted = s * f.weight
          if (best === null || weighted > best) best = weighted
        }
      }
      if (best === null) return
      total += best
    }
    scored.push({cmd, score: total, index})
  })
  scored.sort((a, b) => b.score - a.score || a.index - b.index)
  return scored.map(s => s.cmd)
}
