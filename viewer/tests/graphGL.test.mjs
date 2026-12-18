import assert from 'node:assert/strict'
import test from 'node:test'
import {geometry, initial, project} from '../src/graphDrawing.ts'
import {graphBuffers, graphRenderer, packColors, packGraph} from '../src/graphGL.ts'

function fixture(count) {
  const nodes = Array.from({length: count}, (_, i) => ({path: 'dir' + i + '/a.md'}))
  // 包含平行边、反向边、自环和孤点，节点 1 的度数最高。
  const pairs = [[0, 1], [1, 0], [1, 1], [1, 2], [0, 1], [2, 3]]
  const g = geometry(nodes, pairs.map(([a, b]) => ({source: nodes[a].path, target: nodes[b].path})))
  const p = project({bounds: [0, 0, 1, 1], degree: new Uint32Array(count), xy: new Float32Array(count * 2)}, 800, 600)
  for (let i = 0; i < count; i++) { p.x[i] = i; p.y[i] = 30 - i; p.r[i] = i + 1 }
  return {g, p, pairs}
}

test('实例按绘制顺序紧密排列，自环、重边和邻居都只画一次', () => {
  for (const count of [23, 24]) {
    const {g, p, pairs} = fixture(count), buffers = graphBuffers(g)
    const reversed = [...g.byDegree].reverse()
    assert.equal(buffers.data.byteLength, (count + pairs.length) * 24)
    for (const [name, focus, front] of [
      ['普通', -1, []], ['自环焦点', 1, [0, 2, 1]], ['无自环', 2, [3, 1, 2]], ['孤点', 4, [4]], ['移出', -1, []],
    ]) {
      const {backgroundEdges, background, incident, total} = packGraph(buffers, g, p, focus)
      const slice = (start, end) => Array.from({length: end - start}, (_, k) => [...buffers.data.slice((start + k) * 6, (start + k + 1) * 6)])
      const edge = ([a, b]) => [a, 30 - a, b, 30 - b, a + 1, b + 1]
      const node = i => [i, 30 - i, i + 1, g.colors[i], Number(i >= 4 && count >= 24), Number(i === focus)]
      assert.deepEqual(slice(0, backgroundEdges), pairs.filter(pair => !pair.includes(focus)).map(edge), name)
      assert.deepEqual(slice(backgroundEdges, background), reversed.filter(i => !front.includes(i)).map(node), name)
      assert.deepEqual(slice(background, incident), pairs.filter(pair => pair.includes(focus)).map(edge), name)
      assert.deepEqual(slice(incident, total), front.map(node), name)
    }
  }
})

const palette = {nodes: Array.from({length: 10}, (_, i) => [10, 20, i, 255]), bg: [240, 241, 242, 255], wire: [50, 60, 70, 97], grid: [32, 33, 38, 31], accent: [150, 80, 20, 255], accentOnFocus: false}
const options = {showGraph: true, gridOpacity: 1, focus: -1, labels: false, dragging: false, moving: false, resizing: false}

// 用已解析的 RGBA 字节模拟浏览器，检查槽位、半透明连线和归一化，避免依赖 Node 的颜色解析器。
globalThis.window = {devicePixelRatio: 2}
const fills = [], strokes = []
globalThis.document = {createElement() {
  const bytes = []
  const ctx = {
    fillRect(x) { bytes.splice(x * 4, 4, ...this.fillStyle) },
    getImageData: () => ({data: Uint8ClampedArray.from(bytes)}),
    measureText: text => ({width: text.length * 10}),
    setTransform() {}, clearRect() {}, beginPath() {}, roundRect() {}, fill() {},
    fillText(text) { fills.push(text) }, strokeText(text) { strokes.push(text) },
  }
  return {getContext: () => ctx, style: {}, setAttribute() {}, remove() { this.removed = true }}
}}

test('主题颜色表保留原始透明度，预乘交给着色器', () => {
  const values = packColors(palette)
  for (const [slot, color] of [[0, palette.nodes[0]], [9, palette.nodes[9]], [10, palette.bg], [11, palette.wire], [12, palette.accent], [13, palette.grid]]) {
    assert.deepEqual(values.slice(slot * 4, slot * 4 + 4), Float32Array.from(color, v => v / 255))
  }
})

