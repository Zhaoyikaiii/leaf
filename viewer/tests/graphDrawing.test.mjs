import assert from 'node:assert/strict'
import test from 'node:test'
import {drawMini, geometry, GraphCache, graphView, hit, initial, layoutLabels, paint, positionGrid, project} from '../src/graphDrawing.ts'
import {graphRenderer} from '../src/graphGL.ts'

const palette = {bg: 'paper', ink: 'ink', wire: 'wire', accent: 'accent', accentOnFocus: true,
  nodes: Array.from({length: 10}, (_, i) => 'color' + i)}

// 记录真正提交的绘制批次，区分路径里的图元数量和 fill / stroke 调用次数。
class Path {
  shapes = []
  roundRect(...rect) { this.shapes.push(rect) }
}

function canvas() {
  let path
  const ctx = {
    draws: [], measures: [], images: [], alphas: [], destinations: [], cards: [], clears: 0,
    setTransform() {}, translate() {}, clearRect() { this.clears++ },
    beginPath() { path = new Path() },
    moveTo(x, y) { path.shapes.push(['move', x, y]) },
    lineTo(x, y) { path.shapes.push(['line', x, y]) },
    arc(x, y, r) { path.shapes.push([x, y, r]) },
    roundRect(...rect) { path.roundRect(...rect) },
    fill(p = path) { this.draws.push({color: this.fillStyle, alpha: this.globalAlpha, shapes: p.shapes}) },
    stroke(p = path) { this.draws.push({color: this.strokeStyle, alpha: this.globalAlpha, shapes: p.shapes, width: this.lineWidth}) },
    fillRect(...rect) { this.cards.push(rect) }, strokeRect() {},
    drawImage(image, ...dest) { this.alphas.push(this.globalAlpha); this.images.push(image); this.destinations.push(dest) },
    measureText(text) { this.measures.push([this.font, text]); return {width: text.length * 10} },
    fills: [], strokes: [],
    fillText(text) { this.fills.push(text) }, strokeText(text) { this.strokes.push(text) },
  }
  ctx.canvas = {ctx, getContext: () => ctx}
  return ctx.canvas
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
    paint(el, g, p, {x: 10, y: -10, zoom: 2}, focus, false, palette)
    const wire = el.ctx.draws.find(d => d.color === (focus < 0 ? 'wire' : 'accent'))
    assert.equal(wire.shapes.filter(s => s[0] === 'line').length, lines, name)
    if (lines) assert.deepEqual(wire.shapes.slice(0, 2), [['move', ax, ay], ['line', bx, by]], name)
  }
})

test('CSS 网格在负平移、非整数缩放和倍频切换时仍对齐相机', () => {
  for (const [zoom, x, y, gap] of [[1, 0, 0, 24], [0.75, -120, -60, 36], [2.6875, 5, 7, 32.25], [0.03125, 222, -111, 24], [2, 0.25, -1.5, 24]]) {
    let writes = 0
    const dots = {style: new Proxy({}, {set(obj, key, value) {
      if (key === 'backgroundSize') writes++
      return Reflect.set(obj, key, value)
    }})}
    const previous = positionGrid(dots, {zoom, x: 0, y: 0})
    positionGrid(dots, {zoom, x, y}, previous)
    assert.equal(writes, 1)
    assert.equal(dots.style.backgroundSize, `${gap}px ${gap}px`)
    // CSS 从视口中心平铺，只需要移动不足一个周期。
    assert.equal(dots.style.transform, `translate3d(${x % gap}px,${y % gap}px,0)`)
    const el = canvas()
    paint(el, graph(2, [[0, 1]]), projection(2), {zoom, x, y}, -1, false, palette)
    assert.equal(el.ctx.draws[0].color, 'wire')
  }
})

test('禁用 WebGL2 或挂载时上下文已丢失，二维绘制仍复用底图并在卸载时释放', () => {
  for (const [name, context] of [['禁用', null], ['已丢失', {isContextLost: () => true}]]) {
    const surface = new EventTarget(), el = canvas(), evs = new AbortController(), p = projection(2)
    let attempts = 0
    surface.getContext = () => { attempts++; return context }
    const renderer = graphRenderer(surface, el, graph(2, [[0, 1]]), () => {}, evs.signal)
    for (const x of [0, 10]) renderer.draw(p, {x, y: 0, zoom: 1}, palette, {showGraph: true, focus: -1, labels: false, gridOpacity: 0})
    assert.equal(attempts, 1, name)
    const [base, copy] = el.ctx.images
    assert.equal(copy, base, name)
    assert.equal(base.ctx.clears, 1, name)
    assert.equal(base.ctx.draws[0].color, palette.wire, name)
    evs.abort(); renderer.dispose()
    assert.equal(base.width, 0, name)
  }
})

