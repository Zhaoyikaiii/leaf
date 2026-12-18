import assert from 'node:assert/strict'
import test from 'node:test'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {place} from '../src/boardGeometry.ts'
import {
  change,
  closeCard,
  closeUnpinned,
  minimize,
  openCard,
  restoreWalk,
  saveWalk,
  togglePin,
  toggleSize,
} from '../src/walkState.ts'

// Bundle extensionless TypeScript imports without writing a test build to disk.
const {outputFiles} = await build({
  entryPoints: [fileURLToPath(new URL('../src/groupState.ts', import.meta.url))],
  format: 'esm',
  bundle: true,
  write: false,
})
const {
  relocate,
  restoreGroups,
  saveGroups,
  current,
  createGroup,
  applyWorkspaceAction,
  snapshotGroups,
  editGroup,
  selectGroup,
  removeGroup,
  groupUpdate,
  updateWalk,
  setScope,
  setDockCollapsed,
  transfer,
} = await import('data:text/javascript;base64,' + Buffer.from(outputFiles[0].contents).toString('base64'))

function open(state, path, from) {
  return openCard(state, path, from, (items, source) => place(items, source, 310, 245))
}

function board() {
  let walk = restoreWalk('vault')
  for (const [path, from] of [['A'], ['B', 'A'], ['C', 'B'], ['D', 'C']]) walk = open(walk, path, from)
  return minimize(walk, 'B')
}

const legacy = saveWalk(board())
const initial = () => restoreGroups('vault', null, legacy)
const paths = (walk) => walk.items.map((c) => c.path)

test('v1 imports into the default group. Empty groups, scopes and Dock state survive v2 reload', () => {
  const migrated = initial()
  const original = current(migrated)
  assert.equal(original.name, '默认')
  assert.equal(original.color, 0)
  assert.equal(saveWalk(original.walk), legacy)
  const filter = {folder: 'Work/', query: '项目', kind: 'person', relation: 'links', connected: true}
  const scope = {...filter, trail: [{...filter, path: 'A'}]}
  const one = setDockCollapsed(setScope(migrated, scope), true)
  const two = createGroup(one, 'two', '  研究 ', 2, [])
  assert.equal(current(two).name, '研究')
  assert.equal(current(two).dockCollapsed, false)
  assert.deepEqual(current(two).scope, original.scope)
  assert.deepEqual(current(two).walk, restoreWalk('vault'))
  assert.equal(two.groups[0], current(one))
  const raw = saveGroups({...two, content: 'secret', camera: {x: 43}})
  assert.doesNotMatch(raw, /vault|jump|secret|camera/)
  const restored = restoreGroups('vault', raw, legacy)
  assert.equal(restored.selected, 'two')
  assert.deepEqual(restored.groups, two.groups)
  assert.deepEqual(current(selectGroup(restored, 'default')).scope, scope)
  const cleared = saveGroups(restoreGroups('vault'))
  assert.deepEqual(current(restoreGroups('vault', cleared, legacy)).walk.items, [])
})

test('missing or corrupt v2 storage recovers the previous layout', () => {
  const v2 = JSON.parse(saveGroups(initial()))
  const group = v2.groups[0]
  for (const raw of [
    '{',
    '{}',
    JSON.stringify({...v2, groups: [group, group]}),
    JSON.stringify({...v2, groups: [{...group, scope: {}}]}),
    JSON.stringify({...v2, groups: [{...group, walk: {...group.walk, index: 999}}]}),
  ]) {
    assert.deepEqual(restoreGroups('vault', raw, legacy), initial())
  }
  assert.deepEqual(restoreGroups('vault', 'bad', 'bad'), restoreGroups('vault'))
})

test('a broken group does not discard another group or duplicate its cards', () => {
  const state = createGroup(initial(), 'two', '研究', 2, ['B', 'C'])
  const {
    groups: [bad, good],
  } = JSON.parse(saveGroups(state))
  bad.walk.items[0] = null
  const raw = JSON.stringify({groups: [bad, good, good], selected: bad.id})
  const restored = restoreGroups('vault', raw, legacy)
  assert.equal(restored.selected, 'two')
  assert.equal(restored.groups.length, 1)
  assert.deepEqual(paths(current(restored).walk), ['B', 'C'])
})

