import assert from 'node:assert/strict'
import test from 'node:test'
import {bounds, canvasPoint, connector, noteLimits, place, tile} from '../src/boardGeometry.ts'
import {cardCamera, readingArea, tilingArea} from '../src/boardViewport.ts'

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

function assertSpacing(cards, hops, cover, name) {
  const [gx, gy] = hops ? [56, 40] : [16, 16]
  for (const [i, a] of cards.entries()) {
    for (const b of cards.slice(i + 1)) {
      assert.ok(a.x + a.w + gx <= b.x || b.x + b.w + gx <= a.x || a.y + a.h + gy <= b.y || b.y + b.h + gy <= a.y, name)
    }
  }
  if (cover) {
    // 每张卡右、下各补一个间距。已验证互不重叠，补齐后总面积等于外框即可排除内部空洞。
    const {w, h} = bounds(cards)
    assert.equal(cards.reduce((sum, r) => sum + (r.w + gx) * (r.h + gy), 0), (w + gx) * (h + gy), name)
  }
}

test('tiling and camera fit share all four screen edges at any zoom', () => {
  const cases = [
    {
      // 无顶栏的 4K 画布只留 12px 外沿。右下角缩略图和左下角操作区不占整行。
      name: '4K split with corner overlays', width: 3840, height: 2160, toolbar: 2108, readingBottom: 2094,
      expected: [{x: 12, y: 12, w: 1900, h: 2086}, {x: 1928, y: 12, w: 1900, h: 2086}],
    },
    {
      // Dock 与工具栏共用上沿 1389。平铺留 10px，普通阅读留 14px，不再扣第二行。
      name: 'sidebar, scope tools and inline dock', width: 2561, height: 1441, header: 40, scope: true,
      library: {offsetLeft: 8, offsetWidth: 320}, toolbar: 1389, readingBottom: 1375, locks: [{w: 360, h: 300}], hops: [[0, 1]],
      expected: [{x: 340, y: 84, w: 360, h: 300}, {x: 756, y: 84, w: 1793, h: 1295}],
    },
    {
      // 用非默认高度验证两种取景都读取工具栏的实际位置。
      name: 'raised toolbar', width: 1280, height: 800, toolbar: 720, readingBottom: 706,
      expected: [{x: 12, y: 12, w: 620, h: 698}, {x: 648, y: 12, w: 620, h: 698}],
    },
    {
      // 800px 视口容不下 1268 + 56 + 276，取景缩至一半。矮卡贴顶，右卡放大到 1400px 后正好铺满屏高。
      name: 'wide lock forces a zoom-out', width: 824, height: 776, zoom: 0.5,
      locks: [{w: 1268, h: 300}], hops: [[0, 1]],
      expected: [{x: 12, y: 12, w: 634, h: 150}, {x: 674, y: 12, w: 138, h: 700}],
    },
    {
      // 截图中的可用区域为 2500×1200。两张来源连到六张分支，再连到末列，中央列至少高 6×224 + 5×40。
      name: 'two sources, six branches and one target on a wide screen', count: 9, width: 2524, height: 1276,
      hops: [[0, 2], [1, 2], [0, 3], [0, 4], [1, 5], [1, 6], [1, 7], [2, 8]], columns: [2, 6, 1], zoom: 1200 / 1544,
    },
    {
      // 窄屏折返为四列，最小总宽为 4×276 + 3×56。缩放后四列都应铺到底边。
      name: 'four folded hop columns overflow horizontally', count: 16, width: 824, height: 1276,
      hops: Array.from({length: 15}, (_, i) => [i, i + 1]), columns: [4, 4, 4, 4], zoom: 800 / 1272,
    },
    {
      // 末列整列锁定，只有左列的两张分支可以吸收额外宽度。小数尺寸不能挤占连线间距。
      name: 'a mixed column grows beside a fixed target', count: 4, width: 1224, height: 776,
      hops: [[0, 3], [1, 3], [2, 3]], locks: [{w: 353.5, h: 240.5}, undefined, undefined, {w: 399.5, h: 530.5}],
      columns: [3, 1], zoom: 700 / 768.5,
    },
    {
      // 无锁网格分别由三行的高度和五列的宽度决定缩放比例。
      name: 'three grid rows overflow vertically', count: 12, width: 1624, height: 576, zoom: 500 / 704,
    },
    {
      name: 'five grid columns overflow horizontally', count: 20, width: 1024, height: 1276, zoom: 1000 / 1444,
    },
    {
      // 视口比一张卡还窄，纵向仍放得下两张。保留单列，避免额外缩小取景。
      name: 'a viewport narrower than one card keeps a single stack', width: 274, height: 1076, zoom: 250 / 276,
    },
    {
      // 反过来，高度不足一行时保留横排。
      name: 'a viewport shorter than one card keeps a single row', count: 4, width: 1624, height: 256, zoom: 180 / 224,
    },
    {
      // 锁下方只能放一张，其余十张将右区撑到五列。两块区域都应使用缩放后的高度。
      name: 'overflow adds columns to the right of a lock', count: 12, width: 1224, height: 776,
      locks: [{w: 420, h: 300}], zoom: 1200 / 1880, cover: true,
    },
    {
      // 超宽横幅决定缩放比例，下方两张卡片应平分放大后的整行。
      name: 'oversized banner above a flexible row', count: 3, width: 1224, height: 776,
      locks: [{w: 1600, h: 300}], zoom: 1200 / 1600, cover: true,
    },
    {
      // 最右侧的高锁决定缩放比例，两把锁之间的卡片应填满新增宽度。
      name: 'a flexible region between two locks', count: 3, width: 1224, height: 776,
      locks: [{w: 500, h: 224}, {w: 350, h: 1350}], zoom: 700 / 1350,
    },
    {
      // 即使无需缩放，右侧锁也不能挡住左下方唯一可伸展的卡片，导致右边整列留空。
      name: 'a trailing lock reaches the right edge at full zoom', count: 3, width: 1224, height: 776,
      locks: [{w: 550, h: 240}, {w: 340, h: 465}],
    },
    {
      // 尚无工具栏时按底部 64px 计算，不再额外扣一次阅读边距。
      name: 'without bottom controls', width: 1920, height: 1080, header: 40,
      expected: [{x: 12, y: 52, w: 940, h: 964}, {x: 968, y: 52, w: 940, h: 964}],
    },
  ]
  for (const tc of cases) {
    const {name, width, height, header = 0, library, scope, toolbar, readingBottom, locks, hops, count = 2, columns, zoom = 1, expected} = tc
    const parent = {'.library:not([hidden])': library, '.scope-tools': scope}
    const panels = {
      '.canvas-toolbar': toolbar && {offsetTop: toolbar},
      '.minimap': {offsetTop: height - 112, offsetLeft: width - 164, offsetHeight: 96},
    }
    const plot = {
      clientWidth: width, clientHeight: height,
      parentElement: {querySelector: key => parent[key], getBoundingClientRect: () => ({top: header})},
      getBoundingClientRect: () => ({top: 0, left: 0}),
      querySelector: key => panels[key],
      closest: () => ({querySelector: () => ({getBoundingClientRect: () => ({top: height - 52, right: 187})})}),
    }
    const area = tilingArea(plot)
    if (toolbar) {
      assert.equal(readingArea(plot, 320).bottom, readingBottom, name)
      // 只有普通阅读的卡片延伸到缩略图时，才需避开右下角。
      assert.equal(readingArea(plot, area.width).bottom, height - 112 - 14, name)
    }
    const cards = tile(count, area.width, area.height, hops, locks)
    const rect = bounds(cards), cam = cardCamera(plot, rect, true)
    assert.equal(cards.length, count, name)
    assert.equal(cam.zoom, zoom, name)
    // 世界坐标向下取整后，屏幕上最多只差一个像素，不能靠进一步缩小取景来消除空白。
    assert.ok(Math.abs(rect.w * cam.zoom - area.width) <= 1, name)
    assert.ok(Math.abs(rect.h * cam.zoom - area.height) <= 1, name)
    assertSpacing(cards, hops, tc.cover ?? !locks, name)
    locks?.forEach((size, i) => {
      if (size) assert.deepEqual({w: cards[i].w, h: cards[i].h}, size, name)
    })
    if (columns) {
      const groups = Map.groupBy(cards, c => c.x)
      assert.deepEqual([...groups.values()].map(col => col.length), columns, name)
    }
    // 画布原点在视口中心。叠加取景位移后，逐张核对真实屏幕坐标和宽高。
    if (expected) assert.deepEqual(cards.map(({x, y, w, h}) => ({
      x: width / 2 + cam.x + x * zoom, y: height / 2 + cam.y + y * zoom, w: w * zoom, h: h * zoom,
    })), expected, name)
    assert.ok(cardCamera(plot, rect).zoom < 1, name)
    // 超大卡片开始拖动时不能突然跳回普通卡片的尺寸上限。
    for (const {w, h} of cards) {
      const {maxW, maxH} = noteLimits(w, h)
      assert.ok(maxW >= w && maxH >= h, name)
    }
  }
})

