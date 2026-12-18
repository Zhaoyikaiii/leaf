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
  toggleSizeLock,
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
  assert.deepEqual(restored.items[0], {...rect, path: 'A.md', lockedSize: true})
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
    {items: items.map((c) => ({...c, lockedSize: 'false'}))},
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

test('resizing either axis locks both dimensions and resets the reading size baseline', () => {
  const expanded = toggleSize(board(), 'C.md', 840, 550)
  const locked = toggleSizeLock(expanded, 'C.md')
  const cases = [
    // 移动不改变阅读基准，也不新增或解除尺寸锁。
    {name: 'move', state: expanded, patch: {x: 20, y: 30}, keepSize: true},
    {name: 'move while locked', state: locked, patch: {x: 10}, keepSize: true, lock: true},
    // 改动任一边都要锁住整个矩形，下次展开以手动调整后的尺寸为基准。
    {name: 'height only', state: expanded, patch: {h: 620}, lock: true},
    {name: 'height while locked', state: locked, patch: {h: 480}, lock: true},
    {name: 'width only', state: expanded, patch: {w: 600}, lock: true},
    {name: 'widen and grow', state: expanded, patch: {w: 940, h: 660}, lock: true},
    {name: 'resize again', state: locked, patch: {w: 730}, lock: true},
  ]
  for (const {name, state, patch, keepSize, lock} of cases) {
    const before = state.items[2], resized = change(state, 'C.md', {...before, ...patch})
    const card = resized.items[2]
    assert.equal(card.lockedSize, lock, name)
    assert.equal(card.originalSize, keepSize ? before.originalSize : undefined, name)
    assert.deepEqual(restoreWalk('vault', saveWalk(resized)).items, resized.items, name)
    if (!keepSize) {
      assert.ok(!('lockedSize' in toggleSizeLock(resized, 'C.md').items[2]), name)
      const next = toggleSize(resized, 'C.md', 820, 570).items[2]
      assert.deepEqual(next.originalSize, {w: card.w, h: card.h}, name)
      assert.ok(!('lockedSize' in next), name)
    }
  }
})

