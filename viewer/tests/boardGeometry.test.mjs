import assert from 'node:assert/strict'
import test from 'node:test'
import {bounds, canvasPoint, connector, place, tile} from '../src/boardGeometry.ts'

test('center the first card and continue from the last card by default', () => {
  const first = place([], undefined, 300, 200)
  assert.deepEqual(first, {x: -150, y: -100, w: 300, h: 200})
  const next = place([first], first, 200, 120)
  assert.deepEqual(next, {x: 222, y: -60, w: 200, h: 120})
  assert.deepEqual(place([first, next], undefined, 320, 180), {x: 494, y: -90, w: 320, h: 180})
})

test('branches fill the nearest free space on both sides of the same column', () => {
  const root = {x: 0, y: 0, w: 120, h: 80}
  const cards = [root]
  for (const y of [0, 116, -116, 232, -232]) {
    const branch = place(cards, root, 120, 80)
    assert.deepEqual(branch, {x: 192, y, w: 120, h: 80})
    cards.push(branch)
  }
})

test('dragged cards of different sizes block placement regardless of input order', () => {
  const root = {x: 0, y: 0, w: 120, h: 80}
  const cards = [root, {x: 200, y: -90, w: 120, h: 100}, {x: 230, y: 34, w: 90, h: 20}]
  const next = place(Object.freeze(cards), root, 120, 80)
  assert.deepEqual(next, {x: 192, y: 90, w: 120, h: 80})
  assert.deepEqual(place([...cards].reverse(), root, 120, 80), next)
})

test('connect facing side centers in either direction after dragging', () => {
  const a = {x: 0, y: 0, w: 120, h: 80}
  const b = {x: 200, y: 20, w: 80, h: 60}
  assert.equal(connector(a, b), 'M 120 40 C 160 40 160 50 200 50')
  assert.equal(connector(b, a), 'M 200 50 C 160 50 160 40 120 40')
  b.x = 40
  b.y = -120
  assert.equal(connector(a, b), 'M 60 0 C 60 -30 80 -30 80 -60')
  assert.equal(connector(b, a), 'M 80 -60 C 80 -30 60 -30 60 0')
})

test('bounds include every outer edge and handle an empty board', () => {
  assert.deepEqual(bounds([]), {x: 0, y: 0, w: 0, h: 0})
  assert.deepEqual(
    bounds([
      {x: -80, y: 10, w: 30, h: 100},
      {x: 0, y: -20, w: 40, h: 50},
    ]),
    {x: -80, y: -20, w: 120, h: 130}
  )
})

test('viewport center and double click positions undo both pan and zoom', () => {
  const camera = {x: 120, y: -55, zoom: 0.5}
  assert.deepEqual(canvasPoint(camera), {x: -240, y: 110})
  assert.deepEqual(canvasPoint(camera, 135, -45), {x: 30, y: 20})
})

