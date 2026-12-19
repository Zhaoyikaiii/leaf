import assert from 'node:assert/strict'
import test from 'node:test'
import {
  COMMAND_DEFS,
  LEADER_OPTIONS,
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
  assert.equal(formatCombo('KeyG KeyG', 'Space'), 'g g')
  assert.equal(formatCombo('Shift+KeyG', 'Space'), 'G')
  assert.equal(formatCombo('BracketLeft BracketLeft', 'Space'), '[ [')
  assert.equal(formatCombo('BracketRight BracketRight', 'Space'), '] ]')
  assert.equal(formatCombo('KeyZ KeyZ', 'Space'), 'z z')
  assert.equal(formatCombo('KeyZ KeyM', 'Space'), 'z m')
  assert.equal(formatCombo('Alt+Digit1', 'Space', 'windows'), 'Alt+1')
  assert.equal(formatCombo('Alt+Digit3', 'Space', 'darwin'), '⌥3')
  assert.equal(formatCombo('<Leader> KeyB KeyD', 'Space'), 'SPC b d')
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
  assert.ok(COMMAND_DEFS.length >= 40)
})

test('all default Neovim COMMAND_DEFS have zero exact or prefix collisions across every leader key', () => {
  for (const opt of LEADER_OPTIONS) {
    const leader = opt.id
    const bindings = COMMAND_DEFS
      .filter(def => def.defaultShortcut)
      .map(def => ({id: def.id, strokes: expandSequence(def.defaultShortcut, leader), label: def.id}))
    for (let i = 0; i < bindings.length; i++) {
      for (let j = i + 1; j < bindings.length; j++) {
        const a = bindings[i].strokes
        const b = bindings[j].strokes
        const minLen = Math.min(a.length, b.length)
        const overlap = minLen > 0 && a.slice(0, minLen).every((s, idx) => s === b[idx])
        assert.equal(overlap, false, `Collision for leader ${leader}: ${bindings[i].id} (${a.join(' ')}) vs ${bindings[j].id} (${b.join(' ')})`)
      }
    }
    assert.deepEqual(stepSequence([leader], leader, bindings), {status: 'match', id: 'vault.findByName'})
    assert.deepEqual(stepSequence([leader, 'KeyF'], 'KeyM', bindings), {status: 'match', id: 'canvas.tile'})
    assert.deepEqual(stepSequence([leader, 'KeyF'], 'KeyO', bindings), {status: 'match', id: 'note.revealInFinder'})
    assert.deepEqual(stepSequence([leader, 'KeyY'], 'KeyP', bindings), {status: 'match', id: 'note.copyPath'})
    assert.deepEqual(stepSequence([leader, 'KeyY'], 'KeyR', bindings), {status: 'match', id: 'note.copyRelPath'})
    assert.deepEqual(stepSequence([leader], 'KeyH', bindings), {status: 'match', id: 'card.focusLeft'})
    assert.deepEqual(stepSequence([leader], 'KeyL', bindings), {status: 'match', id: 'card.focusRight'})
    assert.deepEqual(stepSequence([leader, 'KeyW'], 'KeyL', bindings), {status: 'match', id: 'workspace.notes'})
    assert.deepEqual(stepSequence([], 'Mod+Enter', bindings), {status: 'match', id: 'card.fullscreen'})
    assert.deepEqual(stepSequence([], 'Mod+Equal', bindings), {status: 'match', id: 'card.grow'})
    assert.deepEqual(stepSequence([], 'Mod+Minus', bindings), {status: 'match', id: 'card.shrink'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'KeyU', bindings), {status: 'match', id: 'agent.usage'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'KeyP', bindings), {status: 'match', id: 'git.pull'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'KeyC', bindings), {status: 'match', id: 'git.commit'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'KeyD', bindings), {status: 'match', id: 'git.diff'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'Shift+KeyP', bindings), {status: 'match', id: 'git.push'})
    assert.deepEqual(stepSequence([leader, 'KeyG'], 'KeyT', bindings), {status: 'match', id: 'terminal.open'})
    assert.deepEqual(stepSequence([leader, 'KeyT'], 'KeyC', bindings), {status: 'match', id: 'terminal.toCanvas'})
    assert.deepEqual(stepSequence([], 'Alt+Tab', bindings), {status: 'match', id: 'card.switchOpen'})
    assert.deepEqual(stepSequence([], 'Shift+ArrowLeft', bindings), {status: 'match', id: 'focus.left'})
    assert.deepEqual(stepSequence([], 'Shift+ArrowRight', bindings), {status: 'match', id: 'focus.right'})
    assert.deepEqual(stepSequence([], 'Shift+ArrowUp', bindings), {status: 'match', id: 'focus.up'})
    assert.deepEqual(stepSequence([], 'Shift+ArrowDown', bindings), {status: 'match', id: 'focus.down'})
    assert.deepEqual(stepSequence([], 'Mod+Slash', bindings), {status: 'match', id: 'terminal.toggle'})
    assert.deepEqual(stepSequence([], 'Mod+Backslash', bindings), {status: 'match', id: 'terminal.escapeFocus'})
    assert.deepEqual(stepSequence(['KeyG'], 'KeyA', bindings), {status: 'match', id: 'agent.workspace'})
    assert.deepEqual(stepSequence(['KeyG'], 'KeyM', bindings), {status: 'match', id: 'dock.focus'})
    assert.deepEqual(stepSequence([], 'Mod+ArrowUp', bindings), {status: 'match', id: 'dock.restore'})
    assert.deepEqual(stepSequence(['KeyG'], 'KeyV', bindings), {status: 'match', id: 'views.picker'})
    assert.deepEqual(stepSequence(['KeyG'], 'KeyR', bindings), {status: 'match', id: 'note.relations'})
    assert.deepEqual(stepSequence(['KeyG'], 'Space', bindings), {status: 'match', id: 'note.openTarget'})
    assert.deepEqual(stepSequence(['KeyG'], 'KeyG', bindings), {status: 'match', id: 'note.scrollTop'})
    assert.deepEqual(stepSequence([], 'KeyH', bindings), {status: 'match', id: 'card.left'})
    assert.deepEqual(stepSequence([], 'KeyL', bindings), {status: 'match', id: 'card.right'})
    assert.deepEqual(stepSequence([], 'Shift+KeyJ', bindings), {status: 'match', id: 'card.down'})
    assert.deepEqual(stepSequence([], 'Shift+KeyK', bindings), {status: 'match', id: 'card.up'})
    assert.deepEqual(stepSequence(['KeyG'], 'Shift+Slash', bindings), {status: 'match', id: 'help.shortcuts'})
    assert.deepEqual(stepSequence(['BracketLeft'], 'BracketLeft', bindings), {status: 'match', id: 'note.prevHeading'})
    assert.deepEqual(stepSequence(['BracketRight'], 'BracketRight', bindings), {status: 'match', id: 'note.nextHeading'})
    assert.deepEqual(stepSequence(['KeyZ'], 'KeyZ', bindings), {status: 'match', id: 'card.center'})
    assert.deepEqual(stepSequence(['KeyZ'], 'KeyM', bindings), {status: 'match', id: 'card.minimize'})
    assert.deepEqual(stepSequence([leader, 'KeyB'], 'KeyD', bindings), {status: 'match', id: 'card.close'})
  }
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