function surfaceForTest() {
  const surface = new EventTarget(), calls = [], uniforms = new Map()
  surface.style = {}
  surface.before = el => { surface.grid = el }
  for (const name of ['width', 'height']) {
    let value = 0
    Object.defineProperty(surface, name, {get: () => value, set(v) { calls.push([name, v]); value = v }})
  }
  const gl = new Proxy({
    TRIANGLES: 4, isContextLost: () => false, getProgramParameter: () => true, getUniformLocation: (_, key) => key,
    uniform1i: (name, value) => uniforms.set(name, value),
    drawArraysInstanced: (...args) => calls.push(['draw', ...args]),
  }, {get: (target, name) => target[name] ?? ((...args) => { calls.push([name, ...args]) })})
  surface.getContext = (name, options) => {
    assert.equal(name, 'webgl2')
    assert.equal(options.alpha && options.premultipliedAlpha && !options.antialias, true)
    return gl
  }
  return {surface, calls, uniforms}
}

test('GPU 平移缩放不上传顶点，换主题仅上传色表，丢失上下文时临时切回二维画布', () => {
  const {g, p} = fixture(24), {surface, calls, uniforms} = surfaceForTest()
  // 节点放在可见区域外，焦点的文字层不需要真实字体。
  p.x.fill(10000)
  let redraws = 0, clears = 0
  const ctx = {setTransform() {}, clearRect() { clears++ }, beginPath() {}, stroke() {}}
  const overlay = {width: 0, getContext: () => ctx}
  const evs = new AbortController(), renderer = graphRenderer(surface, overlay, g, () => redraws++, evs.signal)
  const normal = [6, 24], focused = [1, 21, 5, 3]
  const silver = {...palette, accentOnFocus: true}
  for (const [name, zoom, focus, colors, update, uploads, tables, batches] of [
    ['首次绘制', 1, -1, palette, () => {}, 1, 1, normal],
    ['缩小', 0.18, -1, palette, () => {}, 0, 0, normal],
    ['放大越过旧底图上限', 24, -1, palette, () => {}, 0, 0, normal],
    ['悬停', 2, 1, palette, () => {}, 1, 0, focused],
    ['换配色', 2, 1, silver, () => {}, 0, 1, focused],
    ['拖动', 2, 1, silver, () => { p.x[1]++; p.revision++ }, 1, 0, focused],
    ['移出', 1, -1, silver, () => {}, 1, 0, normal],
    ['丢失', 1, -1, silver, () => {
      const event = new Event('webglcontextlost', {cancelable: true})
      surface.dispatchEvent(event)
      assert.ok(event.defaultPrevented)
    }, 0, 0, []],
    ['恢复', 1, -1, silver, () => surface.dispatchEvent(new Event('webglcontextrestored')), 1, 1, normal],
  ]) {
    calls.length = 0; clears = 0
    update()
    renderer.draw(p, {zoom, x: 30, y: -120}, colors, {...options, focus, dragging: true})
    assert.equal(calls.filter(([key]) => key === 'bufferSubData').length, uploads, name)
    assert.equal(calls.filter(([key]) => key === 'uniform4fv').length, tables * 2, name)
    assert.deepEqual(calls.filter(([key]) => key === 'draw'), batches.map(n => ['draw', 4, 0, 6, n]), name)
    assert.equal(clears, Number(!batches.length), name)
    assert.equal(overlay.width, batches.length ? 0 : 1600, name)
    if (name === '丢失') assert.equal(surface.grid.style.backgroundSize, '24px 24px')
    if (name === '恢复') assert.ok(surface.grid.removed)
    if (focus >= 0) assert.equal(uniforms.get('highlight'), colors === silver ? 12 : g.colors[1])
    assert.deepEqual([surface.width, surface.height], [1600, 1200], name)
  }
  renderer.draw({...p, width: 1000}, initial(), silver, options)
  assert.equal(surface.width, 2000)
  assert.equal(calls.filter(([key]) => key === 'bufferSubData').length, 2)
  renderer.draw(p, initial(), silver, {...options, showGraph: false, gridOpacity: 0})
  assert.equal(overlay.width + surface.width, 0)
  evs.abort(); renderer.dispose()
  surface.dispatchEvent(new Event('webglcontextrestored'))
  assert.equal(redraws, 2)
  assert.equal(calls.filter(([key]) => key === 'deleteBuffer').length, 3)
  assert.equal(calls.filter(([key]) => key === 'deleteTexture').length, 1)
})