test('图谱底图平移只拷贝一次，缩放仅在超过阈值或停止时重绘', () => {
  const el = canvas(), cache = new GraphCache(), g = graph(2, [[0, 1]]), p = projection(2)
  p.x.set([-40, 40])
  paint(el, g, p, initial(), -1, false, palette, cache)
  const base = el.ctx.images[0]
  for (const [name, zoom, moving, rasterZoom] of [
    ['平移', 1, false, 1], ['缩放上限', 1.4, true, 1], ['缩放下限', 0.7, true, 1],
    ['快速放大', 1.5, true, 1.5], ['反向缩小', 1, true, 1], ['短暂放大', 1.25, true, 1],
    ['停稳', 1.25, false, 1.25], ['停稳后平移', 1.25, false, 1.25],
  ]) {
    const x = el.ctx.images.length, y = -x, clears = base.ctx.clears, width = base.width
    paint(el, g, p, {x, y, zoom}, -1, false, palette, cache, moving)
    assert.equal(el.ctx.images.length, x + 1, name)
    assert.equal(el.ctx.images.at(-1), base, name)
    assert.equal(el.ctx.alphas.at(-1), 1, name)
    assert.equal(el.ctx.imageSmoothingEnabled, zoom === rasterZoom, name)
    assert.equal(el.ctx.draws.length, 0, name)
    // 两点相距 80，底图四周各留 29 CSS 像素，Retina 尺寸翻倍。
    const w = 80 * rasterZoom + 58, s = zoom / rasterZoom
    assert.equal(base.width, w * 2, name)
    assert.equal(base.ctx.clears - clears, Number(width !== w * 2), name)
    assert.deepEqual(el.ctx.destinations.at(-1), [100 + x - w / 2 * s, 50 + y - 29 * s, w * s, 58 * s], name)
  }
})

test('悬停和选中复用同一张淡色底图，只遍历焦点的有向边、邻居和标签', () => {
  const el = canvas(), cache = new GraphCache(), g = graph(2500, [[0, 1], [1, 0], [2, 0], [1, 1], [2, 3]]), p = projection(2500)
  p.width = 1000; p.height = 600
  p.x.set([0, -200, 200, 400]); p.r.fill(4)
  paint(el, g, p, initial(), -1, false, palette, cache)
  const normal = el.ctx.images[0], dim = cache.get(g, p, palette, 2, 1, false).dim
  assert.equal(normal.ctx.draws[0].alpha, 0.72)
  assert.equal(dim.ctx.images[0], normal)
  assert.equal(dim.ctx.alphas[0] * 0.72, 0.2)
  assert.ok(dim.ctx.draws.some(d => d.alpha === 0.19))
  // 底图准备好后，任何遍历全图的操作都会越过这些访问次数。
  let reads = 0
  g.ends = new Proxy(g.ends, {get(target, key) { reads++; return target[key] }})
  g.byDegree = new Proxy(g.byDegree, {get() { assert.fail('不应扫描全图标签') }})
  for (const [focus, edges, arrows, labels] of [
    [0, 3, 3, [0, 1, 2]], [1, 3, 2, [1, 0]], [2, 2, 2, [2, 0, 3]], [4, 0, 0, [4]], [-1, 0, 0, []],
  ]) {
    reads = 0; el.ctx.draws.length = 0
    paint(el, g, p, initial(), focus, focus >= 0, palette, cache)
    assert.equal(reads, edges * 2)
    assert.equal(el.ctx.images.at(-1), focus < 0 ? normal : dim)
    assert.equal(normal.ctx.clears, 1)
    assert.equal(dim.ctx.clears, 1)
    const lines = el.ctx.draws.filter(d => d.alpha === 0.82).flatMap(d => d.shapes.filter(s => s[0] === 'line'))
    assert.equal(lines.length, edges + 2 * arrows)
    if (focus === 0) assert.deepEqual([lines[1], lines[4]], [['line', 306, 300], ['line', 494, 300]])
    assert.deepEqual(p.labels.map(box => box.id), labels)
    const neighbors = el.ctx.draws.filter(d => d.color.startsWith('color') && d.shapes[0].length === 5)
    assert.equal(neighbors.flatMap(d => d.shapes).length, Math.max(0, labels.length - 1))
    assert.equal(el.ctx.draws.some(d => d.width === 1.6), focus >= 0)
  }
})