test('names and colors are validated, deleting the selected group chooses a neighbor and keeps at least one', () => {
  const start = initial()
  for (const [name, color] of [
    [' ', 0],
    [' 默认 ', 1],
    ['🍂'.repeat(33), 2],
    ['x', -1],
    ['x', 6],
    ['x', 2.5],
  ]) {
    assert.equal(createGroup(start, 'id', name, color), start)
  }
  const two = createGroup(start, 'two', '🍂'.repeat(32), 5)
  assert.equal(editGroup(two, 'two', ' 默认 ', 1), two)
  const renamed = editGroup(two, 'two', ' 课题一 ', 3)
  assert.equal(current(renamed).name, '课题一')
  assert.equal(current(renamed).color, 3)
  assert.equal(selectGroup(renamed, 'unknown'), renamed)
  const three = selectGroup(createGroup(renamed, 'three', '课题二', 0), 'two')
  const removed = removeGroup(three, 'two')
  assert.equal(removed.selected, 'three')
  const only = removeGroup(removed, 'default')
  assert.equal(removeGroup(only, 'three'), only)
})

test('move a selection, including docked cards, preserving relative positions and only internal hops', () => {
  const start = initial()
  const [a, b, c, d] = current(start).walk.items
  const moved = createGroup(start, 'two', '目录', 3, ['D', 'C', 'B', 'B'])
  const walk = current(moved).walk
  assert.deepEqual(paths(walk), ['B', 'C', 'D'])
  assert.deepEqual(walk.hops, current(start).walk.hops.slice(1))
  assert.ok(walk.items.every((card) => !card.minimized))
  assert.deepEqual(walk.jump, {to: 'D', fit: true})
  for (const [i, card] of [b, c, d].entries()) {
    assert.equal(walk.items[i].x - walk.items[0].x, card.x - b.x)
    assert.equal(walk.items[i].y - walk.items[0].y, card.y - b.y)
  }
  const source = moved.groups[0].walk
  assert.deepEqual(source.items, [a])
  assert.deepEqual(source.hops, [])
  assert.deepEqual(source.history, ['A'])
  assert.equal(source.index, 0)
  assert.equal(saveWalk(current(start).walk), legacy)
})

test('batch copy merges hops once and places missing cards clear of existing cards', () => {
  const start = initial()
  const two = createGroup(start, 'two', 'Y', 3, ['A', 'B'], true)
  assert.equal(two.groups[0], current(start))
  const hidden = updateWalk(two, (walk) => minimize(open(walk, 'Z', 'B'), 'B'))
  const before = current(hidden).walk
  const copy = transfer(selectGroup(hidden, 'default'), ['A', 'B', 'C', 'D'], 'two', true)
  const target = current(copy).walk
  assert.deepEqual(paths(target), ['A', 'B', 'Z', 'C', 'D'])
  assert.deepEqual(target.hops, [...before.hops, ...current(start).walk.hops.slice(1)])
  assert.equal(target.items[1].x, before.items[1].x)
  assert.equal(target.items[1].minimized, undefined)
  for (const card of target.items.slice(3)) {
    for (const old of before.items) {
      assert.ok(
        card.x >= old.x + old.w || card.x + card.w <= old.x || card.y >= old.y + old.h || card.y + card.h <= old.y
      )
    }
  }
  assert.equal(copy.groups[0], current(start))
  assert.equal(saveGroups(restoreGroups('vault', saveGroups(copy))), saveGroups(copy))
})