function stage(t, count) {
  const {g, p} = fixture(count), {surface, calls} = surfaceForTest()
  const overlay = {width: 300, getContext: () => assert.fail('GPU 绘制不得访问二维指针层')}
  const evs = new AbortController(), renderer = graphRenderer(surface, overlay, g, () => {}, evs.signal)
  t.after(() => { evs.abort(); renderer.dispose(); globalThis.window.devicePixelRatio = 2 })
  p.x.fill(10000); p.y.fill(0); p.r.fill(5)
  function draw(cam = initial(), overrides = {}, theme = palette) {
    calls.length = fills.length = strokes.length = 0
    renderer.draw(p, cam, theme, {...options, ...overrides})
    assert.equal(overlay.width, 0)
    assert.equal(surface.grid, undefined)
  }
  return {g, p, surface, draw, log: name => calls.filter(c => c[0] === name).map(c => c.slice(1))}
}

test('单个全屏三角形绘制点阵，关闭图谱仍跟随相机，悬停时保持阅读态亮度', t => {
  const {p, draw, log} = stage(t, 25)
  p.x[0] = 0
  for (const [showGraph, opacity, zoom, gap] of [[true, 1, 1, 24], [false, 1, 0.75, 36], [true, 0.42 / 0.76, 3.375, 40.5], [true, 0, 2, 24]]) {
    draw({zoom, x: -80, y: 96}, {showGraph, gridOpacity: opacity, labels: true})
    assert.deepEqual(log('drawArrays'), opacity ? [[4, 0, 3]] : [])
    assert.deepEqual(log('uniform4f'), opacity ? [['view', 400, -300, -80 % gap, 96 % gap]] : [])
    assert.deepEqual(log('uniform3f').filter(([key]) => key === 'grid'), opacity ? [['grid', gap, 2, opacity]] : [])
    assert.equal(p.labels.length, Number(showGraph))
    assert.equal(log('draw').length, showGraph ? 3 : 0)
  }
})

test('图集按文字和焦点去重，平移缩放只提交标签实例，换色或换屏重画', t => {
  const {g, p, draw, log} = stage(t, 24)
  p.x.set([-120, 120])
  g.nodes[0].title = g.nodes[1].title = '相同'
  const silver = {...palette, accentOnFocus: true}
  for (const [name, zoom, focus, theme, dpr, raster, stroke] of [
    ['同名', 1, -1, palette, 2, 1, 1], ['缩放', 1.2, -1, palette, 2, 0, 0],
    ['仅新增焦点', 1, 0, palette, 2, 1, 0], ['焦点移到同名节点', 1, 1, palette, 2, 0, 0],
    ['换主题', 1, 1, silver, 2, 2, 1], ['换屏', 1, 1, silver, 1, 2, 1],
  ]) {
    globalThis.window.devicePixelRatio = dpr
    draw({zoom, x: 5, y: 10}, {focus, labels: true}, theme)
    assert.equal(fills.length, raster, name)
    assert.equal(strokes.length, stroke, name)
    const uploads = log('texSubImage2D').map(args => args.slice(2, 6))
    const width = 34 * dpr + 2
    assert.deepEqual(uploads, raster ? [[name === '仅新增焦点' ? width : 0, 0, width * raster, 24 * dpr]] : [], name)
    assert.deepEqual(log('draw').at(-1), [4, 0, 6, 2], name)
    assert.equal(log('bufferSubData').filter(args => args[4] === 16).length, 1, name)
  }
})

test('图集跨行打包，淘汰时保留整帧，单帧超出容量才扩容', t => {
  const {g, p, draw, log} = stage(t, 180)
  // 每张图块 510 × 48，1024 正好容纳 21 行、每行两张。
  g.nodes.forEach((node, i) => { node.title = String(i).padStart(24, '0') })
  p.width = 4200; p.height = 2400
  for (const [name, start, count, added, size] of [
    ['填满', 0, 42, 42, 1024], ['沿用末尾', 40, 2, 0, 0],
    ['部分复用时溢出', 40, 4, 4, 0], ['命中淘汰后的新表', 40, 4, 0, 0],
    ['整帧扩容', 0, 140, 140, 2048], ['扩容后复用', 0, 140, 0, 0],
  ]) {
    p.x.fill(10000)
    for (let i = 0; i < count; i++) {
      p.x[start + i] = ((i % 14) - 6.5) * 12
      p.y[start + i] = (Math.floor(i / 14) - 4.5) * 8
    }
    p.revision++
    draw({x: 0, y: 0, zoom: 24}, {labels: true})
    assert.equal(p.labels.length, count, name)
    assert.equal(fills.length, added, name)
    assert.deepEqual(log('texImage2D').map(args => args[3]), size ? [size] : [], name)
    const cols = count > 42 ? 4 : 2
    assert.deepEqual(log('texSubImage2D').map(args => args.slice(2, 6)),
      Array.from({length: added / cols}, (_, i) => [0, i * 48, 510 * cols, 48]), name)
    assert.deepEqual(log('draw').map(args => args[3]), [6, 180, count], name)
  }
})