test('manual size locks are independent of pinning and cleared on both reading size transitions', () => {
  const start = togglePin(board(), 'A.md')
  const expanded = toggleSize(start, 'A.md', 800, 600)
  // 手动锁定不改变焦点或尺寸；无论当前是普通卡片还是展开阅读，切换尺寸后均移除锁字段。
  for (const [name, state] of [['expand', start], ['restore', expanded]]) {
    const locked = toggleSizeLock(state, 'A.md')
    assert.deepEqual(locked.items[0], {...state.items[0], lockedSize: true}, name)
    assert.equal(locked.history, state.history, name)
    assert.equal(locked.jump, state.jump, name)
    assert.deepEqual(toggleSizeLock(locked, 'A.md'), state, name)
    assert.deepEqual(toggleSize(locked, 'A.md', 800, 600).items, toggleSize(state, 'A.md', 800, 600).items, name)
  }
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
  const narrowed = change(toggleSizeLock(start, 'B.md'), 'C.md', {...start.items[2], w: 360})
  const bothLocked = change(narrowed, 'A.md', {...narrowed.items[0], w: 480})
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
      // B 在 Dock 中也有尺寸锁，但不能占用可见索引。只改过宽的 C 仍保留原高 250px。
      name: 'docked locks do not shift visible sizes',
      state: narrowed,
      expected: [
        {path: 'A.md', pinned: true, x: -224, y: -350, w: 824, h: 700},
        {path: 'C.md', lockedSize: true, x: -600, y: -350, w: 360, h: 250},
      ],
    },
    {
      // 只拖矮 A 后，原宽 800px 也应保留。右边不够放一张时，C 填满下方整行。
      name: 'a height-only resize keeps the original width',
      state: change(start, 'A.md', {...start.items[0], h: 300}), width: 960,
      expected: [
        {path: 'A.md', pinned: true, lockedSize: true, x: -480, y: -350, w: 800, h: 300},
        {path: 'C.md', x: -480, y: -34, w: 960, h: 384},
      ],
    },
    {
      // 4K 画布扣除左右各 12px 后，平分为两张 1900px 卡片。旧位置和展开尺寸都不参与取景。
      name: 'unlocked notes split a 4K workspace at full height',
      state: start, width: 3816, height: 2086,
      expected: [
        {path: 'A.md', pinned: true, x: -1908, y: -1043, w: 1900, h: 2086},
        {path: 'C.md', x: 8, y: -1043, w: 1900, h: 2086},
      ],
    },
    {
      // 收窄左卡到 360px，右卡应一直延伸到 x=1268，保存和重载时仍保留超过 1440px 的宽度。
      name: 'a narrow left lock leaves the full remaining width to the right',
      state: change(start, 'A.md', {...start.items[0], w: 360}), width: 2536,
      expected: [
        {path: 'A.md', pinned: true, lockedSize: true, x: -1268, y: -350, w: 360, h: 600},
        {path: 'C.md', x: -892, y: -350, w: 2160, h: 700},
      ],
    },
    {
      // 两卡都曾手动调整。C 在原列表排第三、可见列表排第二，取焦点时必须跳过 Dock 中的 B。
      name: 'a fully locked grid preserves the focused visible note size',
      state: activate(bothLocked, 'C.md'), width: 2536,
      expected: [
        {path: 'A.md', pinned: true, x: -892, y: -350, w: 2160, h: 700},
        {path: 'C.md', lockedSize: true, x: -1268, y: -350, w: 360, h: 250},
      ],
    },
    {
      // 两张可见卡片都锁定时，连线方向保持 C → A。只给焦点 A 保留锁，C 的新尺寸不再显示为手动锁定。
      name: 'a fully locked pair keeps only the active target locked',
      state: open(bothLocked, 'A.md', 'C.md'),
      expected: [
        {path: 'A.md', pinned: true, lockedSize: true, x: 120, y: -350, w: 480, h: 600},
        {path: 'C.md', x: -600, y: -350, w: 664, h: 700},
      ],
    },
    {
      // C 调到左侧后保持尺寸，A 补满扣除 56px 连线间距后的剩余空间。
      name: 'the visible lock follows a reversed hop',
      state: open(narrowed, 'A.md', 'C.md'),
      expected: [
        {path: 'A.md', pinned: true, x: -184, y: -350, w: 784, h: 700},
        {path: 'C.md', lockedSize: true, x: -600, y: -350, w: 360, h: 250},
      ],
    },
    {
      // 取消 C 的锁，下次平铺重新均分，C → A 的左右顺序不变。
      name: 'unlocking restores equal widths on the next tile',
      state: toggleSizeLock(open(narrowed, 'A.md', 'C.md'), 'C.md'),
      expected: [
        {path: 'A.md', pinned: true, x: 28, y: -350, w: 572, h: 700},
        {path: 'C.md', x: -600, y: -350, w: 572, h: 700},
      ],
    },
  ]
  for (const {name, state, width = 1200, height = 700, expected} of cases) {
    const tiled = tileCards(state, width, height)
    if (!expected) {
      assert.equal(tiled, state, name)
      continue
    }
    assert.deepEqual(splitCards(tiled.items).visible, expected, name)
    assert.equal(tiled.items[1], state.items[1], name)
    assert.equal(tiled.hops, state.hops, name)
    assert.equal(tiled.history, state.history, name)
    assert.equal(tiled.index, state.index, name)
    // 只有平铺请求使用贴边取景，普通的全部恢复仍使用阅读区域。
    assert.deepEqual(tiled.jump, {to: state.history[state.index], fit: true, tiled: true}, name)
    assert.deepEqual(tileCards(tiled, width, height).items, tiled.items, name)
    const restored = restoreWalk('vault', saveWalk(tiled))
    assert.deepEqual(restored.items, tiled.items, name)
    assert.deepEqual(restored.hops, tiled.hops, name)
  }
})

