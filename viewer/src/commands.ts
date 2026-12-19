import {tr} from './i18n.ts'

export type CommandCategory = 'ui' | 'canvas' | 'workspace' | 'workflow' | 'settings'
export type LeaderKey = 'Space' | 'Comma' | 'Backslash' | 'Semicolon'

export const DEFAULT_LEADER_KEY: LeaderKey = 'Space'
export const LEADER_TOKEN = '<Leader>'
export const KEYBINDINGS_STORAGE_KEY = 'wuwei.keybindings.v2'
export const LEADER_STORAGE_KEY = 'wuwei.leader.v1'

export const LEADER_OPTIONS: readonly {id: LeaderKey; label: string; short: string}[] = [
  {id: 'Space', label: 'Space (SPC)', short: 'SPC'},
  {id: 'Comma', label: ', (Comma)', short: ','},
  {id: 'Backslash', label: '\\ (Backslash)', short: '\\'},
  {id: 'Semicolon', label: '; (Semicolon)', short: ';'},
]

export type CommandId =
  | 'palette.open'
  | 'palette.commands'
  | 'vault.findByName'
  | 'vault.grep'
  | 'note.relations'
  | 'views.picker'
  | 'note.openTarget'
  | 'note.findForward'
  | 'note.findBackward'
  | 'note.findNext'
  | 'note.findPrev'
  | 'note.scrollDown'
  | 'note.scrollUp'
  | 'note.halfPageDown'
  | 'note.halfPageUp'
  | 'note.scrollTop'
  | 'note.scrollBottom'
  | 'note.prevHeading'
  | 'note.nextHeading'
  | 'note.toggleSource'
  | 'card.left'
  | 'card.right'
  | 'card.focusLeft'
  | 'card.focusRight'
  | 'card.up'
  | 'card.down'
  | 'card.prev'
  | 'card.next'
  | 'card.switchOpen'
  | 'focus.left'
  | 'focus.right'
  | 'focus.up'
  | 'focus.down'
  | 'card.grow'
  | 'card.shrink'
  | 'card.fullscreen'
  | 'card.center'
  | 'card.minimize'
  | 'dock.focus'
  | 'dock.restore'
  | 'card.close'
  | 'sidebar.views'
  | 'sidebar.schema'
  | 'sidebar.workflows'
  | 'sidebar.terminal'
  | 'terminal.toggle'
  | 'terminal.open'
  | 'terminal.toCanvas'
  | 'terminal.escapeFocus'
  | 'agent.workspace'
  | 'agent.usage'
  | 'git.pull'
  | 'git.commit'
  | 'git.diff'
  | 'git.push'
  | 'sidebar.settings'
  | 'canvas.graph'
  | 'canvas.filter'
  | 'note.create'
  | 'note.copyPath'
  | 'note.copyRelPath'
  | 'note.revealInFinder'
  | 'folder.create'
  | 'canvas.tile'
  | 'canvas.dockAll'
  | 'canvas.restoreAll'
  | 'canvas.back'
  | 'canvas.forward'
  | 'canvas.searchReplace'
  | 'group.new'
  | 'workspace.notes'
  | 'group.prev'
  | 'group.next'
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
  /** Optional single-stroke global chord (e.g. Ctrl+K) that also triggers even inside inputs. */
  globalChord?: string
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