test('窗口拖动按 256 像素扩容，左上角一比一映射，停稳才回收多余空间', t => {
  const {p, surface, draw, log} = stage(t, 25)
  for (const [name, width, height, resizing, w, h, writes] of [
    ['初始', 800, 600, false, 1600, 1200, 2],
    ['向外越界', 801, 601, true, 1792, 1280, 2],
    ['仅高度越界', 820, 641, true, 1792, 1536, 1],
    ['收窄', 810, 620, true, 1792, 1536, 0],
    ['停稳', 810, 620, false, 1620, 1240, 2],
    ['重复绘制', 810, 620, false, 1620, 1240, 0],
  ]) {
    p.width = width; p.height = height
    draw(initial(), {resizing})
    assert.deepEqual([surface.width, surface.height], [w, h], name)
    assert.deepEqual(surface.style, {width: w / 2 + 'px', height: h / 2 + 'px'}, name)
    assert.deepEqual(log('viewport'), [[0, h - height * 2, width * 2, height * 2]], name)
    assert.equal(log('width').length + log('height').length, writes, name)
  }
})

test('2348 个节点和 5000 条边连续平移缩放或拖动窗口，缓存命中时不上传图集、不调整后备尺寸', t => {
  const count = 2348, nodes = Array.from({length: count}, (_, i) => ({path: 'n' + i}))
  const g = geometry(nodes, Array.from({length: 5000}, (_, i) => ({source: nodes[i % count].path, target: nodes[(47 * i + 43) % count].path})))
  const {surface, calls} = surfaceForTest(), overlay = {width: 0}, evs = new AbortController()
  const renderer = graphRenderer(surface, overlay, g, () => {}, evs.signal)
  t.after(() => { evs.abort(); renderer.dispose() })
  // 相机覆盖前 14 × 10 个节点，标签达到预算上限，其余节点在下方。
  const layout = {bounds: [0, 0, 200, 100], degree: g.neighbors.map(n => n.length), xy: new Float32Array(count * 2)}
  for (let i = 0; i < count; i++) {
    layout.xy[2 * i] = 100 + (i % 14 - 6.5) * 0.69
    layout.xy[2 * i + 1] = 50 + (Math.floor(i / 14) - 4.5) * 0.45
  }
  const p = project(layout, 1600, 1000), cam = {x: 0, y: 0, zoom: 20}
  renderer.draw(p, cam, palette, {...options, labels: true})
  assert.ok(calls.some(([key]) => key === 'texSubImage2D'))
  for (const [name, resizing] of [['平移缩放', false], ['在已有尺寸内缩放窗口', true]]) {
    calls.length = 0
    for (let i = 0; i < 60; i++) {
      const delta = 1 + Math.min(i, 59 - i)
      const next = resizing ? project(layout, 1600 - delta, 1000 - delta) : p
      renderer.draw(next, resizing ? cam : {x: i / 6, y: -i / 8, zoom: 20 + i / 100}, palette, {...options, labels: true, resizing})
      assert.equal(next.labels.length, 140, name)
    }
    for (const key of ['width', 'height', 'texSubImage2D', 'texImage2D'])
      assert.equal(calls.filter(c => c[0] === key).length, 0, name + key)
    assert.equal(calls.filter(([key]) => key === 'draw' || key === 'drawArrays').length, 60 * 4, name)
    assert.equal(overlay.width, 0, name)
  }
})