test('visible hops get unobstructed connectors regardless of note opening order', () => {
  const cases = [
    // 先开目标，再从来源跳转。箭头应从左卡右边缘指向右卡左边缘，完整穿过 56px 的空隙。
    {name: 'target opened first', paths: 'BA', edges: ['AB'], wires: ['M -28 0 C 0 0 0 0 28 0']},
    // 来源贴顶，箭头从锁定卡的垂直中点出发，在 56px 通道内到达目标卡中点。
    {name: 'locked source opened last', paths: 'BA', edges: ['AB'], locks: {A: [400, 300]}, wires: ['M -200 -200 C -172 -200 -172 0 -144 0']},
    // 同一个矮来源分别连接上下分支，两条线都只能在列间转向。
    {name: 'short locked source with two branches', paths: 'ABC', edges: ['AB', 'AC'], locks: {A: [400, 300]}, wires: [
      'M -200 -200 C -172 -200 -172 -185 -144 -185', 'M -200 -200 C -172 -200 -172 185 -144 185',
    ]},
    // 链式访问时中间卡片占满整列，左右两条边分别连接来源和末端。
    {name: 'short locked source in a chain', paths: 'ABC', edges: ['AB', 'BC'], locks: {A: [400, 300]}, wires: [
      'M -200 -200 C -172 -200 -172 0 -144 0', 'M 200 0 C 228 0 228 0 256 0',
    ]},
    // 视口容不下两个锁和目标的最小宽度，扩展整行后两段连线仍有独立的间距。
    {name: 'overflowing chain', paths: 'CBA', edges: ['AB', 'BC'], locks: {A: [400, 300], B: [520, 430]}, width: 1000, wires: [
      'M -254 -200 C -226 -200 -226 -135 -198 -135', 'M 322 -135 C 350 -135 350 0 378 0',
    ]},
    // 左列 D 比 A 窄，C → D 离开通道后水平抵达 D。B → C 只使用右列行间的 40px。
    {name: 'fold to a narrower target', paths: 'ACBD', edges: ['AB', 'BC', 'CD'], locks: {A: [450, 310], D: [300, 250]}, width: 800, wires: [
      'M 50 -195 C 78 -195 78 -185 106 -185', 'M 253 -20 C 253 0 253 0 253 20', 'M 106 185 C 78 185 78 125 50 125 H -100',
    ]},
    // A 下方的 D 更宽，A → C 必须先水平到达列边界，再向下弯曲，避免被 D 遮住。
    {name: 'pass a wider sibling', paths: 'ADBC', edges: ['AB', 'DC', 'AC'], locks: {A: [300, 250], D: [450, 330]}, width: 800, wires: [
      'M -100 -225 H 50 C 78 -225 78 -185 106 -185', 'M 50 105 C 78 105 78 185 106 185',
      'M -100 -225 H 50 C 78 -225 78 185 106 185',
    ]},
    // B、C 同列且宽度不同。B → D 沿共用的左边缘绕过中间的 C。
    {name: 'skip a wide locked sibling', paths: 'ABCD', edges: ['AB', 'AC', 'AD', 'BD'], locks: {B: [410, 275], C: [800, 250]}, wires: [
      'M -256 0.5 C -228 0.5 -228 -276.5 -200 -276.5', 'M -256 0.5 C -228 0.5 -228 26 -200 26',
      'M -256 0.5 C -228 0.5 -228 303 -200 303', 'M -200 -276.5 C -228 -276.5 -228 303 -200 303',
    ]},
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
  for (const {name, paths, edges, wires, locks = {}, width = 1200} of cases) {
    let state = restoreWalk('vault')
    for (const path of paths) state = open(state, path)
    for (const [from, to] of edges) state = open(state, to, from)
    for (const [path, [w, h]] of Object.entries(locks)) state = change(state, path, {...state.items[paths.indexOf(path)], w, h})
    const tiled = tileCards(state, width, 700)
    const cards = new Map(tiled.items.map(c => [c.path, c]))
    assert.deepEqual([...cards.keys()], [...paths], name)
    for (const [path, size] of Object.entries(locks)) {
      const {w, h} = cards.get(path)
      assert.deepEqual([w, h], size, name)
    }
    const pathsByHop = tiled.hops.map(({from, to}) => connector(cards.get(from), cards.get(to), tiled.items))
    assert.deepEqual(pathsByHop, wires, name)
    for (const wire of pathsByHop) assertClearWire(wire, tiled.items, name)
    assert.deepEqual(tileCards(tiled, width, 700).items, tiled.items, name)
  }
})

// 贝塞尔曲线总在端点与控制点的包围盒内。逐段验证包围盒不进入任何卡片内部，允许接触边缘。
function assertClearWire(wire, cards, name) {
  const [, x, y, ...parts] = wire.split(' ')
  let px = Number(x), py = Number(y)
  while (parts.length) {
    const command = parts.shift()
    assert.ok(command === 'H' || command === 'C', wire)
    const points = command === 'H' ? [Number(parts.shift()), py] : parts.splice(0, 6).map(Number)
    const xs = [px, ...points.filter((_, i) => i % 2 === 0)], ys = [py, ...points.filter((_, i) => i % 2)]
    for (const card of cards) {
      assert.ok(card.x >= Math.max(...xs) || card.x + card.w <= Math.min(...xs) ||
        card.y >= Math.max(...ys) || card.y + card.h <= Math.min(...ys), name + ' ' + card.path + ' ' + wire)
    }
    px = xs.at(-1)
    py = ys.at(-1)
  }
}
