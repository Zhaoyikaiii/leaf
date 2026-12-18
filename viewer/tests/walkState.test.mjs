import assert from 'node:assert/strict'
import test from 'node:test'
import {connector, place} from '../src/boardGeometry.ts'
import {
  activate,
  change,
  closeCard,
  closeUnpinned,
  minimize,
  openCard,
  restoreAll,
  restoreWalk,
  saveWalk,
  splitCards,
  step,
  tileCards,
  togglePin,
  toggleSize,
} from '../src/walkState.ts'

function open(state, path, from) {
  return openCard(state, path, from, (cards, source) => place(cards, source, 320, 250))
}

function board() {
  const first = open(restoreWalk('vault'), 'A.md')
  const second = open(first, 'B.md', 'A.md')
  return open(second, 'C.md', 'B.md')
}

test('docking the current note picks the nearest visible visit without dropping forward history', () => {
  const start = board()
  const b = minimize(start, 'B.md')
  assert.equal(b.index, 2)
  const a = minimize(b, 'C.md')
  assert.equal(a.index, 0)
  assert.equal(a.history, start.history)
  assert.equal(a.hops, start.hops)
  assert.deepEqual(splitCards(a.items).visible, [start.items[0]])
  assert.deepEqual(
    splitCards(a.items).docked.map((c) => c.path),
    ['B.md', 'C.md']
  )
  assert.equal(minimize(a, 'C.md'), a)
  assert.equal(activate(a, 'B.md'), a)
  const restored = openCard(a, 'B.md', 'A.md', () => assert.fail('recreated a docked card'))
  assert.equal(restored.history, start.history)
  assert.equal(restored.hops, start.hops)
  assert.deepEqual(restored.jump, {to: 'B.md', from: 'A.md'})
  assert.deepEqual(step(restored, 1).items, start.items)
})

test('opening through another link restores geometry, adds only the new hop and focuses once per request', () => {
  const rect = {x: -112, y: 95, w: 453, h: 300}
  const hidden = minimize(change(board(), 'A.md', rect), 'A.md')
  const restored = open(hidden, 'A.md', 'C.md')
  assert.deepEqual(restored.items[0], {...rect, path: 'A.md'})
  assert.equal(restored.items.length, 3)
  assert.deepEqual(restored.hops.at(-1), {from: 'C.md', to: 'A.md'})
  const again = open(restored, 'A.md', 'C.md')
  assert.equal(again.hops, restored.hops)
  assert.equal(again.history, restored.history)
  assert.notEqual(again.jump, restored.jump)
})

test('all-docked boards survive reload, history reveals one card and restore-all requests a fit', () => {
  const start = board()
  const hidden = restoreWalk(start.root, saveWalk(minimize(start)))
  assert.equal(hidden.jump, null)
  assert.deepEqual(splitCards(hidden.items).visible, [])
  assert.equal(hidden.index, start.index)
  const previous = step(hidden, -1)
  assert.deepEqual(previous.jump, {to: 'B.md'})
  assert.deepEqual(splitCards(previous.items).visible, [start.items[1]])
  const restored = restoreAll(previous)
  assert.deepEqual(restored.jump, {to: 'B.md', fit: true})
  assert.deepEqual(restored.items, start.items)
  assert.deepEqual(restored.hops, start.hops)
  assert.deepEqual(restored.history, start.history)
  assert.deepEqual(open(hidden, 'C.md').items[2], start.items[2])
})

test('close removes just that path, skips hidden neighbors and clears storage after the last card', () => {
  const start = board()
  const next = closeCard(minimize(step(start, -1), 'A.md'), 'B.md')
  assert.deepEqual(next.history, ['A.md', 'C.md'])
  assert.equal(next.history[next.index], 'C.md')
  assert.deepEqual(next.hops, [])
  const hidden = closeCard(next, 'C.md')
  assert.equal(hidden.jump, null)
  assert.equal(hidden.items[0].minimized, true)
  assert.equal(saveWalk(closeCard(hidden, 'A.md')), null)
  assert.deepEqual(closeCard(minimize(start, 'C.md'), 'C.md').hops, [start.hops[0]])
})

test('pinning is independent of focus, card size and Dock state, and survives reload', () => {
  const start = board()
  const pinned = togglePin(start, 'A.md')
  assert.equal(pinned.history, start.history)
  assert.equal(pinned.index, start.index)
  assert.equal(pinned.jump, start.jump)
  assert.equal(togglePin(pinned, 'missing.md'), pinned)
  assert.deepEqual(togglePin(pinned, 'A.md'), start)
  const expanded = toggleSize(pinned, 'A.md', 670, 490)
  const hidden = minimize(expanded, 'A.md')
  const restored = restoreWalk('vault', saveWalk(hidden))
  assert.deepEqual(restored.items, hidden.items)
  assert.equal(restored.items[0].pinned, true)
  assert.deepEqual(open(restored, 'A.md').items, expanded.items)
  assert.equal(closeCard(restored, 'A.md').items.length, 2)
})

