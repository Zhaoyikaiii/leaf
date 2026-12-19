import assert from 'node:assert/strict'
import test from 'node:test'
import {
  COMMAND_DEFS,
  buildWhichKeyHints,
  eventToStroke,
  expandSequence,
  filterCommands,
  findShortcutConflict,
  formatCombo,
  matchesCombo,
  normalizeSequence,
  parseLeaderKey,
  parseStoredKeybindings,
  resolveShortcut,
  stepSequence,
  toAriaKeyShortcuts,
  withShortcutHint,
} from '../src/commands.ts'

test('Neovim Leader and Motion sequences normalize, expand, and format cleanly', () => {
  assert.equal(normalizeSequence('<Leader> a s'), '<Leader> KeyA KeyS')
  assert.equal(normalizeSequence('[ h'), 'BracketLeft KeyH')
  assert.equal(normalizeSequence('] b'), 'BracketRight KeyB')
  assert.equal(normalizeSequence('<Leader> :'), '<Leader> Shift+Semicolon')
  assert.equal(normalizeSequence('g ?'), 'KeyG Shift+Slash')
  assert.equal(parseLeaderKey('Comma'), 'Comma')
  assert.equal(parseLeaderKey('invalid'), 'Space')

  assert.deepEqual(expandSequence('<Leader> KeyA KeyS', 'Space'), ['Space', 'KeyA', 'KeyS'])
  assert.deepEqual(expandSequence('<Leader> KeyA KeyS', 'Comma'), ['Comma', 'KeyA', 'KeyS'])

  assert.equal(formatCombo('<Leader> KeyA KeyS', 'Space'), 'SPC a s')
  assert.equal(formatCombo('<Leader> KeyA KeyS', 'Comma'), ', a s')
  assert.equal(formatCombo('<Leader> Shift+Semicolon', 'Space'), 'SPC :')
  assert.equal(formatCombo('BracketLeft KeyH', 'Space'), '[ h')
  assert.equal(formatCombo('BracketRight KeyB', 'Space'), '] b')
  assert.equal(formatCombo('KeyG Shift+Slash', 'Space'), 'g ?')
  assert.equal(formatCombo('Mod+KeyK', 'Space', 'windows', 'Win32'), 'Ctrl+K')
  assert.equal(formatCombo('Mod+KeyK', 'Space', 'darwin', 'MacIntel'), '⌘K')

  assert.equal(toAriaKeyShortcuts('<Leader> KeyA KeyS', 'Space'), 'Space A S')
  assert.equal(withShortcutHint('工作流', '<Leader> KeyA KeyS', 'Space'), '工作流 (SPC a s)')
  assert.equal(withShortcutHint('工作流', '<Leader> KeyA KeyS', 'Comma'), '工作流 (, a s)')
})

test('eventToStroke and matchesCombo handle single chords and ignore bare modifiers', () => {
  const winK = {code: 'KeyK', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false}
  assert.equal(eventToStroke(winK, 'windows', 'Win32'), 'Mod+KeyK')
  assert.equal(matchesCombo(winK, 'Mod+KeyK', 'windows', 'Win32'), true)
  assert.equal(eventToStroke({code: 'ControlLeft', ctrlKey: true, metaKey: false, altKey: false, shiftKey: false}), null)
})

test('stepSequence and buildWhichKeyHints drive multi-key Leader and Motion navigation', () => {
  const bindings = [
    {id: 'sidebar.views', strokes: expandSequence('<Leader> KeyE', 'Space'), label: '切换快捷视图侧栏'},
    {id: 'sidebar.workflows', strokes: expandSequence('<Leader> KeyA KeyS', 'Space'), label: '查看工作流实时状态'},
    {id: 'workflow.designer', strokes: expandSequence('<Leader> KeyA KeyD', 'Space'), label: '打开工作流可视化设计器'},
    {id: 'canvas.back', strokes: expandSequence('BracketLeft KeyH', 'Space'), label: '访问历史：后退'},
    {id: 'group.prev', strokes: expandSequence('BracketLeft KeyB', 'Space'), label: '切换到上一个工作组'},
  ]

  // Pressing Space enters pending Leader mode and exposes Which-Key items.
  const step1 = stepSequence([], 'Space', bindings)
  assert.deepEqual(step1, {status: 'pending', strokes: ['Space']})
  const rootHints = buildWhichKeyHints(['Space'], bindings, 'Space')
  assert.ok(rootHints.some(h => h.keyLabel === 'e' && !h.isGroup))
  assert.ok(rootHints.some(h => h.keyLabel === 'a' && h.isGroup))

  // Pressing 'a' narrows to the workflow group; pressing 's' fires the command.
  const step2 = stepSequence(['Space'], 'KeyA', bindings)
  assert.deepEqual(step2, {status: 'pending', strokes: ['Space', 'KeyA']})
  const wfHints = buildWhichKeyHints(['Space', 'KeyA'], bindings, 'Space')
  assert.equal(wfHints.length, 2)
  assert.deepEqual(stepSequence(['Space', 'KeyA'], 'KeyS', bindings), {status: 'match', id: 'sidebar.workflows'})

  // Motion sequence [ h fires immediately on the second key.
  assert.deepEqual(stepSequence([], 'BracketLeft', bindings), {status: 'pending', strokes: ['BracketLeft']})
  assert.deepEqual(stepSequence(['BracketLeft'], 'KeyH', bindings), {status: 'match', id: 'canvas.back'})
})

test('prefix conflict detection catches both exact and prefix collisions', () => {
  const parsed = parseStoredKeybindings(JSON.stringify({'sidebar.views': '<Leader> KeyX'}))
  assert.equal(resolveShortcut('sidebar.views', parsed), '<Leader> KeyX')
  assert.equal(findShortcutConflict('<Leader> KeyA KeyS', 'sidebar.schema', parsed, 'Space'), 'sidebar.workflows')
  assert.equal(findShortcutConflict('<Leader> KeyA', 'sidebar.schema', parsed, 'Space'), 'sidebar.workflows')
  assert.equal(findShortcutConflict('<Leader> KeyX KeyY', 'sidebar.schema', parsed, 'Space'), 'sidebar.views')
  assert.equal(findShortcutConflict('<Leader> KeyZ KeyZ', 'sidebar.schema', parsed, 'Space'), null)
  assert.ok(COMMAND_DEFS.length >= 25)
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
