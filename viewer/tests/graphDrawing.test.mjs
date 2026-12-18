import assert from 'node:assert/strict'
import test from 'node:test'
import {drawMini, geometry, hit, initial, paint, project} from '../src/graphDrawing.ts'

const palette = {bg: 'paper', ink: 'ink', grid: 'grid', wire: 'wire', accent: 'accent', accentOnFocus: true,
  nodes: Array.from({length: 10}, (_, i) => 'color' + i)}

// 记录真正提交的绘制批次，区分路径里的图元数量和 fill / stroke 调用次数。
class Path {
  shapes = []
  roundRect(...rect) { this.shapes.push(rect) }
}

function canvas(clientWidth = 200, clientHeight = 100) {
  let path, dash = []
  const ctx = {
    draws: [], measures: [], images: [], cards: [], clears: 0,
    setTransform() {}, translate() {}, clearRect() { this.clears++ },
    setLineDash(values) { dash = values },
    beginPath() { path = new Path() },
    moveTo(x, y) { path.shapes.push(['move', x, y]) },
    lineTo(x, y) { path.shapes.push(['line', x, y]) },
    arc(x, y, r) { path.shapes.push([x, y, r]) },
    roundRect(...rect) { path.roundRect(...rect) },
    fill(p = path) { this.draws.push({color: this.fillStyle, alpha: this.globalAlpha, shapes: p.shapes}) },
    stroke(p = path) { this.draws.push({color: this.strokeStyle, alpha: this.globalAlpha, shapes: p.shapes, width: this.lineWidth, dash}) },
    fillRect(...rect) { this.cards.push(rect) }, strokeRect() {},
    drawImage(image) { assert.equal(this.globalAlpha, 1); this.images.push(image) },
    measureText(text) { this.measures.push([this.font, text]); return {width: text.length * 10} },
    fillText() {}, strokeText() {},
  }
  return {clientWidth, clientHeight, ctx, getContext: () => ctx}
}

globalThis.Path2D = Path
globalThis.window = {devicePixelRatio: 2}
globalThis.document = {createElement: () => canvas()}

function graph(count, pairs = []) {
  const nodes = Array.from({length: count}, (_, i) => ({path: 'dir' + i % 10 + '/' + i, title: '笔记' + i}))
  return geometry(nodes, pairs.map(([a, b]) => ({source: nodes[a].path, target: nodes[b].path})))
}

function projection(count) {
  return project({bounds: [0, 0, 0, 0], degree: new Uint32Array(count), xy: new Float32Array(2 * count)}, 200, 100)
}

test('只剔除整条落在视口外的边，保留穿过画面和贴着缓冲区的边', () => {
  const g = graph(2, [[0, 1]])
  // 画面为 200 × 100，四周各保留 28px。输入是屏幕坐标，反算到放大两倍后的世界坐标。
  for (const [name, ax, ay, bx, by, focus, lines] of [
    ['左侧', -70, 20, -29, 80, -1, 0], ['右侧', 229, 80, 290, 20, -1, 0],
    ['上方', 10, -29, 30, -60, -1, 0], ['下方焦点边', 10, 200, 160, 129, 0, 0],
    ['恰好压线', -50, 30, -28, 70, -1, 1], ['两端都在外面', -100, 50, 300, 50, -1, 1],
    ['焦点边保留两条箭头线', 20, 50, 180, 50, 0, 3],
  ]) {
    const el = canvas(), p = projection(2)
    p.x.set([(ax - 110) / 2, (bx - 110) / 2])
    p.y.set([(ay - 40) / 2, (by - 40) / 2])
    paint(el, g, p, {x: 10, y: -10, zoom: 2}, focus, false, palette, false)
    const wire = el.ctx.draws.find(d => d.color === (focus < 0 ? 'wire' : 'accent'))
    assert.equal(wire.shapes.filter(s => s[0] === 'line').length, lines, name)
    if (lines) assert.deepEqual(wire.shapes.slice(0, 2), [['move', ax, ay], ['line', bx, by]], name)
  }
})

