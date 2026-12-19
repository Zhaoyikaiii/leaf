import assert from 'node:assert/strict'
import test from 'node:test'
import {
  COMMAND_DEFS,
  eventToCombo,
  filterCommands,
  findShortcutConflict,
  formatCombo,
  matchesCombo,
  normalizeCombo,
  parseStoredKeybindings,
  resolveShortcut,
  toAriaKeyShortcuts,
  withShortcutHint,
} from '../src/commands.ts'

test('normalizeCombo, eventToCombo, and matchesCombo handle cross-platform shortcuts accurately', () => {
  assert.equal(normalizeCombo('ctrl+shift+p'), 'Mod+Shift+KeyP')
  assert.equal(normalizeCombo('Alt+t'), 'Alt+KeyT')
  assert.equal(normalizeCombo('cmd+\\'), 'Mod+Backslash')
  assert.equal(normalizeCombo(''), '')

  const winEvent = {code: 'KeyK', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false}
  assert.equal(eventToCombo(winEvent, 'windows', 'Win32'), 'Mod+KeyK')
  assert.equal(matchesCombo(winEvent, 'Mod+KeyK', 'windows', 'Win32'), true)
  assert.equal(matchesCombo(winEvent, 'Mod+Shift+KeyK', 'windows', 'Win32'), false)

  const macEvent = {code: 'KeyT', ctrlKey: false, metaKey: false, altKey: true, shiftKey: false}
  assert.equal(eventToCombo(macEvent, 'darwin', 'MacIntel'), 'Alt+KeyT')
  assert.equal(matchesCombo(macEvent, 'Alt+KeyT', 'darwin', 'MacIntel'), true)

  // Bare modifier keys must not produce a binding.
  assert.equal(eventToCombo({code: 'ControlLeft', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false}, 'windows', 'Win32'), null)
})

test('formatCombo, toAriaKeyShortcuts, and withShortcutHint format OS-specific labels', () => {
  assert.equal(formatCombo('Mod+Shift+KeyP', 'windows', 'Win32'), 'Ctrl+Shift+P')
  assert.equal(formatCombo('Mod+Shift+KeyP', 'darwin', 'MacIntel'), '⌘⇧P')
  assert.equal(formatCombo('Alt+ArrowLeft', 'windows', 'Win32'), 'Alt+←')
  assert.equal(formatCombo('Alt+ArrowLeft', 'darwin', 'MacIntel'), '⌥←')
  assert.equal(formatCombo('Shift+Slash', 'windows', 'Win32'), '?')

  assert.equal(toAriaKeyShortcuts('Mod+Shift+KeyW', 'windows', 'Win32'), 'Control+Shift+W')
  assert.equal(toAriaKeyShortcuts('Mod+Shift+KeyW', 'darwin', 'MacIntel'), 'Meta+Shift+W')
  assert.equal(withShortcutHint('工作流', 'Mod+Shift+KeyW', 'windows', 'Win32'), '工作流 (Ctrl+Shift+W)')
  assert.equal(withShortcutHint('工作流', '', 'windows', 'Win32'), '工作流')
})

test('parseStoredKeybindings, resolveShortcut, and findShortcutConflict handle overrides cleanly', () => {
  const raw = JSON.stringify({
    'sidebar.workflows': 'Mod+Alt+KeyW',
    'canvas.graph': '',
    'unknown.id': 'Mod+KeyZ',
  })
  const parsed = parseStoredKeybindings(raw)
  assert.equal(resolveShortcut('sidebar.workflows', parsed), 'Mod+Alt+KeyW')
  assert.equal(resolveShortcut('canvas.graph', parsed), '')
  assert.equal(resolveShortcut('palette.open', parsed), 'Mod+KeyK')

  assert.equal(findShortcutConflict('Mod+Alt+KeyW', 'sidebar.schema', parsed), 'sidebar.workflows')
  assert.equal(findShortcutConflict('Mod+Alt+KeyW', 'sidebar.workflows', parsed), null)
  assert.equal(findShortcutConflict('', 'sidebar.schema', parsed), null)
  assert.ok(COMMAND_DEFS.length >= 20)
})

test('filterCommands supports fuzzy Chinese, English, and multi-token queries', () => {
  const list = [
    {
      id: 'sidebar.workflows',
      category: 'workflow',
      title: '查看工作流实时状态',
      description: '空闲 · 下次定时 09:00',
      keywords: ['workflow', 'status', 'gzl'],
      icon: 'workflow',
      badge: '1 运行中',
      run: () => {},
    },
    {
      id: 'workflow.run:pr',
      category: 'workflow',
      title: '立即运行工作流：每日巡检 Wuwei 新 PR',
      description: '触发一次巡检',
      keywords: ['workflow', 'run', 'pr', 'wuwei'],
      icon: 'play',
      run: () => {},
    },
    {
      id: 'group.switch:default',
      category: 'workspace',
      title: '切换工作组：默认',
      keywords: ['group', 'workspace', '默认'],
      icon: 'groups',
      run: () => {},
    },
  ]

  assert.equal(filterCommands(list, '> 工作流 pr')[0]?.id, 'workflow.run:pr')
  assert.equal(filterCommands(list, 'gzl')[0]?.id, 'sidebar.workflows')
  assert.equal(filterCommands(list, '切换 默认')[0]?.id, 'group.switch:default')
  assert.equal(filterCommands(list, '运行中')[0]?.id, 'sidebar.workflows')
  assert.equal(filterCommands(list, 'zzzz_nomatch').length, 0)
})