test('tilingArea ignores collapsed or hover-peeking sidebars so tiles fill the full canvas width', () => {
  const makePlot = (library) => {
    const parent = {
      getBoundingClientRect: () => ({top: 0}),
      querySelector: sel => (sel === '.library:not([hidden])' ? library : null),
    }
    return {
      clientWidth: 1440,
      clientHeight: 900,
      parentElement: parent,
      getBoundingClientRect: () => ({top: 0}),
      querySelector: () => ({offsetTop: 850}),
      closest: () => null,
    }
  }
  const closed = tilingArea(makePlot({offsetLeft: 8, offsetWidth: 340, dataset: {open: 'false', peek: 'false'}}))
  assert.equal(closed.left, 12)
  assert.equal(closed.width, 1440 - 24)

  const peeking = tilingArea(makePlot({offsetLeft: 8, offsetWidth: 340, dataset: {open: 'true', peek: 'true'}}))
  assert.equal(peeking.left, 12)
  assert.equal(peeking.width, 1440 - 24)

  const pinned = tilingArea(makePlot({offsetLeft: 8, offsetWidth: 340, dataset: {open: 'true', peek: 'false'}}))
  assert.equal(pinned.left, 348 + 12)
  assert.equal(pinned.width, 1440 - 360 - 12)
})