test('网格用一次虚线描边，负平移和非整数缩放下仍对齐相机，连线恢复实线', () => {
  for (const [zoom, x, y, gap] of [[1, 0, 0, 24], [0.75, -120, -60, 36], [2.6875, 5, 7, 32.25]]) {
    const el = canvas()
    paint(el, graph(2, [[0, 1]]), projection(2), {zoom, x, y}, -1, false, palette)
    const [grid, wire] = el.ctx.draws
    assert.equal(grid.color, 'grid')
    assert.equal(grid.width, 1.5)
    assert.ok(Math.abs(grid.dash[1] + 1.5 - gap) < 1e-8)
    const [, left, top] = grid.shapes[0]
    assert.ok(Math.abs((100 + x - left - 0.75) / gap - Math.floor((100 + x) / gap)) < 1e-8)
    assert.ok(Math.abs((50 + y - top) / gap - Math.floor((50 + y) / gap)) < 1e-8)
    assert.deepEqual(wire.dash, [])
  }
})

test('大图按颜色合并节点、光晕和描边，半径保持不变', () => {
  const n = 2500, g = graph(n, Array.from({length: n}, (_, i) => [i, (i + 1) % n]))
  for (const [radius, halo, outline] of [[3, false, false], [5, false, true], [8, true, true]]) {
    const el = canvas(), p = projection(n)
    p.r.fill(radius)
    p.x[0] = 200 // 这个点在视口外，不应进入任何一个批次。
    paint(el, g, p, initial(), -1, false, palette, false)
    const draws = el.ctx.draws.slice(1) // 去掉连线
    assert.equal(draws.length, 10 + (halo ? 10 : 0) + (outline ? 1 : 0))
    const dots = draws.filter(d => d.alpha === 1 && !d.width)
    assert.equal(dots.flatMap(d => d.shapes).length, n - 1)
    assert.deepEqual(dots[0].shapes[0], [100 - radius, 50 - radius, 2 * radius, 2 * radius, radius])
    if (halo) assert.equal(draws[0].shapes[0][4], radius + 3)
    if (outline) assert.equal(draws.at(-1).width, Math.min(1.45, radius * 0.19))
  }
})

test('相同颜色的背景点和邻居分层，焦点圆环覆盖在最上面', () => {
  const g = graph(25, [[0, 10]]), p = projection(25)
  p.r.fill(2)
  // 只显示同色的 0、10、20，分别是焦点、邻居和孤立点。
  p.x.fill(300); p.x[0] = 0; p.x[10] = 20; p.x[20] = 40
  const color = palette.nodes[g.colors[0]]
  for (const [focus, expected] of [
    [-1, [[color, 0.42, 1], [color, 1, 2]]],
    [0, [[color, 0.19, 1], [color, 1, 1], ['accent', 0.22, 1], [color, 1, 1], ['accent', 1, 1]]],
  ]) {
    const el = canvas()
    paint(el, g, p, initial(), focus, false, palette, false)
    const layers = el.ctx.draws.filter(d => (d.color === color || d.color === 'accent') && d.shapes[0]?.[0] !== 'move')
    assert.deepEqual(layers.map(d => [d.color, d.alpha, d.shapes.length]), expected)
    if (focus >= 0) assert.equal(layers.at(-1).width, 1.6)
  }
})

test('缓存的是当前字体下的文本宽度，标签命中区域仍随平移更新', () => {
  const el = canvas()
  for (const [n, size] of [[1, 13], [30, 12]]) {
    const g = graph(n), p = projection(n)
    p.height = 400 // 给标签留出底部工具栏避让区域。
    p.x.fill(300); p.x[0] = 0
    for (const x of [-20, 20]) {
      paint(el, g, p, {zoom: 1, x, y: 0}, -1, true, palette, false)
      assert.equal(p.labels[0].x, 100 + x)
      assert.equal(hit(p, {zoom: 1, x, y: 0}, {x: 100 + x, y: p.labels[0].y}, 0), 0)
    }
    assert.equal(el.ctx.measures.length, 1)
    assert.ok(el.ctx.measures[0][0].includes(size + 'px'))
    el.ctx.measures.length = 0
  }
})