test('closing unpinned cards keeps pinned links, history and Dock entries, refocusing a visible pin', () => {
  const start = minimize(togglePin(togglePin(board(), 'A.md'), 'B.md'), 'B.md')
  const result = closeUnpinned(start)
  assert.deepEqual(result.items, start.items.slice(0, 2))
  assert.deepEqual(result.hops, [start.hops[0]])
  assert.deepEqual(result.history, ['A.md', 'B.md'])
  assert.equal(result.index, 0)
  assert.deepEqual(result.jump, {to: 'A.md'})
  assert.equal(closeUnpinned(result), result)
  assert.deepEqual(closeUnpinned(board()), restoreWalk('vault'))
  const docked = closeUnpinned(togglePin(start, 'A.md'))
  assert.deepEqual(docked.items, [start.items[1]])
  assert.equal(docked.jump, null)
  const active = togglePin(board(), 'C.md')
  const kept = closeUnpinned(active)
  assert.equal(kept.jump, active.jump)
  assert.equal(kept.history[kept.index], 'C.md')
})

test('v1 layouts need no migration and only paths and layout data are saved', () => {
  const {items, history, index, hops} = board()
  const legacy = {items, history, index, hops}
  const restored = restoreWalk('vault', JSON.stringify(legacy))
  assert.deepEqual(JSON.parse(saveWalk(restored)), legacy)
  assert.deepEqual(restored.jump, {to: 'C.md'})
  const moved = change(restored, 'C.md', {...items[2], x: 5, content: 'private', minimized: true})
  assert.equal(moved.items[2].minimized, undefined)
  const saved = saveWalk(moved)
  assert.doesNotMatch(saved, /private|vault|jump/)
  for (const bad of [
    {index: 10},
    {items: [...items, items[0]]},
    {hops: [{from: 'A.md', to: 'unknown'}]},
    {items: items.map((c) => ({...c, minimized: 'true'}))},
    {items: items.map((c) => ({...c, pinned: 'true'}))},
    {items: items.map((c) => ({...c, originalSize: {w: 0, h: 300}}))},
  ]) {
    assert.deepEqual(restoreWalk('vault', JSON.stringify({...legacy, ...bad})).items, [])
  }
})

test('expanded reading keeps the center and restores the original size after a move, docking and reload', () => {
  const start = board()
  const expanded = toggleSize(start, 'A.md', 765, 620)
  assert.equal(expanded.history[expanded.index], 'A.md')
  assert.deepEqual(expanded.jump, {to: 'A.md'})
  const card = expanded.items[0]
  assert.deepEqual(card, {path: 'A.md', x: -382.5, y: -310, w: 765, h: 620, originalSize: {w: 320, h: 250}})
  assert.deepEqual(toggleSize(expanded, 'A.md', 700, 580).items, start.items)
  const moved = change(expanded, 'A.md', {...card, x: card.x + 58, y: card.y - 19})
  const hidden = restoreWalk('vault', saveWalk(minimize(moved, 'A.md')))
  assert.deepEqual(hidden.items[0].originalSize, card.originalSize)
  const restored = toggleSize(open(hidden, 'A.md'), 'A.md', 700, 580)
  assert.deepEqual(restored.items[0], {...start.items[0], x: -102, y: -144})
  assert.deepEqual(restored.hops, start.hops)
})

test('manual resizing establishes the next reading size baseline', () => {
  const expanded = toggleSize(board(), 'C.md', 840, 550)
  const resized = change(expanded, 'C.md', {...expanded.items[2], w: 600})
  assert.equal(resized.items[2].originalSize, undefined)
  assert.deepEqual(toggleSize(resized, 'C.md', 820, 570).items[2].originalSize, {w: 600, h: 550})
})

test('a reverse relation opens the new note on the right and keeps the declared arrow direction', () => {
  const first = open(restoreWalk('vault'), 'Parent.md')
  const next = openCard(first, 'Child.md', 'Parent.md', (cards, source) => place(cards, source, 320, 250), true)
  assert.ok(next.items[1].x > next.items[0].x + next.items[0].w)
  assert.deepEqual(next.jump, {from: 'Parent.md', to: 'Child.md'})
  assert.deepEqual(next.hops, [{from: 'Child.md', to: 'Parent.md'}])
  assert.deepEqual(restoreWalk(next.root, saveWalk(next)).hops, next.hops)
})