test('图谱、投影、位置版本、配色或像素比改变时替换底图', () => {
  const cache = new GraphCache()
  let g = graph(2), p = projection(2), colors = palette, ratio = 2
  let before = cache.get(g, p, colors, ratio, 1, false)
  for (const [name, update] of [
    ['替换图谱', () => { g = graph(2, [[0, 1]]) }],
    ['重新投影', () => { p = projection(2) }],
    ['拖动节点', () => { p.x[0] = -500; p.revision++ }],
    ['切换配色', () => { colors = {...colors, wire: 'other'} }],
    ['换屏', () => { ratio = 1 }],
    ['隐藏后重新打开', () => cache.clear()],
  ]) {
    update()
    const next = cache.get(g, p, colors, ratio, 1, true)
    assert.notEqual(next, before, name)
    for (const layer of [next.normal, next.dim]) assert.equal(layer.width, (58 - p.x[0]) * ratio, name)
    assert.equal(next.normal.ctx.draws.findLast(d => d.alpha === 0.72).color, colors.wire, name)
    assert.equal(next.dim.ctx.images.at(-1), next.normal, name)
    before = next
  }
  cache.clear()
  assert.equal(before.normal.width + before.dim.width, 0)
})

test('超出单边或总像素预算时直接剔除视口外节点，缩回后可重新缓存', () => {
  const cache = new GraphCache(), g = graph(2, [[0, 1]]), p = projection(2)
  for (const [name, x, y, zoom, cached] of [
    ['恰好 4096', 1990, 0, 1, true], ['超宽', 1991, 0, 1, false], ['超高', 0, 1991, 1, false],
    ['两边均合规但总面积过大', 1700, 1700, 1, false], ['深度放大', 200, 0, 12, false], ['缩回', 200, 0, 1, true],
  ]) {
    const el = canvas()
    p.x[1] = x; p.y[1] = y; p.revision++
    paint(el, g, p, {x: 0, y: 0, zoom}, -1, false, palette, cache)
    assert.equal(el.ctx.images.length, Number(cached), name)
    const fills = el.ctx.draws.filter(d => d.color.startsWith('color'))
    assert.equal(fills.filter(d => d.alpha === 1).length, cached ? 0 : 1, name)
  }
})

test('大图按颜色合并节点、光晕和描边，半径保持不变', () => {
  const n = 2500, g = graph(n, Array.from({length: n}, (_, i) => [i, (i + 1) % n]))
  for (const [radius, halo, outline] of [[3, false, false], [5, false, true], [8, true, true]]) {
    const el = canvas(), p = projection(n)
    p.r.fill(radius)
    p.x[0] = 200 // 这个点在视口外，不应进入任何一个批次。
    paint(el, g, p, initial(), -1, false, palette)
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
    paint(el, g, p, initial(), focus, false, palette)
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
      paint(el, g, p, {zoom: 1, x, y: 0}, -1, true, palette)
      assert.equal(p.labels[0].x, 100 + x)
      assert.equal(hit(p, {zoom: 1, x, y: 0}, {x: 100 + x, y: p.labels[0].y}, 0), 0)
    }
    assert.equal(el.ctx.measures.length, 1)
    assert.ok(el.ctx.measures[0][0].includes(size + 'px'))
    el.ctx.measures.length = 0
  }
})

test('底部标签沿整行避开工具栏和向右延伸的 Dock', () => {
  const g = graph(1), p = projection(1)
  p.width = 1600; p.height = 800
  // 半径 6px 的节点与标签中心相距 18px，标签中心最下方可到 800 - 64 = 736。
  for (const [name, x, y, expected] of [
    ['左侧仍能向下排', 120, 718, 736],
    ['中部翻到节点上方', 800, 719, 701],
    ['长 Dock 右端也翻到上方', 1300, 750, 732],
    ['两侧都放不下时不生成命中框', 1300, 755, undefined],
  ]) {
    const view = graphView(p, {zoom: 1, x: x - 800, y: y - 400})
    const boxes = layoutLabels(g, p, view, -1, true, () => 30)
    assert.equal(boxes[0]?.y, expected, name)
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
    paint(el, g, p, {zoom, x: 0, y: 0}, -1, true, palette)
    assert.equal(p.labels.length, count)
    assert.equal(el.ctx.measures.at(-1)[1], text)
  }
  assert.equal(el.ctx.measures.length, 2)
})