test('同名标签共享测量结果，缩放后按实际显示的文字和间距排布', () => {
  const g = graph(30), p = projection(30), el = canvas()
  const title = '12345678901234🌲同名笔记'
  g.nodes[0].title = g.nodes[1].title = title
  p.width = p.height = 1000
  p.x.fill(600); p.x[0] = p.x[1] = 0
  // 大图的标签间距是短边的 13.3% 除以缩放倍数的平方根，矩形本身也不能相交。
  for (const [zoom, distance, count, text] of [
    [1, 132, 1, '12345678901234…'], [1, 133, 2, '12345678901234…'],
    [4, 67, 2, title], [4, 66, 1, title],
  ]) {
    p.y[1] = distance / zoom
    paint(el, g, p, {zoom, x: 0, y: 0}, -1, true, palette, false)
    assert.equal(p.labels.length, count)
    assert.equal(el.ctx.measures.at(-1)[1], text)
  }
  assert.equal(el.ctx.measures.length, 2)
})

test('缩略图平移缩放只拷贝底图，图谱、卡片几何和显示参数变化才重画', () => {
  const el = canvas(148, 96)
  let g = graph(3), p = projection(3), colors = palette, show = true
  let cards = [{x: 50, y: -20, w: 100, h: 80}]
  const draw = cam => drawMini(el, g, p, cam, cards, colors, show)
  draw(initial())
  const base = el.ctx.images[0].ctx
  assert.equal(base.draws.length, 3)
  assert.equal(base.cards.length, 1)

  // 沿用同一张底图逐项改变输入。模拟真实拖动时坐标数组原地修改的情况。
  for (const [name, update, redraw] of [
    ['只移动相机', () => {}, false],
    ['卡片属性变化但位置、尺寸相同', () => { cards = [{...cards[0], pinned: true}] }, false],
    ['移动卡片', () => { cards[0].x += 5 }, true],
    ['调整尺寸', () => { cards[0].h += 5 }, true],
    ['替换图谱', () => { g = graph(3) }, true],
    ['重新投影', () => { p = projection(3) }, true],
    ['拖动节点', () => { p.x[0] += 5; p.revision++ }, true],
    ['切换配色', () => { colors = {...colors, accent: 'other'} }, true],
    ['隐藏图谱，仍保留卡片', () => { show = false }, true],
    ['关闭卡片', () => { cards = [] }, true],
    ['恢复图谱', () => { show = true }, true],
    ['缩略图尺寸改变', () => { el.clientWidth = 110 }, true],
    ['切到普通屏', () => { globalThis.window.devicePixelRatio = 1 }, true],
    ['切回 Retina', () => { globalThis.window.devicePixelRatio = 2 }, true],
    ['高倍缩放仍限制在两倍像素', () => { globalThis.window.devicePixelRatio = 3 }, false],
  ]) {
    const clears = base.clears, dots = base.draws.length, rects = base.cards.length, copies = el.ctx.images.length
    update()
    draw({x: copies, y: 0, zoom: 2})
    assert.equal(base.clears - clears, Number(redraw), name)
    assert.equal(base.draws.length - dots, redraw && show ? g.count : 0, name)
    assert.equal(base.cards.length - rects, redraw ? cards.length : 0, name)
    assert.equal(el.ctx.images.length, copies + 1, name)
    // 每帧仅填充和描边一次，缩放时视口框必须跟着变。
    assert.equal(el.ctx.draws.length, (copies + 1) * 2, name)
    assert.notDeepEqual(el.ctx.draws.at(-1).shapes, el.ctx.draws.at(-3).shapes, name)
  }
  assert.equal(el.width, el.clientWidth * 2)
  assert.equal(el.ctx.images[0].width, el.width)
  globalThis.window.devicePixelRatio = 2
})