test('tile fills each row and column while respecting minimum sizes and gutters', () => {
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
      // 两张卡片时优先左右分栏。即使左下方也放得下卡片，右卡仍占满全部高度。
      name: 'a short lock leaves a full-height peer',
      count: 2, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}],
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -184, y: -350, w: 784, h: 700},
      ],
    },
    {
      // 右侧刚好能放最小宽度时，即使下方面积更大，唯一的未锁定卡片仍应靠右铺满高度。
      name: 'one peer prefers the right strip at the exact minimum width',
      count: 2, width: 1200, height: 700, lockedSizes: [{w: 908, h: 224}],
      expected: [
        {x: -600, y: -350, w: 908, h: 224},
        {x: 324, y: -350, w: 276, h: 700},
      ],
    },
    {
      // 锁定卡最后打开，仍按原索引返回。右边只剩 84px，下方卡片应横跨整块画布。
      name: 'a wide banner leaves a full-width peer',
      count: 2, width: 1200, height: 700, lockedSizes: [undefined, {w: 1100, h: 300}],
      expected: [
        {x: -600, y: -34, w: 1200, h: 384},
        {x: -600, y: -350, w: 1100, h: 300},
      ],
    },
    {
      // 右卡取最小宽度，总宽 1392px。高度同步扩到 700×1392/1200，缩放后填满视口。
      name: 'a nearly full lock still leaves a readable neighbor',
      count: 2, width: 1200, height: 700, lockedSizes: [{w: 1100, h: 610}],
      expected: [
        {x: -696, y: -406, w: 1100, h: 610},
        {x: 420, y: -406, w: 276, h: 812},
      ],
    },
    {
      // 手动缩成 400×300 后，下一张补左下角的 400×384，最后一张填满右侧。
      name: 'three cards cover both sides of a lock',
      count: 3, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}], cover: true,
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -600, y: -34, w: 400, h: 384},
        {x: -184, y: -350, w: 784, h: 700},
      ],
    },
    {
      // 右区面积较大，分到两张。右区内部再扣一次间距，列宽均为 384。
      name: 'four cards split the larger right region',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}], cover: true,
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -600, y: -34, w: 400, h: 384},
        {x: -184, y: -350, w: 384, h: 700},
        {x: 216, y: -350, w: 384, h: 700},
      ],
    },
    {
      // 下方区域占比超过一半，分到两张，右侧窄列单独放一张。
      name: 'four cards split the larger lower region',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 800, h: 240}], cover: true,
      expected: [
        {x: -600, y: -350, w: 800, h: 240},
        {x: -600, y: -94, w: 392, h: 444},
        {x: -192, y: -94, w: 392, h: 444},
        {x: 216, y: -350, w: 384, h: 700},
      ],
    },
    {
      // 下方高度不足，右侧 384px 只能容纳一列，改为上下平分。
      name: 'a tall lock leaves a narrow stack',
      count: 3, width: 1200, height: 700, lockedSizes: [{w: 800, h: 600}],
      expected: [
        {x: -600, y: -350, w: 800, h: 600},
        {x: 216, y: -350, w: 384, h: 342},
        {x: 216, y: 8, w: 384, h: 342},
      ],
    },
    {
      // 上方通栏占满宽度，下方只够一行，三张卡片均高 284px。
      name: 'a banner leaves a single shallow row',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 1200, h: 400}], cover: true,
      expected: [
        {x: -600, y: -350, w: 1200, h: 400},
        {x: -600, y: 66, w: 390, h: 284},
        {x: -194, y: 66, w: 389, h: 284},
        {x: 211, y: 66, w: 389, h: 284},
      ],
    },
    {
      // 每行左边锁定不同宽高，右边分别吃满各行剩余宽度。
      name: 'two different locks leave two independent rows',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}, {w: 350, h: 384}], cover: true,
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -600, y: -34, w: 350, h: 384},
        {x: -184, y: -350, w: 784, h: 300},
        {x: -234, y: -34, w: 834, h: 384},
      ],
    },
    {
      // 两列上方分别锁高，下面各自延伸到底部，最后一列独占剩余的 328px。
      name: 'two locks leave independent lower cells and a full-height column',
      count: 5, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}, {w: 440, h: 320}], cover: true,
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -184, y: -350, w: 440, h: 320},
        {x: -600, y: -34, w: 400, h: 384},
        {x: -184, y: -14, w: 440, h: 364},
        {x: 272, y: -350, w: 328, h: 700},
      ],
    },
    {
      // 同列两把锁的高度正好占满画布，唯一未锁定的笔记应填满右侧整列。
      name: 'stack two locks to keep the full-height remainder',
      count: 3, width: 1200, height: 700, lockedSizes: [{w: 400, h: 300}, {w: 400, h: 384}], cover: true,
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -600, y: -34, w: 400, h: 384},
        {x: -184, y: -350, w: 784, h: 700},
      ],
    },
    {
      // 两张锁定卡高度不同，下方只有一张可横向延展，需同时覆盖两张锁定卡的宽度和列间距。
      name: 'a bottom card can grow across both locked columns',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 300, h: 350}, {w: 450, h: 450}],
      expected: [
        {x: -600, y: -350, w: 300, h: 350},
        {x: -284, y: -350, w: 450, h: 450},
        {x: -600, y: 116, w: 766, h: 234},
        {x: 182, y: -350, w: 418, h: 700},
      ],
    },
    {
      // 右上卡比左上卡矮 50px，右下卡应向上延伸这 50px，不能被左列的行高限制。
      name: 'a lower cell expands up to its shorter neighbor',
      count: 4, width: 1200, height: 700, lockedSizes: [{w: 550, h: 300}, {w: 500, h: 250}],
      expected: [
        {x: -600, y: -350, w: 550, h: 300},
        {x: -34, y: -350, w: 500, h: 250},
        {x: -600, y: -34, w: 592, h: 384},
        {x: 8, y: -84, w: 592, h: 434},
      ],
    },
    {
      // 三张都锁时只保留最后一张焦点卡的宽高，其余两张分别补下方和右侧。
      name: 'only the active lock survives a fully locked grid',
      count: 3, width: 1200, height: 700, lockedSizes: [{w: 300, h: 260}, {w: 500, h: 340}, {w: 400, h: 300}], active: 2, cover: true,
      expected: [
        {x: -600, y: -34, w: 400, h: 384},
        {x: -184, y: -350, w: 784, h: 700},
        {x: -600, y: -350, w: 400, h: 300},
      ],
    },
    {
      // 没有可见焦点，所有卡片参与均分，不再沿用之前手动调整的比例。
      name: 'all locks without a focus use the normal grid',
      count: 2, width: 1200, height: 700, lockedSizes: [{w: 350, h: 400}, {w: 780, h: 310}], cover: true,
      expected: [
        {x: -600, y: -350, w: 592, h: 700},
        {x: 8, y: -350, w: 592, h: 700},
      ],
    },
    {
      // 只限制最小宽高。大屏上已拖到 1700×1800 的卡片不能缩回普通拖动上限。
      name: 'clamp only the minimum dimensions',
      count: 3, width: 2300, height: 1800, lockedSizes: [{w: 175, h: 120}, {w: 1700, h: 1800}],
      expected: [
        {x: -1150, y: -900, w: 276, h: 224},
        {x: -858, y: -900, w: 1700, h: 1800},
        {x: 858, y: -900, w: 292, h: 1800},
      ],
    },
    {
      // 连线占用 56px。矮卡贴顶，右卡宽 744px 且占满 700px 高度。
      name: 'a short source and full-height target',
      count: 2, width: 1200, height: 700, hops: [[0, 1]], lockedSizes: [{w: 400, h: 300}],
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -144, y: -350, w: 744, h: 700},
      ],
    },
    {
      // 三张卡片逆序打开，总宽为 400 + 520 + 276 + 2×56。右卡高度按 1308/1000 放大后向下取整。
      name: 'two locks push the reversed chain past the viewport',
      count: 3, width: 1000, height: 700, hops: [[2, 1], [1, 0]], lockedSizes: [undefined, {w: 520, h: 430}, {w: 400, h: 300}],
      expected: [
        {x: 378, y: -457, w: 276, h: 915},
        {x: -198, y: -457, w: 520, h: 430},
        {x: -654, y: -457, w: 400, h: 300},
      ],
    },
    {
      // 两张都锁，当前卡片在反向连线右端，左卡补满空白，箭头仍只占 56px。
      name: 'fully locked pair keeps only the focused size across a reversed hop',
      count: 2, width: 1200, height: 700, hops: [[1, 0]], lockedSizes: [{w: 360, h: 300}, {w: 410, h: 365}], active: 0,
      expected: [
        {x: 240, y: -350, w: 360, h: 300},
        {x: -600, y: -350, w: 784, h: 700},
      ],
    },
    {
      // 焦点在右列第二张，整列保持 360px，首张分到 1801 - 400 - 40 的高度。
      name: 'a focused branch keeps both dimensions in a fully locked fork',
      count: 3, width: 2300, height: 1801, hops: [[1, 0], [1, 2]],
      lockedSizes: [{w: 360, h: 250}, {w: 400, h: 300}, {w: 360, h: 400}], active: 2,
      expected: [
        {x: 790, y: -900, w: 360, h: 1361},
        {x: -1150, y: -900, w: 1884, h: 1801},
        {x: 790, y: 501, w: 360, h: 400},
      ],
    },
    {
      // 折返后左列两张卡片宽高不同。列宽取最大值，右列保持整条竖直连线通道。
      name: 'folded chain reserves the wider of two locks in the same column',
      count: 4, width: 800, height: 700, hops: [[3, 0], [0, 2], [2, 1]],
      lockedSizes: [undefined, {w: 450, h: 310}, undefined, {w: 300, h: 250}],
      expected: [
        {x: 106, y: -350, w: 294, h: 330},
        {x: -400, y: -60, w: 450, h: 310},
        {x: 106, y: 20, w: 294, h: 330},
        {x: -400, y: -350, w: 300, h: 250},
      ],
    },
    {
      // 来源先锁定，右列的两个分支平分高度，中间留 40px。
      name: 'two branches span the full height beside a short source',
      count: 3, width: 1200, height: 700, hops: [[1, 0], [1, 2]], lockedSizes: [undefined, {w: 400, h: 300}],
      expected: [
        {x: -144, y: -350, w: 744, h: 330},
        {x: -600, y: -350, w: 400, h: 300},
        {x: -144, y: 20, w: 744, h: 330},
      ],
    },
    {
      // 目标之一锁定时，同列另一张补满剩余高度，来源吃满左侧剩余宽度。
      name: 'a locked branch sets column width and leaves the remaining height to its sibling',
      count: 3, width: 1200, height: 700, hops: [[0, 1], [0, 2]], lockedSizes: [undefined, {w: 410, h: 250}],
      expected: [
        {x: -600, y: -350, w: 734, h: 700},
        {x: 190, y: -350, w: 410, h: 250},
        {x: 190, y: -60, w: 410, h: 410},
      ],
    },
    {
      // 两列都有锁时，仅右下卡片可伸展。它需要同时占满该列的剩余宽高。
      name: 'a single flexible branch absorbs both dimensions when every column has a lock',
      count: 3, width: 1200, height: 700, hops: [[0, 1], [0, 2]], lockedSizes: [{w: 400, h: 300}, {w: 335, h: 280}],
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -144, y: -350, w: 335, h: 280},
        {x: -144, y: -30, w: 744, h: 380},
      ],
    },
    {
      // 链式访问保留两个独立的 56px 通道，末两列等宽且占满高度。
      name: 'a short source leaves two full-height columns in a chain',
      count: 3, width: 1200, height: 700, hops: [[0, 1], [1, 2]], lockedSizes: [{w: 400, h: 300}],
      expected: [
        {x: -600, y: -350, w: 400, h: 300},
        {x: -144, y: -350, w: 344, h: 700},
        {x: 256, y: -350, w: 344, h: 700},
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
      // 双向边只排一次。视口比最小卡高还矮，仍按实际高度 180×608/400 计算。
      name: 'reciprocal hops keep a single readable pair on a tiny viewport',
      count: 2, width: 400, height: 180, hops: [[0, 1], [1, 0]],
      expected: [
        {x: -304, y: -136, w: 276, h: 273},
        {x: 28, y: -136, w: 276, h: 273},
      ],
    },
    {
      // 1200 减去两个间距后不能被 3 整除，首卡多分 1px，左右外沿恰好是 ±600。
      name: 'three cards on wide viewport use three columns',
      count: 3, width: 1200, height: 700,
      expected: [
        {x: -600, y: -350, w: 390, h: 700},
        {x: -194, y: -350, w: 389, h: 700},
        {x: 211, y: -350, w: 389, h: 700},
      ],
    },
    {
      // 无锁时底行只有一张卡片也要铺满整行。
      name: 'three cards on narrower viewport wrap with full-width bottom row',
      count: 3, width: 800, height: 700,
      expected: [
        {x: -400, y: -350, w: 392, h: 342},
        {x: 8, y: -350, w: 392, h: 342},
        {x: -400, y: 8, w: 800, h: 342},
      ],
    },
    {
      // 2×2 网格的宽高均为奇数，余下的像素不能丢在右侧或底部。
      name: 'four cards fill an odd-sized wide grid',
      count: 4, width: 3201, height: 1801,
      expected: [
        {x: -1600, y: -900, w: 1593, h: 893},
        {x: 9, y: -900, w: 1592, h: 893},
        {x: -1600, y: 9, w: 1593, h: 892},
        {x: 9, y: 9, w: 1592, h: 892},
      ],
    },
    {
      // 5 张卡片采用上 3 下 2 网格，底行两张等宽对齐整行外沿
      name: 'five cards balance 3 on top and 2 across the bottom',
      count: 5, width: 1200, height: 700,
      expected: [
        {x: -600, y: -350, w: 390, h: 342},
        {x: -194, y: -350, w: 389, h: 342},
        {x: 211, y: -350, w: 389, h: 342},
        {x: -600, y: 8, w: 592, h: 342},
        {x: 8, y: 8, w: 592, h: 342},
      ],
    },
    {
      // 4K 下末行两张各宽 1900px，不能沿用首行三列的宽度，也不能在 1440px 处停止拉伸。
      name: 'five cards share the same outer edges on a 4K workspace',
      count: 5, width: 3816, height: 2086,
      expected: [
        {x: -1908, y: -1043, w: 1262, h: 1035},
        {x: -630, y: -1043, w: 1261, h: 1035},
        {x: 647, y: -1043, w: 1261, h: 1035},
        {x: -1908, y: 8, w: 1900, h: 1035},
        {x: 8, y: 8, w: 1900, h: 1035},
      ],
    },
    {
      // 保留最小卡宽和 16px 间距，按实际视口比例将高度扩到 255px。
      name: 'tiny viewport preserves minimum widths and fills the scaled height',
      count: 2, width: 400, height: 180,
      expected: [
        {x: -284, y: -127, w: 276, h: 255},
        {x: 8, y: -127, w: 276, h: 255},
      ],
    },
  ]

  for (const tc of cases) {
    const cards = tile(tc.count, tc.width, tc.height, tc.hops, tc.lockedSizes, tc.active)
    assert.deepEqual(cards, tc.expected, tc.name)
    assertSpacing(cards, tc.hops, tc.cover, tc.name)
    if (tc.cover) {
      const {w, h} = bounds(cards)
      assert.deepEqual([w, h], [tc.width, tc.height], tc.name)
    }
  }
})