test('缩略图平移缩放只拷贝底图，图谱、卡片几何和显示参数变化才重画', () => {
  const el = canvas(), box = {width: 148, height: 96}
  let g = graph(3), p = projection(3), colors = palette, show = true
  let cards = [{x: 50, y: -20, w: 100, h: 80}]
  const draw = cam => drawMini(el, g, p, cam, cards, colors, show, box)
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
    ['缩略图尺寸改变', () => { box.width = 110 }, true],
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
    assert.equal(el.ctx.alphas.at(-1), 1, name)
    // 每帧仅填充和描边一次，缩放时视口框必须跟着变。
    assert.equal(el.ctx.draws.length, (copies + 1) * 2, name)
    assert.notDeepEqual(el.ctx.draws.at(-1).shapes, el.ctx.draws.at(-3).shapes, name)
  }
  assert.equal(el.width, box.width * 2)
  assert.equal(el.ctx.images[0].width, el.width)
  globalThis.window.devicePixelRatio = 2
})

test('布局按预算、焦点和避让关系生成命中框，关闭标签时清空旧框', () => {
  const g = graph(2500, [[0, 1]]), p = projection(g.count), el = canvas()
  p.width = 1600; p.height = 1200
  for (let i = 0; i < g.count; i++) {
    p.x[i] = (i % 10 - 5) * 6
    p.y[i] = (Math.floor(i / 10) - 7) * 3
  }
  const cam = {x: 0, y: 0, zoom: 24}
  for (const [name, labels, focus, count] of [
    ['大图预算', true, -1, 140], ['仅焦点', false, 0, 1], ['焦点及邻居', true, 0, 2],
    ['关闭', false, -1, 0], ['平移无文字', false, -1, 0],
  ]) {
    const boxes = layoutLabels(g, p, graphView(p, cam), focus, labels, text => el.ctx.measureText(text).width)
    assert.equal(boxes, p.labels, name)
    assert.equal(boxes.length, count, name)
    assert.equal(el.ctx.clears, 0, name)
    assert.deepEqual(boxes.filter(box => box.main).map(box => box.id), focus < 0 ? [] : [focus], name)
    for (const box of p.labels) assert.equal(hit(p, cam, box, 0), box.id, name)
  }
})

test('仅小图的普通标签需要文字描边，有底色的圆角标签只填字一次', () => {
  for (const [count, focus, strokes] of [[24, -1, ['笔记0', '笔记1']], [24, 0, ['笔记1']], [25, -1, []], [25, 0, []]]) {
    const el = canvas(), g = graph(count, [[0, 1]]), p = projection(count)
    p.width = 800; p.height = 500
    p.x.fill(900); p.x.set([-120, 120])
    paint(el, g, p, initial(), focus, true, palette)
    assert.deepEqual(el.ctx.fills, ['笔记0', '笔记1'])
    assert.deepEqual(el.ctx.strokes, strokes)
    assert.equal(el.ctx.draws.filter(d => d.color === palette.bg && !d.width).length, 2 - strokes.length)
  }
})

test('缩略图按颜色和连通性批量填充，连续变形只重投影小底图和手动节点', () => {
  const n = 2500, g = graph(n, Array.from({length: 1000}, (_, i) => [2 * i, 2 * i + 1]))
  const box = {width: 148, height: 96}, el = canvas(), moved = new Set()
  const layout = {xy: new Float32Array(n * 2), degree: new Uint32Array(n), bounds: [0, 0, 1200, 800]}
  const draw = (p, live) => drawMini(el, g, p, initial(), [], palette, true, box, live ? moved : undefined)
  draw(project(layout, 1440, 900), false)
  const base = el.ctx.images[0].ctx
  assert.equal(base.draws.length, 20)
  for (const [alpha, perColor] of [[0.72, 200], [0.32, 50]]) {
    const dots = base.draws.filter(d => d.alpha === alpha)
    assert.equal(new Set(dots.map(d => d.color)).size, 10)
    assert.ok(dots.every(d => d.shapes.length === perColor))
  }
  for (const [name, w, manual, live, rebuild] of [
    ['首次调整窗口', 1439, false, true, false], ['连续调整', 1300, false, true, false],
    ['松手恢复精确圆形', 1300, false, false, true], ['首次移动节点', 1300, true, true, true],
    ['继续移动', 1300, true, true, false], ['移动后调整窗口', 1299, true, true, false],
    ['节点归入底图', 1299, true, false, true],
  ]) {
    const p = project(layout, w, 900), clears = base.clears
    if (manual) { moved.add(0); p.x[0] = w / 4; p.revision++ }
    el.ctx.draws.length = 0
    draw(p, live)
    assert.equal(base.clears - clears, Number(rebuild), name)
    assert.equal(el.ctx.draws.length, manual && live ? 3 : 2, name)
    if (manual && live) {
      const [left, , , , radius] = el.ctx.draws[0].shapes[0]
      assert.equal(left + radius, p.x[0] * Math.min(136 / w, 84 / 900), name)
    }
  }
})