test('tile arranges cards into side-by-side splits and balanced grids within size bounds', () => {
  const cases = [
    {
      // 0 张卡片返回空列表
      name: 'empty',
      count: 0, width: 1200, height: 700,
      expected: [],
    },
    {
      // 2 张卡片左右均分，中间保留 16px 间距，填满可用阅读区域
      name: 'two cards split left and right',
      count: 2, width: 1200, height: 700,
      expected: [
        {x: -600, y: -350, w: 592, h: 700},
        {x: 8, y: -350, w: 592, h: 700},
      ],
    },
    {
      // 目标卡先打开，仍要把源卡放在左侧，中央 56px 全部留给连线和箭头。
      name: 'a reversed pair faces across the wire gutter',
      count: 2, width: 1200, height: 700, hops: [[1, 0]],
      expected: [
        {x: 28, y: -350, w: 572, h: 700},
        {x: -600, y: -350, w: 572, h: 700},
      ],
    },
    {
      // 分支共用右列，两个目标之间留出 40px，避免连向远端的线被近端卡片遮住。
      name: 'a fork stacks siblings across from their source',
      count: 3, width: 1200, height: 700, hops: [[1, 0], [1, 2]],
      expected: [
        {x: 28, y: -350, w: 572, h: 330},
        {x: -600, y: -350, w: 572, h: 700},
        {x: 28, y: 20, w: 572, h: 330},
      ],
    },
    {
      // 两个来源汇入同一张卡片时，先打开的目标不能挤到来源之间。
      name: 'converging links share a target column',
      count: 3, width: 1200, height: 700, hops: [[2, 0], [1, 0]],
      expected: [
        {x: 28, y: -350, w: 572, h: 700},
        {x: -600, y: -350, w: 572, h: 330},
        {x: -600, y: 20, w: 572, h: 330},
      ],
    },
    {
      // 窄屏只能容纳两列，链路在右侧向下折返，相邻两跳不跨越其他卡片。
      name: 'a long chain turns at the column limit',
      count: 4, width: 800, height: 700, hops: [[0, 1], [1, 2], [2, 3]],
      expected: [
        {x: -400, y: -350, w: 372, h: 330},
        {x: 28, y: -350, w: 372, h: 330},
        {x: 28, y: 20, w: 372, h: 330},
        {x: -400, y: 20, w: 372, h: 330},
      ],
    },
    {
      // 只有一对卡片相连时，其他笔记仍要利用第三列，避免所有笔记挤入狭长的两列。
      name: 'unlinked cards fill a balanced grid around a pair',
      count: 6, width: 1198, height: 700, hops: [[0, 1]],
      expected: [
        {x: -599, y: -350, w: 362, h: 330},
        {x: -181, y: -350, w: 362, h: 330},
        {x: 237, y: -350, w: 362, h: 330},
        {x: -599, y: 20, w: 362, h: 330},
        {x: -181, y: 20, w: 362, h: 330},
        {x: 237, y: 20, w: 362, h: 330},
      ],
    },
    {
      // 无起点的双向边按原顺序只排一次，视口过小时交给相机缩放，保留最小卡宽和连线间距。
      name: 'reciprocal hops keep a single readable pair on a tiny viewport',
      count: 2, width: 400, height: 180, hops: [[0, 1], [1, 0]],
      expected: [
        {x: -304, y: -112, w: 276, h: 224},
        {x: 28, y: -112, w: 276, h: 224},
      ],
    },
    {
      // 宽屏 3 张卡片采用 3 列并排，便于同屏对照阅读
      name: 'three cards on wide viewport use three columns',
      count: 3, width: 1200, height: 700,
      expected: [
        {x: -599, y: -350, w: 389, h: 700},
        {x: -194, y: -350, w: 389, h: 700},
        {x: 211, y: -350, w: 389, h: 700},
      ],
    },
    {
      // 较窄视口 3 张卡片采用上 2 下 1 网格，底行卡片自动铺满整行宽度
      name: 'three cards on narrower viewport wrap with full-width bottom row',
      count: 3, width: 800, height: 700,
      expected: [
        {x: -400, y: -350, w: 392, h: 342},
        {x: 8, y: -350, w: 392, h: 342},
        {x: -400, y: 8, w: 800, h: 342},
      ],
    },
    {
      // 4 张卡片按 2×2 网格均匀分布
      name: 'four cards form a 2x2 grid',
      count: 4, width: 1200, height: 700,
      expected: [
        {x: -600, y: -350, w: 592, h: 342},
        {x: 8, y: -350, w: 592, h: 342},
        {x: -600, y: 8, w: 592, h: 342},
        {x: 8, y: 8, w: 592, h: 342},
      ],
    },
    {
      // 5 张卡片采用上 3 下 2 网格，底行两张等宽对齐整行外沿
      name: 'five cards balance 3 on top and 2 across the bottom',
      count: 5, width: 1200, height: 700,
      expected: [
        {x: -599, y: -350, w: 389, h: 342},
        {x: -194, y: -350, w: 389, h: 342},
        {x: 211, y: -350, w: 389, h: 342},
        {x: -599, y: 8, w: 591, h: 342},
        {x: 8, y: 8, w: 591, h: 342},
      ],
    },
    {
      // 极小视口下仍保证每张卡片不小于最小可读尺寸 (276×224)
      name: 'tiny viewport clamps to minimum card dimensions',
      count: 2, width: 400, height: 180,
      expected: [
        {x: -284, y: -112, w: 276, h: 224},
        {x: 8, y: -112, w: 276, h: 224},
      ],
    },
  ]

  for (const tc of cases) {
    assert.deepEqual(tile(tc.count, tc.width, tc.height, tc.hops), tc.expected, tc.name)
  }
})