// 可选的原生像素测试需要 Python 3、@napi-rs/canvas 和含 SwiftShader 的 ANGLE 动态库目录。
if (process.env.WUWEI_ANGLE_DIR) test('ANGLE / SwiftShader 编译三组着色器，校验两套明暗配色和左上角视口', async t => {
  const {createRequire} = await import('node:module')
  const {execFileSync} = await import('node:child_process')
  const {readFileSync} = await import('node:fs')
  const {createCanvas} = createRequire(import.meta.url)('@napi-rs/canvas')
  const create = globalThis.document.createElement
  globalThis.document.createElement = () => createCanvas(1, 1)
  t.after(() => { globalThis.document.createElement = create })

  // 记录真实渲染器提交的参数。画布上传时按 WebGL 的预乘规则截取当前脏矩形。
  const calls = [], expected = []
  const gl = new Proxy({
    VERTEX_SHADER: 35633, FRAGMENT_SHADER: 35632, COLOR_BUFFER_BIT: 16384, BLEND: 3042, ONE: 1, ONE_MINUS_SRC_ALPHA: 771,
    STATIC_DRAW: 35044, DYNAMIC_DRAW: 35048, ARRAY_BUFFER: 34962, TRIANGLES: 4, FLOAT: 5126, TEXTURE_2D: 3553,
    TEXTURE_MIN_FILTER: 10241, TEXTURE_MAG_FILTER: 10240, LINEAR: 9729, RGBA: 6408, UNSIGNED_BYTE: 5121,
    isContextLost: () => false, getProgramParameter: () => true, getUniformLocation: (_, key) => key,
    pixelStorei(_, premultiplied) { assert.ok(premultiplied) },
    texSubImage2D(target, level, x, y, w, h, format, type, row) {
      const {data} = row.getContext('2d').getImageData(0, 0, w, h)
      for (let i = 0; i < data.length; i++) if (i % 4 !== 3) data[i] *= data[i | 3] / 255
      calls.push(['texSubImage2D', target, level, x, y, w, h, format, type, Buffer.from(data).toString('base64')])
    },
    bufferSubData(target, offset, data, start = 0, length = data.length) { calls.push(['bufferSubData', target, offset, [...data.slice(start, start + length)]]) },
  }, {get: (target, name) => target[name] ?? ((...args) => {
    if (name.startsWith('create')) {
      const handle = '#' + calls.length
      calls.push([name, handle, ...args])
      return handle
    }
    calls.push([name, ...args.map(a => ArrayBuffer.isView(a) ? [...a] : a)])
  })})
  const {g: {nodes}, p} = fixture(25)
  const g = geometry(nodes, [{source: nodes[0].path, target: nodes[1].path}])
  const surface = Object.assign(new EventTarget(), {style: {}, width: 0, height: 0, getContext: () => gl})
  const overlay = {width: 300}
  const renderer = graphRenderer(surface, overlay, g, () => {}, new AbortController().signal)
  p.width = 300; p.height = 200
  p.x.fill(500); p.x.set([-100, 100]); p.y.fill(-50); p.r.fill(10)
  const css = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8')
  for (const id of ['wuwei', 'silver35']) for (const mode of ['light', 'dark']) {
    const block = css.split('[data-palette=' + id + ']{')[1].split('}')[0]
    const theme = Object.fromEntries([...block.matchAll(/--([\w-]+):light-dark\((#\w+),(#\w+)\)/g)].map(m => [m[1], m[mode === 'light' ? 2 : 3]]))
    const nodes = palette.nodes.map((_, i) => theme['node-' + i] ?? css.split('@property --node-' + i + '{')[1].split('initial-value:')[1].split('}')[0])
    const silver = id === 'silver35'
    const colors = {nodes, wire: theme.text + (silver ? '61' : '54'), grid: theme.ink + (silver ? '17' : '1f'),
      bg: theme.graph, ink: theme.text, accent: theme.accent, accentOnFocus: silver}
    for (const showGraph of [true, false]) {
      renderer.draw(p, initial(), colors, {...options, showGraph, focus: 0, resizing: true})
      assert.equal(overlay.width, 0)
      const sample = (x, y, rgba) => {
        calls.push(['sample', x, y])
        expected.push([id, mode, showGraph, x, y, rgba])
      }
      const solid = hex => [...Buffer.from(hex.slice(1), 'hex'), 255]
      sample(100, 100, showGraph ? solid(nodes[g.colors[0]]) : [0, 0, 0, 0])
      sample(300, 100, showGraph ? 209 : 0)
      sample(100, 75, showGraph ? solid(silver ? theme.accent : nodes[g.colors[0]]) : [0, 0, 0, 0])
      if (showGraph) sample(Math.round(2 * (50 - p.labels[0].pad + 4)), 144, solid(theme.graph))
      sample(300, 200, silver ? 23 : 31)
      sample(348, 200, silver ? 23 : 31)
      sample(352, 200, 0)
    }
  }
  const input = JSON.stringify([surface.width, surface.height, calls])
  const [backend, pixels] = JSON.parse(execFileSync('python3', [import.meta.dirname + '/angle.py'], {input}))
  assert.match(backend, /ANGLE.*SwiftShader/)
  assert.equal(pixels.length, expected.length)
  expected.forEach(([id, mode, graph, x, y, color], i) => {
    const name = [id, mode, graph, x, y, pixels[i]].join(' ')
    if (Array.isArray(color)) assert.deepEqual(pixels[i], color, name)
    else assert.ok(Math.abs(pixels[i][3] - color) <= 1, name)
  })
})