test('tileCards arranges visible notes, preserves docked notes and metadata, and fits the layout', () => {
  // A → B → C 中收起 B，保留 A 的固定和展开状态，用来检查平铺只清除可见卡片的旧尺寸。
  const start = minimize(toggleSize(togglePin(board(), 'A.md'), 'A.md', 800, 600), 'B.md')
  const cases = [
    {name: 'all docked', state: minimize(start), expected: null},
    {
      // 通往 Dock 的两条边都不可见，A 和 C 仍按打开顺序紧凑平铺。
      name: 'a docked intermediary does not widen the gap',
      state: start,
      expected: [
        {path: 'A.md', pinned: true, x: -600, y: -350, w: 592, h: 700},
        {path: 'C.md', x: 8, y: -350, w: 592, h: 700},
      ],
    },
    {
      // 补上可见的 C → A；C 应移动到左侧，但数组、焦点和历史仍保持原样。
      name: 'a visible reverse hop controls the layout',
      state: open(start, 'A.md', 'C.md'),
      expected: [
        {path: 'A.md', pinned: true, x: 28, y: -350, w: 572, h: 700},
        {path: 'C.md', x: -600, y: -350, w: 572, h: 700},
      ],
    },
  ]
  for (const {name, state, expected} of cases) {
    const tiled = tileCards(state, 1200, 700)
    if (!expected) {
      assert.equal(tiled, state, name)
      continue
    }
    assert.deepEqual(splitCards(tiled.items).visible, expected, name)
    assert.equal(tiled.items[1], state.items[1], name)
    assert.equal(tiled.hops, state.hops, name)
    assert.equal(tiled.history, state.history, name)
    assert.equal(tiled.index, state.index, name)
    assert.deepEqual(tiled.jump, {to: 'A.md', fit: true}, name)
    const restored = restoreWalk('vault', saveWalk(tiled))
    assert.deepEqual(restored.items, tiled.items, name)
    assert.deepEqual(restored.hops, tiled.hops, name)
  }
})

test('visible hops get unobstructed connectors regardless of note opening order', () => {
  const cases = [
    // 先开目标，再从来源跳转。箭头应从左卡右边缘指向右卡左边缘，完整穿过 56px 的空隙。
    {name: 'target opened first', paths: 'BA', edges: ['AB'], wires: ['M -28 0 C 0 0 0 0 28 0']},
    // 两组访问记录交错时，来源与各自的目标同行，互不遮挡。
    {name: 'interleaved components', paths: 'BADC', edges: ['CD', 'AB'], wires: [
      'M -28 185 C 0 185 0 185 28 185', 'M -28 -185 C 0 -185 0 -185 28 -185',
    ]},
    // 无关卡片先打开也不应占据连线经过的格子。
    {name: 'unrelated notes', paths: 'XBAY', edges: ['AB'], wires: ['M -28 -185 C 0 -185 0 -185 28 -185']},
    // 五个分支的首尾目标已超出源卡高度，曲线仍应从左右侧进出，不能竖穿中间的卡片。
    {name: 'steep branches', paths: 'ABCDEF', edges: ['AB', 'AC', 'AD', 'AE', 'AF'], wires: [
      'M -28 0 C 0 0 0 -528 28 -528', 'M -28 0 C 0 0 0 -264 28 -264', 'M -28 0 C 0 0 0 0 28 0',
      'M -28 0 C 0 0 0 264 28 264', 'M -28 0 C 0 0 0 528 28 528',
    ]},
    // B、C、D 同列，B → D 从列间空隙绕过 C，避免连线被 C 盖住。
    {name: 'link across siblings', paths: 'ABCD', edges: ['AB', 'AC', 'AD', 'BD'], wires: [
      'M -28 0 C 0 0 0 -264 28 -264', 'M -28 0 C 0 0 0 0 28 0',
      'M -28 0 C 0 0 0 264 28 264', 'M 28 -264 C 0 -264 0 264 28 264',
    ]},
    // 环没有唯一入口，以最早打开的卡片为起点，回边也只跨一个间距。
    {name: 'cycle', paths: 'ABC', edges: ['AB', 'BC', 'CA'], wires: [
      'M -28 0 C 0 0 0 -185 28 -185', 'M 314 -20 C 314 0 314 0 314 20', 'M 28 185 C 0 185 0 0 -28 0',
    ]},
  ]
  for (const {name, paths, edges, wires} of cases) {
    let state = restoreWalk('vault')
    for (const path of paths) state = open(state, path)
    for (const [from, to] of edges) state = open(state, to, from)
    const tiled = tileCards(state, 1200, 700)
    const cards = new Map(tiled.items.map(c => [c.path, c]))
    assert.deepEqual([...cards.keys()], [...paths], name)
    assert.deepEqual(tiled.hops.map(({from, to}) => connector(cards.get(from), cards.get(to), tiled.items)), wires, name)
    assert.deepEqual(tileCards(tiled, 1200, 700).items, tiled.items, name)
  }
})