test('settings for an inactive group use its cards without changing the active group on edit', () => {
  const state = createGroup(initial(), 'active', 'Active', 1, ['A'], true)
  const edited = editGroup(state, 'default', 'Research', 3)
  assert.equal(edited.selected, 'active')
  assert.equal(current(edited), current(state))
  assert.equal(edited.groups[0].name, 'Research')
  assert.equal(edited.groups[0].color, 3)

  const moved = transfer(edited, ['B'], 'active', false, 'default')
  assert.deepEqual(paths(moved.groups[0].walk), ['A', 'C', 'D'])
  assert.deepEqual(paths(current(moved).walk), ['A', 'B'])
  const copied = createGroup(moved, 'new', 'New', 2, ['C'], true, 'default')
  assert.deepEqual(paths(current(copied).walk), ['C'])
  assert.deepEqual(paths(copied.groups[0].walk), ['A', 'C', 'D'])

  const removed = removeGroup(edited, 'default')
  assert.equal(removed.selected, 'active')
  assert.equal(transfer(removed, ['A'], 'active', false, 'default'), removed)
  assert.equal(createGroup(removed, 'new', 'New', 2, ['A'], false, 'default'), removed)
})

test('a single transfer focuses a docked duplicate without replacing its destination layout', () => {
  const start = updateWalk(initial(), (walk) => toggleSize(walk, 'A', 600, 500))
  const two = createGroup(start, 'two', 'Y', 3, ['A'], true)
  assert.deepEqual(current(two).walk.items[0].originalSize, {w: 310, h: 245})
  // 目标组在展开阅读的 600×500 基础上手动改尺寸。移入同名卡片和重载工作组都应保留目标组的宽高和锁。
  for (const [name, w, h] of [['width only', 350, 500], ['height only', 600, 400], ['both', 350, 400]]) {
    const rect = {x: 87, y: -131, w, h}
    const hidden = updateWalk(two, (walk) => minimize(change(walk, 'A', rect)))
    const moved = transfer(selectGroup(hidden, 'default'), ['A'], 'two', false)
    const target = current(moved).walk
    assert.deepEqual(target.items, [{...rect, path: 'A', lockedSize: true}], name)
    assert.deepEqual(current(restoreGroups('vault', saveGroups(moved))).walk.items, target.items, name)
    assert.deepEqual(target.history, ['A'], name)
    assert.equal(target.jump.to, 'A', name)
    assert.ok(!target.jump.fit, name)
    assert.deepEqual(paths(moved.groups[0].walk), ['B', 'C', 'D'], name)
    assert.deepEqual(moved.groups[0].walk.hops, current(start).walk.hops.slice(1), name)
  }
})

test('copies keep their initial pin but changing pins and closing unpinned cards is group-local', () => {
  const start = updateWalk(initial(), (walk) => togglePin(walk, 'B'))
  const copy = createGroup(start, 'two', '研究', 1, ['A', 'B', 'C'], true)
  assert.equal(current(copy).walk.items[1].pinned, true)
  const changed = updateWalk(copy, (walk) => togglePin(togglePin(walk, 'B'), 'A'))
  const saved = restoreGroups('vault', saveGroups(changed))
  const result = updateWalk(saved, closeUnpinned)
  assert.deepEqual(paths(current(result).walk), ['A'])
  const original = selectGroup(result, 'default')
  assert.deepEqual(current(original).walk.items, current(start).walk.items)
  const remaining = current(updateWalk(original, closeUnpinned)).walk
  assert.deepEqual(paths(remaining), ['B'])
  assert.equal(remaining.items[0].minimized, true)
})

test('invalid moves are atomic and stale callbacks cannot modify a different group or vault', () => {
  const start = initial()
  assert.equal(createGroup(start, 'two', 'X', 1, ['A', 'missing']), start)
  const two = createGroup(start, 'two', 'X', 1, ['A'], true)
  assert.equal(transfer(two, ['A'], 'missing', false), two)
  assert.equal(transfer(two, ['A'], 'two', false), two)
  assert.equal(transfer(two, ['A', 'missing'], 'default', false), two)
  const close = groupUpdate('vault', 'default', (state) => updateWalk(state, (walk) => closeCard(walk, 'A')))
  assert.equal(close(two), two)
  const other = restoreGroups('other', null, legacy)
  assert.equal(close(other), other)
  assert.deepEqual(paths(current(close(start)).walk), ['B', 'C', 'D'])
})