export const COMMAND_DEFS: readonly CommandDefinition[] = [
  {
    id: 'palette.open',
    category: 'ui',
    defaultShortcut: '<Leader> KeyF KeyF',
    globalChord: 'Mod+KeyK',
    icon: 'search',
    keywords: ['search', 'command', 'palette', 'find', 'files', 'ff', 'sousuo', 'mingling', '搜索', '命令'],
    title: () => tr('打开搜索与命令面板'),
    description: () => tr('搜索笔记、关联关系或模糊执行快捷命令'),
  },
  {
    id: 'palette.commands',
    category: 'ui',
    defaultShortcut: '<Leader> Shift+Semicolon',
    globalChord: 'Mod+Shift+KeyP',
    icon: 'bolt',
    keywords: ['command', 'palette', 'action', 'colon', 'mingling', '命令面板', '快捷命令'],
    title: () => tr('打开快捷命令面板'),
    description: () => tr('直接浏览并执行所有主界面、工作区与工作流命令'),
  },
  {
    id: 'vault.findByName',
    category: 'ui',
    defaultShortcut: '<Leader> <Leader>',
    icon: 'file',
    keywords: ['find', 'file', 'name', 'title', 'quick open', 'fuzzy', 'space', 'mingcheng', '按名称查找笔记', '文件名'],
    title: () => tr('按名称查找笔记'),
    description: () => tr('按笔记标题或路径瞬间模糊查找并打开（LazyVim SPC SPC）'),
  },
  {
    id: 'vault.grep',
    category: 'ui',
    defaultShortcut: '<Leader> Slash',
    icon: 'search',
    keywords: ['grep', 'live grep', 'global search', 'fulltext', 'quanwen', '全局搜索', '全文查找'],
    title: () => tr('全局全文搜索'),
    description: () => tr('在当前知识库所有笔记正文中进行逐行全局搜索'),
  },
  {
    id: 'note.relations',
    category: 'canvas',
    defaultShortcut: 'KeyG KeyR',
    icon: 'link',
    keywords: ['relation', 'references', 'gr', 'tree', 'treesitter', 'links', 'backlinks', 'guanlian', '关系树', '关联笔记'],
    title: () => tr('打开当前笔记关系树（Relation）'),
    description: () => tr('类 Treesitter 分组浮窗浏览出入链与实时预览，支持 hjkl 下钻与 g SPC 打开'),
  },
  {
    id: 'views.picker',
    category: 'ui',
    defaultShortcut: 'KeyG KeyV',
    icon: 'funnel',
    keywords: ['views', 'quick views', 'gv', 'treesitter', 'filter', 'saved', 'kuaijieshitu', '快捷视图', '视图树'],
    title: () => tr('打开快捷视图树（Quick Views）'),
    description: () => tr('选择已保存的快捷视图，以类 Treesitter 树形浮窗预览并直接操作笔记'),
  },
  {
    id: 'note.openTarget',
    category: 'canvas',
    defaultShortcut: 'KeyG Space',
    icon: 'right',
    keywords: ['open', 'goto', 'zed', 'g space', 'link', 'follow', 'dakai', '打开目标笔记', '直达'],
    title: () => tr('快速打开目标笔记 / 链接'),
    description: () => tr('借鉴 Zed g Space：打开当前指向的链接、脑图节点或展开当前笔记'),
  },
  {
    id: 'note.findForward',
    category: 'canvas',
    defaultShortcut: 'Slash',
    icon: 'search',
    keywords: ['find', 'search', 'forward', 'in note', 'chazhao', '当前笔记查找', '正向查找'],
    title: () => tr('当前笔记内查找（正向）'),
    description: () => tr('在当前打开的笔记中高亮匹配并跳转到首个匹配行'),
  },
  {
    id: 'note.findBackward',
    category: 'canvas',
    defaultShortcut: 'Shift+Slash',
    icon: 'search',
    keywords: ['find', 'search', 'backward', 'reverse', 'daoxu', '当前笔记倒序查找', '反向查找'],
    title: () => tr('当前笔记内查找（倒序）'),
    description: () => tr('在当前打开的笔记中倒序高亮查找并跳转到匹配行'),
  },
  {
    id: 'note.findNext',
    category: 'canvas',
    defaultShortcut: 'KeyN',
    icon: 'down',
    keywords: ['find', 'next', 'match', 'motion', '下一个匹配'],
    title: () => tr('笔记内查找：下一个匹配'),
  },
  {
    id: 'note.findPrev',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyN',
    icon: 'arrowUp',
    keywords: ['find', 'prev', 'previous', 'match', 'motion', '上一个匹配'],
    title: () => tr('笔记内查找：上一个匹配'),
  },
  {
    id: 'note.scrollDown',
    category: 'canvas',
    defaultShortcut: 'KeyJ',
    icon: 'down',
    keywords: ['scroll', 'down', 'motion', 'nvim', 'j', '向下滚动'],
    title: () => tr('当前笔记向下滚动'),
  },
  {
    id: 'note.scrollUp',
    category: 'canvas',
    defaultShortcut: 'KeyK',
    icon: 'arrowUp',
    keywords: ['scroll', 'up', 'motion', 'nvim', 'k', '向上滚动'],
    title: () => tr('当前笔记向上滚动'),
  },
  {
    id: 'note.halfPageDown',
    category: 'canvas',
    defaultShortcut: 'Mod+KeyD',
    icon: 'down',
    keywords: ['page', 'half', 'down', 'scroll', 'ctrl+d', '向下翻半页'],
    title: () => tr('当前笔记向下翻半页'),
  },
  {
    id: 'note.halfPageUp',
    category: 'canvas',
    defaultShortcut: 'Mod+KeyU',
    icon: 'arrowUp',
    keywords: ['page', 'half', 'up', 'scroll', 'ctrl+u', '向上翻半页'],
    title: () => tr('当前笔记向上翻半页'),
  },
  {
    id: 'note.scrollTop',
    category: 'canvas',
    defaultShortcut: 'KeyG KeyG',
    icon: 'arrowUp',
    keywords: ['top', 'start', 'gg', 'motion', '顶部', '回到顶部'],
    title: () => tr('跳转到当前笔记顶部'),
  },
  {
    id: 'note.scrollBottom',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyG',
    icon: 'down',
    keywords: ['bottom', 'end', 'G', 'motion', '底部', '跳到底部'],
    title: () => tr('跳转到当前笔记底部'),
  },
  {
    id: 'note.prevHeading',
    category: 'canvas',
    defaultShortcut: 'BracketLeft BracketLeft',
    icon: 'arrowUp',
    keywords: ['heading', 'section', 'prev', 'outline', 'motion', '上一个标题'],
    title: () => tr('跳转到上一个标题'),
  },
  {
    id: 'note.nextHeading',
    category: 'canvas',
    defaultShortcut: 'BracketRight BracketRight',
    icon: 'down',
    keywords: ['heading', 'section', 'next', 'outline', 'motion', '下一个标题'],
    title: () => tr('跳转到下一个标题'),
  },
  {
    id: 'note.toggleSource',
    category: 'canvas',
    defaultShortcut: 'KeyI',
    icon: 'edit',
    keywords: ['insert', 'edit', 'source', 'markdown', '源码', '编辑模式'],
    title: () => tr('切换当前笔记源码编辑模式'),
  },
  {
    id: 'card.left',
    category: 'canvas',
    defaultShortcut: 'KeyH',
    icon: 'left',
    keywords: ['card', 'left', 'prev', 'hjkl', 'h', 'tab', '左侧卡片'],
    title: () => tr('聚焦左侧卡片 / 上一标签'),
  },
  {
    id: 'card.right',
    category: 'canvas',
    defaultShortcut: 'KeyL',
    icon: 'right',
    keywords: ['card', 'right', 'next', 'hjkl', 'l', 'tab', '右侧卡片'],
    title: () => tr('聚焦右侧卡片 / 下一标签'),
  },
  {
    id: 'card.focusLeft',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyH',
    icon: 'left',
    keywords: ['card', 'left', 'focus', 'switch', 'space h', '切换左侧笔记'],
    title: () => tr('切换到左侧笔记（SPC h）'),
  },
  {
    id: 'card.focusRight',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyL',
    icon: 'right',
    keywords: ['card', 'right', 'focus', 'switch', 'space l', '切换右侧笔记'],
    title: () => tr('切换到右侧笔记（SPC l）'),
  },
  {
    id: 'card.up',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyK',
    icon: 'arrowUp',
    keywords: ['card', 'up', 'above', 'spatial', 'hjkl', 'K', '上方卡片'],
    title: () => tr('聚焦上方笔记卡片'),
  },
  {
    id: 'card.down',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyJ',
    icon: 'down',
    keywords: ['card', 'down', 'below', 'spatial', 'hjkl', 'J', '下方卡片'],
    title: () => tr('聚焦下方笔记卡片'),
  },
  {
    id: 'card.prev',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyH',
    icon: 'left',
    keywords: ['card', 'buffer', 'prev', 'left', 'focus', 'H', '上一张卡片'],
    title: () => tr('聚焦上一张笔记卡片'),
  },
  {
    id: 'card.next',
    category: 'canvas',
    defaultShortcut: 'Shift+KeyL',
    icon: 'right',
    keywords: ['card', 'buffer', 'next', 'right', 'focus', 'L', '下一张卡片'],
    title: () => tr('聚焦下一张笔记卡片'),
  },
  {
    id: 'card.switchOpen',
    category: 'canvas',
    defaultShortcut: 'Alt+Tab',
    globalChord: 'Alt+Tab',
    icon: 'layers',
    keywords: ['switch', 'tab', 'alt+tab', 'ctrl+tab', 'open', 'buffer', '切换已打开笔记'],
    title: () => tr('在已打开的笔记间切换'),
    description: () => tr('支持 Alt+Tab 或 Ctrl+Tab（Windows 推荐）在已打开的笔记间顺序切换'),
  },
  {
    id: 'focus.left',
    category: 'canvas',
    defaultShortcut: 'Shift+ArrowLeft',
    icon: 'left',
    keywords: ['focus', 'left', 'shift+left', 'spatial', 'terminal', 'card', '向左切换'],
    title: () => tr('向左切换画布卡片 / 终端'),
  },
  {
    id: 'focus.right',
    category: 'canvas',
    defaultShortcut: 'Shift+ArrowRight',
    icon: 'right',
    keywords: ['focus', 'right', 'shift+right', 'spatial', 'terminal', 'card', '向右切换'],
    title: () => tr('向右切换画布卡片 / 终端'),
  },
  {
    id: 'focus.up',
    category: 'canvas',
    defaultShortcut: 'Shift+ArrowUp',
    icon: 'arrowUp',
    keywords: ['focus', 'up', 'shift+up', 'spatial', 'terminal', 'card', '向上切换'],
    title: () => tr('向上切换画布卡片 / 终端'),
  },
  {
    id: 'focus.down',
    category: 'canvas',
    defaultShortcut: 'Shift+ArrowDown',
    icon: 'down',
    keywords: ['focus', 'down', 'shift+down', 'spatial', 'terminal', 'card', '向下切换'],
    title: () => tr('向下切换画布卡片 / 终端'),
  },
  {
    id: 'card.grow',
    category: 'canvas',
    defaultShortcut: 'Mod+Equal',
    icon: 'plus',
    keywords: ['grow', 'expand', 'resize', 'bigger', 'maximize', 'ctrl+', '放大当前笔记', '铺满'],
    title: () => tr('放大当前笔记（其余缩小直至铺满）'),
    description: () => tr('按 Ctrl++ / Ctrl+= 逐步放大当前焦点笔记并缩小其余笔记，直至铺满画布'),
  },
  {
    id: 'card.shrink',
    category: 'canvas',
    defaultShortcut: 'Mod+Minus',
    icon: 'dock',
    keywords: ['shrink', 'smaller', 'resize', 'restore', 'ctrl-', '缩小当前笔记'],
    title: () => tr('缩小当前笔记（其余卡片展开）'),
    description: () => tr('按 Ctrl+- 逐步缩小当前焦点笔记并恢复其余笔记显示空间'),
  },
  {
    id: 'card.fullscreen',
    category: 'canvas',
    defaultShortcut: 'Mod+Enter',
    globalChord: 'Mod+Enter',
    icon: 'expand',
    keywords: ['fullscreen', 'maximize', 'restore', 'expand', 'ctrl+enter', '全屏', '还原'],
    title: () => tr('全屏 / 还原当前笔记'),
    description: () => tr('按 Ctrl+Enter 将当前焦点笔记全屏展示，再次按下即还原原尺寸'),
  },
  {
    id: 'card.center',
    category: 'canvas',
    defaultShortcut: 'KeyZ KeyZ',
    icon: 'focus',
    keywords: ['center', 'focus', 'zz', 'viewport', '居中当前卡片'],
    title: () => tr('将当前卡片居中显示'),
  },
  {
    id: 'card.minimize',
    category: 'canvas',
    defaultShortcut: 'KeyZ KeyM',
    globalChord: 'Mod+ArrowDown',
    icon: 'dock',
    keywords: ['fold', 'minimize', 'dock', 'zm', 'ctrl+down', '最小化', '收起当前卡片'],
    title: () => tr('最小化当前笔记到 Dock'),
    description: () => tr('按 Ctrl+↓ 或 z m 将当前笔记最小化收起到 Dock'),
  },
  {
    id: 'dock.focus',
    category: 'canvas',
    defaultShortcut: 'KeyG KeyM',
    icon: 'layers',
    keywords: ['dock', 'minimized', 'focus', 'gm', '最小化区', '切换到最小化区'],
    title: () => tr('切换到最小化区（Dock）'),
    description: () => tr('聚焦底部最小化区，支持 h/l 或 ←/→ 选择，按 Ctrl+↑ 或回车打开'),
  },
  {
    id: 'dock.restore',
    category: 'canvas',
    defaultShortcut: 'Mod+ArrowUp',
    globalChord: 'Mod+ArrowUp',
    icon: 'arrowUp',
    keywords: ['dock', 'restore', 'open', 'unminimize', 'ctrl+up', '恢复最小化', '打开最小化笔记'],
    title: () => tr('从最小化区恢复 / 打开笔记'),
    description: () => tr('在最小化区按 Ctrl+↑ 打开选中笔记，或在画布直接恢复最近最小化的笔记'),
  },
  {
    id: 'card.close',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyB KeyD',
    globalChord: 'Mod+KeyW',
    icon: 'close',
    keywords: ['buffer', 'delete', 'close', 'bd', 'ctrl+w', '关闭当前卡片', '关闭笔记'],
    title: () => tr('关闭当前笔记卡片'),
    description: () => tr('支持 Ctrl+W 或 SPC b d 直接关闭当前焦点笔记'),
  },
  {
    id: 'sidebar.views',
    category: 'ui',
    defaultShortcut: '<Leader> KeyE',
    icon: 'groups',
    keywords: ['explorer', 'sidebar', 'views', 'folders', 'quick views', 'celan', '快捷视图', '目录', '侧栏'],
    title: () => tr('切换快捷视图侧栏'),
  },
  {
    id: 'sidebar.schema',
    category: 'ui',
    defaultShortcut: '<Leader> KeyS KeyM',
    icon: 'layers',
    keywords: ['schema', 'entity', 'structure', 'map', 'er', 'graph', 'jiegou', '结构', '实体', '关系图'],
    title: () => tr('打开 / 关闭知识库结构（Schema）'),
  },
  {
    id: 'sidebar.workflows',
    category: 'workflow',
    defaultShortcut: '<Leader> KeyA KeyS',
    icon: 'workflow',
    keywords: ['workflow', 'automation', 'status', 'schedule', 'run', 'gzl', 'gongzuoliu', '工作流', '状态', '巡检'],
    title: () => tr('查看工作流实时状态'),
    description: () => tr('展开工作流侧栏查看运行中、待审批、定时计划与最近记录'),
  },
  {
    id: 'workflow.designer',
    category: 'workflow',
    defaultShortcut: '<Leader> KeyA KeyD',
    icon: 'workflow',
    keywords: ['workflow', 'designer', 'editor', 'automation', 'shejiqi', '工作流设计器', '编排'],
    title: () => tr('打开工作流可视化设计器'),
  },
  {
    id: 'workflow.runs',
    category: 'workflow',
    defaultShortcut: '<Leader> KeyA KeyR',
    icon: 'clock',
    keywords: ['workflow', 'runs', 'history', 'trace', 'log', 'jilu', '运行记录', '历史'],
    title: () => tr('查看工作流执行历史'),
  },
  {
    id: 'sidebar.terminal',
    category: 'ui',
    defaultShortcut: '<Leader> KeyT KeyT',
    globalChord: 'Mod+KeyJ',
    icon: 'terminal',
    keywords: ['terminal', 'agent', 'ai', 'shell', 'herdr', 'zhongduan', '终端', '智能体'],
    title: () => tr('切换终端与 AI 面板'),
  },
  {
    id: 'terminal.toggle',
    category: 'workspace',
    defaultShortcut: 'Mod+Slash',
    globalChord: 'Mod+Slash',
    icon: 'terminal',
    keywords: ['terminal', 'toggle', 'workspace', 'vault', 'ctrl+/', 'shell', 'zhongduan', '切换工作区终端', '开关终端'],
    title: () => tr('切换当前工作区终端（Ctrl+/）'),
    description: () => tr('显示或隐藏与当前知识库和工作组关联的终端，终端内按 Ctrl+/ 也可直接收起'),
  },
  {
    id: 'terminal.open',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG KeyT',
    icon: 'terminal',
    keywords: ['terminal', 'shell', 'open', 'gt', 'zhongduan', '打开终端', '命令行'],
    title: () => tr('打开终端（Shell）'),
    description: () => tr('在当前知识库工作区直接打开或聚焦交互式 Shell 终端'),
  },
  {
    id: 'terminal.toCanvas',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyT KeyC',
    icon: 'terminal',
    keywords: ['terminal', 'canvas', 'pin', 'tc', 'zhongduan', '终端放到画布', '画布终端'],
    title: () => tr('将终端放到画布上（SPC t c）'),
    description: () => tr('把当前工作区终端固定为画布卡片（无终端时自动新建 Shell 并放到画布）'),
  },
  {
    id: 'terminal.escapeFocus',
    category: 'ui',
    defaultShortcut: 'Mod+Backslash',
    icon: 'left',
    keywords: ['terminal', 'escape', 'blur', 'focus', 'leave', 'toggle', 'sidebar', 'normal', 'zhongduan', '切换焦点', '离开终端焦点', '画布与终端'],
    title: () => tr('切换画布 / 终端（侧栏）焦点'),
    description: () => tr('在画布与终端/左侧栏之间一键切换焦点，可在快捷键设置中自定义'),
  },
  {
    id: 'agent.workspace',
    category: 'workspace',
    defaultShortcut: 'KeyG KeyA',
    icon: 'terminal',
    keywords: ['agent', 'workspace', 'ga', 'ai', 'codex', 'claude', 'agy', 'terminal', '工作区agent', '打开agent'],
    title: () => tr('打开当前工作区 Agent'),
    description: () => tr('直接聚焦或启动当前工作组的 AI Agent 会话与终端'),
  },
  {
    id: 'agent.usage',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG KeyU',
    icon: 'clock',
    keywords: ['usage', 'quota', 'limit', 'remaining', 'credits', 'agent', 'agy', 'codex', 'claude', 'gemini', 'edu', 'yongliang', '额度', '用量', '剩余'],
    title: () => tr('查看 Agent 用量与剩余额度'),
    description: () => tr('汇总各 Agent（Antigravity / Codex / Claude / Gemini）的剩余额度、重置时间与近期用量'),
  },
  {
    id: 'git.pull',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG KeyP',
    icon: 'download',
    keywords: ['git', 'pull', 'sync', 'fetch', 'gp', '拉取', '同步'],
    title: () => tr('Git Pull（拉取远端变更）'),
    description: () => tr('在当前知识库仓库执行 git pull 并自动刷新索引'),
  },
  {
    id: 'git.commit',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG KeyC',
    icon: 'check',
    keywords: ['git', 'commit', 'status', 'stage', 'gc', '提交', '变更'],
    title: () => tr('Git Commit（查看变更并提交）'),
    description: () => tr('查看当前仓库修改文件、填写提交说明并一键提交或推送'),
  },
  {
    id: 'git.diff',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG KeyD',
    icon: 'code',
    keywords: ['git', 'diff', 'patch', 'changes', 'gd', '差异', '对比'],
    title: () => tr('Git Diff（查看变更差异）'),
    description: () => tr('以双栏视图查看当前仓库所有修改与新增文件的逐行 Diff'),
  },
  {
    id: 'git.push',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyG Shift+KeyP',
    icon: 'arrowUp',
    keywords: ['git', 'push', 'remote', 'gP', '推送', '上传'],
    title: () => tr('Git Push（推送到远端）'),
    description: () => tr('将当前知识库仓库的本地提交推送到远端分支'),
  },
  {
    id: 'sidebar.settings',
    category: 'settings',
    defaultShortcut: '<Leader> KeyU KeyS',
    icon: 'settings',
    keywords: ['settings', 'preferences', 'config', 'shezhi', '设置', '偏好'],
    title: () => tr('打开应用设置'),
  },
  {
    id: 'settings.keybindings',
    category: 'settings',
    defaultShortcut: '<Leader> KeyU KeyK',
    icon: 'code',
    keywords: ['shortcut', 'hotkey', 'keybinding', 'keymap', 'leader', 'nvim', 'kuaijiejian', '快捷键', '按键配置'],
    title: () => tr('自定义快捷键配置'),
    description: () => tr('查看、修改或重置任意命令的快捷键与 Leader 键'),
  },
  {
    id: 'canvas.graph',
    category: 'ui',
    defaultShortcut: '<Leader> KeyU KeyG',
    icon: 'network',
    keywords: ['graph', 'mindmap', 'canvas', 'toggle', 'naotu', '脑图', '图谱'],
    title: () => tr('显示 / 隐藏背景脑图'),
  },
  {
    id: 'canvas.filter',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyF KeyG',
    icon: 'funnel',
    keywords: ['filter', 'graph', 'canvas', 'shaixuan', '筛选画布', '过滤脑图'],
    title: () => tr('筛选画布脑图节点'),
  },
  {
    id: 'note.create',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyN KeyN',
    globalChord: 'Mod+KeyN',
    icon: 'plus',
    keywords: ['new', 'note', 'create', 'xinjian', '新建笔记'],
    title: () => tr('新建笔记'),
  },
  {
    id: 'note.copyPath',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyY KeyP',
    icon: 'copy',
    keywords: ['copy', 'path', 'absolute', 'yank', 'yp', 'fuzhi', '复制路径', '复制绝对路径'],
    title: () => tr('复制绝对路径（SPC y p）'),
    description: () => tr('复制当前焦点笔记、目录或知识库的完整本地路径'),
  },
  {
    id: 'note.copyRelPath',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyY KeyR',
    icon: 'copy',
    keywords: ['copy', 'relative', 'path', 'yank', 'yr', 'xiangdui', '复制相对路径', '相对路径'],
    title: () => tr('复制相对路径（SPC y r）'),
    description: () => tr('复制当前焦点笔记或目录相对于知识库根目录的路径'),
  },
  {
    id: 'note.revealInFinder',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyF KeyO',
    icon: 'folderOpen',
    keywords: ['finder', 'explorer', 'reveal', 'open', 'folder', 'show', 'fo', 'fangda', '访达', '资源管理器', '在访达中显示', '打开所在目录'],
    title: () => tr('在访达 / 资源管理器中显示（SPC f o）'),
    description: () => tr('在系统文件管理器（Finder / Explorer）中定位当前笔记或目录'),
  },
  {
    id: 'folder.create',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyN KeyD',
    icon: 'folder',
    keywords: ['new', 'folder', 'mkdir', 'directory', 'wenjianjia', '新建文件夹'],
    title: () => tr('新建文件夹'),
  },
  {
    id: 'canvas.tile',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyF KeyM',
    icon: 'layoutGrid',
    keywords: ['tile', 'format', 'fm', 'arrange', 'grid', 'layout', 'canvas', 'pingpu', '平铺', '整理卡片'],
    title: () => tr('平铺画布上的笔记卡片'),
  },
  {
    id: 'canvas.dockAll',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyC KeyM',
    icon: 'dock',
    keywords: ['dock', 'minimize', 'hide', 'canvas', 'shouqi', '收起', '全部收起'],
    title: () => tr('全部卡片收起到 Dock'),
  },
  {
    id: 'canvas.restoreAll',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyC KeyR',
    icon: 'expand',
    keywords: ['restore', 'expand', 'dock', 'canvas', 'zhankai', '展开', '全部展开'],
    title: () => tr('展开 Dock 中所有卡片'),
  },
  {
    id: 'canvas.back',
    category: 'canvas',
    defaultShortcut: 'BracketLeft KeyH',
    icon: 'left',
    keywords: ['back', 'history', 'prev', 'motion', 'houtui', '后退', '上一篇'],
    title: () => tr('访问历史：后退'),
  },
  {
    id: 'canvas.forward',
    category: 'canvas',
    defaultShortcut: 'BracketRight KeyH',
    icon: 'right',
    keywords: ['forward', 'history', 'next', 'motion', 'qianjin', '前进', '下一篇'],
    title: () => tr('访问历史：前进'),
  },
  {
    id: 'canvas.searchReplace',
    category: 'canvas',
    defaultShortcut: '<Leader> KeyS KeyR',
    icon: 'edit',
    keywords: ['replace', 'find', 'search', 'substitute', 'tihuan', '全库替换', '查找替换'],
    title: () => tr('全库查找与替换'),
  },
  {
    id: 'group.new',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyW KeyN',
    icon: 'plus',
    keywords: ['group', 'workspace', 'tab', 'new', 'gongzuozu', '新建工作组', '工作区'],
    title: () => tr('新建工作组'),
  },
  {
    id: 'workspace.notes',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyW KeyL',
    icon: 'groups',
    keywords: ['workspace', 'buffers', 'list', 'notes', 'wl', 'treesitter', '工作区笔记', '列表'],
    title: () => tr('列出当前工作区笔记（SPC w l）'),
    description: () => tr('以树形浮窗查看当前工作区全部笔记，支持 j/k 切换、回车聚焦、d 移除'),
  },
  {
    id: 'group.prev',
    category: 'workspace',
    defaultShortcut: 'BracketLeft KeyB',
    icon: 'left',
    keywords: ['group', 'workspace', 'prev', 'buffer', 'motion', '上一个工作组', '切换工作组'],
    title: () => tr('切换到上一个工作组'),
  },
  {
    id: 'group.next',
    category: 'workspace',
    defaultShortcut: 'BracketRight KeyB',
    icon: 'right',
    keywords: ['group', 'workspace', 'next', 'buffer', 'motion', '下一个工作组', '切换工作组'],
    title: () => tr('切换到下一个工作组'),
  },
  {
    id: 'vault.switch',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyW KeyV',
    icon: 'folderOpen',
    keywords: ['vault', 'library', 'workspace', 'switch', 'open', 'zhishiku', '切换知识库', '工作区'],
    title: () => tr('切换或新建知识库'),
  },
  {
    id: 'vault.reindex',
    category: 'workspace',
    defaultShortcut: '<Leader> KeyW KeyR',
    icon: 'refresh',
    keywords: ['reindex', 'refresh', 'sync', 'index', 'suoyin', '重新索引'],
    title: () => tr('重新索引当前知识库'),
  },
  {
    id: 'theme.toggle',
    category: 'settings',
    defaultShortcut: '<Leader> KeyU KeyT',
    icon: 'moon',
    keywords: ['theme', 'dark', 'light', 'appearance', 'ui', 'zhuti', '深色', '浅色', '外观'],
    title: () => tr('切换深色 / 浅色外观'),
  },
  {
    id: 'help.shortcuts',
    category: 'settings',
    defaultShortcut: 'KeyG Shift+Slash',
    icon: 'help',
    keywords: ['help', 'tutorial', 'guide', 'nvim', 'shortcuts', 'cheatsheet', 'keymap', 'jiaocheng', '教程', '帮助', '快捷键说明'],
    title: () => tr('打开 Neovim 教程与快捷键指南'),
    description: () => tr('交互式上手练习与完整 Leader / Motion 速查表'),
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

export function parseLeaderKey(raw: string | null): LeaderKey {
  if (raw === 'Space' || raw === 'Comma' || raw === 'Backslash' || raw === 'Semicolon') return raw
  return DEFAULT_LEADER_KEY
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
  Space: 'SPC',
  Enter: 'CR',
  Backspace: 'BS',
  Delete: 'Del',
  Tab: 'Tab',
  Escape: 'Esc',
}

const SHIFTED_SYMBOLS: Record<string, string> = {
  Semicolon: ':',
  Slash: '?',
  Comma: '<',
  Period: '>',
  BracketLeft: '{',
  BracketRight: '}',
  Minus: '_',
  Equal: '+',
  Backslash: '|',
  Quote: '"',
  Backquote: '~',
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

const VALID_CODE = /^(Key[A-Z]|Digit[0-9]|F(?:[1-9]|1[0-2])|Arrow(?:Left|Right|Up|Down)|Backslash|Slash|Comma|Period|Semicolon|Quote|BracketLeft|BracketRight|Minus|Equal|Backquote|Space|Enter|Backspace|Delete|Tab|Escape)$/

export function normalizeStroke(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  if (trimmed.toLowerCase() === '<leader>' || trimmed.toLowerCase() === 'leader') return LEADER_TOKEN
  const parts = trimmed.split('+').map(p => p.trim()).filter(Boolean)
  let mod = false, alt = false, shift = false, code = ''
  for (const p of parts) {
    const lower = p.toLowerCase()
    if (lower === 'mod' || lower === 'ctrl' || lower === 'control' || lower === 'cmd' || lower === 'meta') mod = true
    else if (lower === 'alt' || lower === 'option' || lower === 'opt') alt = true
    else if (lower === 'shift') shift = true
    else if (VALID_CODE.test(p)) code = p
    else if (/^[a-z]$/.test(p)) code = 'Key' + p.toUpperCase()
    else if (/^[A-Z]$/.test(p)) { shift = true; code = 'Key' + p }
    else if (/^[0-9]$/.test(p)) code = 'Digit' + p
    else if (p === '\\') code = 'Backslash'
    else if (p === '/') code = 'Slash'
    else if (p === '?') { shift = true; code = 'Slash' }
    else if (p === ',') code = 'Comma'
    else if (p === '.') code = 'Period'
    else if (p === ';') code = 'Semicolon'
    else if (p === ':') { shift = true; code = 'Semicolon' }
    else if (p === '[') code = 'BracketLeft'
    else if (p === ']') code = 'BracketRight'
  }
  if (!code) return ''
  const out: string[] = []
  if (mod) out.push('Mod')
  if (alt) out.push('Alt')
  if (shift) out.push('Shift')
  out.push(code)
  return out.join('+')
}

export function normalizeSequence(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  const tokens = trimmed.split(/\s+/).slice(0, 3).map(normalizeStroke)
  if (!tokens.length || tokens.some(t => !t)) return ''
  return tokens.join(' ')
}

export const normalizeCombo = normalizeSequence

export function eventToStroke(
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

export const eventToCombo = eventToStroke

export function isModifiedStroke(stroke: string): boolean {
  return stroke.includes('Mod+') || stroke.includes('Alt+')
}

export function expandSequence(seq: string, leaderKey: LeaderKey = DEFAULT_LEADER_KEY): string[] {
  const norm = normalizeSequence(seq)
  if (!norm) return []
  return norm.split(' ').map(s => (s === LEADER_TOKEN ? leaderKey : s))
}

export function matchesCombo(
  e: Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>,
  combo: string,
  platform?: string,
  browserPlatform?: string,
): boolean {
  const stroke = eventToStroke(e, platform, browserPlatform)
  if (!stroke) return false
  const norm = normalizeStroke(combo)
  return !!norm && stroke === norm
}

export function formatStroke(
  stroke: string,
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
  platform?: string,
  browserPlatform?: string,
): string {
  const norm = normalizeStroke(stroke)
  if (!norm) return ''
  if (norm === LEADER_TOKEN) {
    return LEADER_OPTIONS.find(o => o.id === leaderKey)?.short ?? 'SPC'
  }
  const apple = isApplePlatform(platform, browserPlatform)
  const parts = norm.split('+')
  const code = parts.pop()!
  const hasMod = parts.includes('Mod')
  const hasAlt = parts.includes('Alt')
  const hasShift = parts.includes('Shift')

  if (!hasMod && !hasAlt) {
    if (hasShift && SHIFTED_SYMBOLS[code]) return SHIFTED_SYMBOLS[code]
    if (code.startsWith('Key')) {
      const ch = code.slice(3)
      return hasShift ? ch.toUpperCase() : ch.toLowerCase()
    }
    if (code.startsWith('Digit') && !hasShift) return code.slice(5)
    if (!hasShift && SPECIAL_KEY_LABELS[code]) return SPECIAL_KEY_LABELS[code]
  }

  const keyText = code.startsWith('Key')
    ? code.slice(3)
    : code.startsWith('Digit')
      ? code.slice(5)
      : (SPECIAL_KEY_LABELS[code] ?? code)
  const mods: string[] = []
  if (hasMod) mods.push(apple ? '⌘' : 'Ctrl')
  if (hasAlt) mods.push(apple ? '⌥' : 'Alt')
  if (hasShift) mods.push(apple ? '⇧' : 'Shift')
  if (apple) return mods.join('') + keyText
  return [...mods, keyText].join('+')
}

export function formatCombo(
  sequence: string,
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
  platform?: string,
  browserPlatform?: string,
): string {
  const norm = normalizeSequence(sequence)
  if (!norm) return ''
  return norm.split(' ').map(s => formatStroke(s, leaderKey, platform, browserPlatform)).join(' ')
}

export function toAriaKeyShortcuts(
  sequence: string,
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
  platform?: string,
  browserPlatform?: string,
): string | undefined {
  const strokes = expandSequence(sequence, leaderKey)
  if (!strokes.length) return undefined
  const apple = isApplePlatform(platform, browserPlatform)
  return strokes.map(s => {
    const parts = s.split('+')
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
  }).join(' ')
}

export function resolveShortcut(id: CommandId, overrides: KeybindingOverrides): string {
  if (Object.prototype.hasOwnProperty.call(overrides, id)) {
    return normalizeSequence(overrides[id] ?? '')
  }
  return DEF_BY_ID.get(id)?.defaultShortcut ?? ''
}

export function withShortcutHint(
  label: string,
  sequence: string,
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
  platform?: string,
  browserPlatform?: string,
): string {
  const formatted = formatCombo(sequence, leaderKey, platform, browserPlatform)
  return formatted ? `${label} (${formatted})` : label
}

export function findShortcutConflict(
  sequence: string,
  targetId: CommandId,
  overrides: KeybindingOverrides,
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
): CommandId | null {
  const candidate = expandSequence(sequence, leaderKey)
  if (!candidate.length) return null
  for (const def of COMMAND_DEFS) {
    if (def.id === targetId) continue
    const other = expandSequence(resolveShortcut(def.id, overrides), leaderKey)
    if (!other.length) continue
    const minLen = Math.min(candidate.length, other.length)
    let samePrefix = true
    for (let i = 0; i < minLen; i++) {
      if (candidate[i] !== other[i]) { samePrefix = false; break }
    }
    if (samePrefix) return def.id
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
          const norm = normalizeSequence(val)
          if (norm !== def.defaultShortcut) out[def.id] = norm
        }
      }
    }
    return out
  } catch {
    return {}
  }
}

export interface BoundSequence {
  id: string
  strokes: string[]
  label: string
}

export type SequenceStepResult =
  | {status: 'match'; id: string}
  | {status: 'pending'; strokes: string[]}
  | {status: 'none'}

export function stepSequence(
  pending: readonly string[],
  stroke: string,
  bindings: readonly BoundSequence[],
): SequenceStepResult {
  const next = [...pending, stroke]
  let exact: string | null = null
  let hasLonger = false
  for (const b of bindings) {
    if (b.strokes.length < next.length) continue
    let ok = true
    for (let i = 0; i < next.length; i++) {
      if (b.strokes[i] !== next[i]) { ok = false; break }
    }
    if (!ok) continue
    if (b.strokes.length === next.length) exact = b.id
    else hasLonger = true
  }
  if (exact && !hasLonger) return {status: 'match', id: exact}
  if (hasLonger) return {status: 'pending', strokes: next}
  return {status: 'none'}
}

export interface WhichKeyHint {
  stroke: string
  keyLabel: string
  label: string
  isGroup: boolean
}

function prefixGroupLabel(prefix: readonly string[], nextStroke: string, leaderKey: LeaderKey): string {
  if (prefix.length === 1 && prefix[0] === leaderKey) {
    switch (nextStroke) {
      case 'KeyF': return tr('+查找与命令')
      case 'KeyG': return tr('+Git / 终端 / 额度')
      case 'KeyA': return tr('+工作流')
      case 'KeyB': return tr('+卡片 (Buffer)')
      case 'KeyC': return tr('+画布')
      case 'KeyW': return tr('+工作区')
      case 'KeyN': return tr('+新建')
      case 'KeyU': return tr('+界面与外观')
      case 'KeyS': return tr('+结构与替换')
      case 'KeyT': return tr('+终端')
      case 'KeyY': return tr('+复制路径 (Yank)')
    }
  }
  if (prefix.length === 0) {
    if (nextStroke === 'BracketLeft') return tr('+上一个 (Motion)')
    if (nextStroke === 'BracketRight') return tr('+下一个 (Motion)')
    if (nextStroke === 'KeyG') return tr('+跳转与帮助')
    if (nextStroke === 'KeyZ') return tr('+居中与收起')
  }
  return tr('+分组')
}

export function buildWhichKeyHints(
  pending: readonly string[],
  bindings: readonly BoundSequence[],
  leaderKey: LeaderKey = DEFAULT_LEADER_KEY,
): WhichKeyHint[] {
  if (!pending.length) return []
  const direct = new Map<string, string>()
  const groups = new Map<string, number>()
  for (const b of bindings) {
    if (b.strokes.length <= pending.length) continue
    let ok = true
    for (let i = 0; i < pending.length; i++) {
      if (b.strokes[i] !== pending[i]) { ok = false; break }
    }
    if (!ok) continue
    const next = b.strokes[pending.length]
    if (b.strokes.length === pending.length + 1) {
      if (!direct.has(next)) direct.set(next, b.label)
    } else {
      groups.set(next, (groups.get(next) || 0) + 1)
    }
  }
  const out: WhichKeyHint[] = []
  const seen = new Set<string>()
  for (const [stroke, label] of direct) {
    seen.add(stroke)
    out.push({stroke, keyLabel: formatStroke(stroke, leaderKey), label, isGroup: false})
  }
  for (const [stroke] of groups) {
    if (seen.has(stroke)) continue
    out.push({stroke, keyLabel: formatStroke(stroke, leaderKey), label: prefixGroupLabel(pending, stroke, leaderKey), isGroup: true})
  }
  out.sort((a, b) => Number(a.isGroup) - Number(b.isGroup) || a.keyLabel.localeCompare(b.keyLabel))
  return out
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