test('a folder move updates cards, history, hops and scopes, and trash removes the card', () => {
  let state = restoreGroups('vault')
  const walk = open(open(current(state).walk, 'dir/A.md'), 'dir/B.md', 'dir/A.md')
  state = updateWalk(state, () => walk)
  state = setScope(state, {folder: 'dir/'})
  const moved = relocate(state, 'dir', 'new/dir')
  const group = current(restoreGroups('vault', saveGroups(moved)))
  assert.equal(group.scope.folder, 'new/dir/')
  assert.deepEqual(group.walk.history, ['new/dir/A.md', 'new/dir/B.md'])
  assert.deepEqual(group.walk.hops, [{from: 'new/dir/A.md', to: 'new/dir/B.md'}])
  assert.deepEqual(current(relocate(moved, 'new/dir/A.md', '')).walk.history, ['new/dir/B.md'])
})

test('relocate deduplicates cards and hops when destination path is already open', () => {
  const moved = relocate(initial(), 'B', 'C')
  const restored = restoreGroups('vault', saveGroups(moved))
  const walk = current(restored).walk
  assert.deepEqual(paths(walk), ['A', 'C', 'D'])
  assert.deepEqual(walk.hops, [{from: 'A', to: 'C'}, {from: 'C', to: 'D'}])
  assert.ok(walk.index >= 0 && walk.index < walk.history.length)
})

test('applyWorkspaceAction manages groups, protects pinned cards on replace/close_unpinned, and exports snapshots', () => {
  const size = {w: 310, h: 245}
  const start = initial()
  let state = applyWorkspaceAction(
    start,
    'g-task',
    {
      action: 'open',
      name: '新事项A',
      focus: 'task.md',
      paths: ['task.md', 'project.md', 'design.md'],
      hops: [
        {from: 'task.md', to: 'project.md'},
        {from: 'task.md', to: 'design.md'},
      ],
    },
    size,
  )
  assert.equal(state.selected, 'g-task')
  assert.equal(current(state).name, '新事项A')
  assert.equal(current(state).color, 1)
  assert.deepEqual(paths(current(state).walk), ['task.md', 'project.md', 'design.md'])

  // 固定 project.md 后，默认 replace 保留已固定卡片
  state = updateWalk(state, (w) => togglePin(w, 'project.md'))
  const snap = snapshotGroups(state)
  assert.equal(snap.selected_group, '新事项A')
  assert.equal(snap.groups.find((g) => g.name === '新事项A').cards.find((c) => c.path === 'project.md').pinned, true)

  state = applyWorkspaceAction(
    state,
    'g-ignored',
    {action: 'open', name: '新事项A', focus: 'next.md', paths: ['next.md'], replace: true},
    size,
  )
  assert.deepEqual(paths(current(state).walk), ['project.md', 'next.md'])

  // close_notes 关闭指定笔记，close_unpinned 仅保留已固定卡片
  state = applyWorkspaceAction(state, 'g-1', {action: 'close_notes', name: '新事项A', paths: ['next.md']}, size)
  assert.deepEqual(paths(current(state).walk), ['project.md'])
  state = applyWorkspaceAction(state, 'g-2', {action: 'open', name: '新事项A', focus: 'temp.md', paths: ['temp.md']}, size)
  state = applyWorkspaceAction(state, 'g-3', {action: 'close_unpinned'}, size)
  assert.deepEqual(paths(current(state).walk), ['project.md'])

  // rename / select / delete
  state = applyWorkspaceAction(state, 'g-4', {action: 'rename', name: '新事项A', new_name: '新事项B', color: 4}, size)
  assert.equal(current(state).name, '新事项B')
  assert.equal(current(state).color, 4)
  state = applyWorkspaceAction(state, 'g-5', {action: 'select', name: '默认'}, size)
  assert.equal(current(state).name, '默认')
  state = applyWorkspaceAction(state, 'g-6', {action: 'delete', name: '新事项B'}, size)
  assert.equal(state.groups.length, 1)
})
