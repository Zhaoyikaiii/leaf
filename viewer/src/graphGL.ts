import {drawLabel, edgeWidth, GraphCache, graphView, gridGap, layoutLabels, maxLabels, paint, pixelRatio, positionGrid, prepareLabels,
  type Camera, type Geometry, type Label, type Projection, type ThemePalette} from './graphDrawing.ts'
import {nodeColors} from './globalTypes.ts'

// 每个实例共用一个四边形。坐标保留在投影空间，移动和缩放只更新 uniform。
const stride = 6
export function graphBuffers(g: Geometry) {
  return {data: new Float32Array((g.ends.length / 2 + g.count) * stride), highlighted: new Uint8Array(g.count)}
}

// 按底层边、底层点、焦点边、邻居和焦点排布，避免透明层重复叠色。
export function packGraph(buffers: ReturnType<typeof graphBuffers>, g: Geometry, p: Projection, focus: number) {
  const {data, highlighted} = buffers
  const edges = g.ends.length / 2, total = edges + g.count
  let backgroundEdges = edges, background = total
  highlighted.fill(0)
  if (focus >= 0) {
    backgroundEdges -= g.incident[focus].length
    for (const i of g.neighbors[focus]) highlighted[i] = 1
    background = backgroundEdges + g.count - g.neighbors[focus].length - (highlighted[focus] ? 0 : 1)
  }
  let edge = 0, node = backgroundEdges, incident = background, neighbor = background + edges - backgroundEdges
  for (let k = 0; k < g.ends.length; k += 2) {
    const a = g.ends[k], b = g.ends[k + 1], j = (a === focus || b === focus ? incident++ : edge++) * stride
    data[j] = p.x[a]; data[j + 1] = p.y[a]; data[j + 2] = p.x[b]; data[j + 3] = p.y[b]
    data[j + 4] = p.r[a]; data[j + 5] = p.r[b]
  }
  for (let k = g.count - 1; k >= 0; k--) {
    const i = g.byDegree[k], j = (i === focus ? total - 1 : highlighted[i] ? neighbor++ : node++) * stride
    data[j] = p.x[i]; data[j + 1] = p.y[i]; data[j + 2] = p.r[i]; data[j + 3] = g.colors[i]
    data[j + 4] = Number(g.count >= 24 && !g.neighbors[i].length); data[j + 5] = Number(i === focus)
  }
  return {backgroundEdges, background, incident, total}
}

// 使用浏览器解析 light-dark / color(srgb …) 等颜色，每次切换主题只读一行像素。
export function packColors(palette: ThemePalette) {
  const values = [...palette.nodes, palette.bg, palette.wire, palette.accent, palette.grid]
  const canvas = document.createElement('canvas')
  canvas.width = values.length; canvas.height = 1
  const ctx = canvas.getContext('2d')!
  values.forEach((color, i) => { ctx.fillStyle = color; ctx.fillRect(i, 0, 1, 1) })
  const bytes = ctx.getImageData(0, 0, values.length, 1).data
  return Float32Array.from(bytes, channel => channel / 255)
}

const gridVertex = `#version 300 es
uniform vec4 view;
out vec2 point;
void main() {
  vec2 clip = vec2(gl_VertexID == 1 ? 3.0 : -1.0, gl_VertexID == 2 ? 3.0 : -1.0);
  point = clip * view.xy - view.zw;
  gl_Position = vec4(clip, 0.0, 1.0);
}`

const gridFragment = `#version 300 es
precision highp float;
uniform vec4 dotColor;
uniform vec3 grid;
in vec2 point;
out vec4 pixel;
void main() {
  float gap = grid.x;
  vec2 delta = mod(point + gap * 0.5, gap) - gap * 0.5;
  float coverage = clamp(0.5 + (0.75 - length(delta)) * grid.y, 0.0, 1.0);
  pixel = vec4(dotColor.rgb, 1.0) * (dotColor.a * grid.z * coverage);
}`

const labelVertex = `#version 300 es
layout(location=0) in vec2 corner;
layout(location=1) in vec4 rect;
layout(location=2) in vec4 tile;
uniform vec3 scale;
out vec2 uv;
void main() {
  vec2 pos = rect.xy + corner * rect.zw;
  gl_Position = vec4(pos * scale.xy + vec2(-1.0, 1.0), 0.0, 1.0);
  uv = (tile.xy + corner * tile.zw) * scale.z;
}`

const labelFragment = `#version 300 es
precision highp float;
uniform sampler2D atlas;
in vec2 uv;
out vec4 pixel;
void main() { pixel = texture(atlas, uv); }`

const vertex = `#version 300 es
precision highp float;
precision highp int;
layout(location=0) in vec2 corner;
layout(location=1) in vec4 shape;
layout(location=2) in vec2 detail;
uniform vec2 viewport;
uniform vec3 camera;
uniform float ratio, lineWidth;
uniform bool edge, dim, foreground;
uniform vec4 palette[${nodeColors.length + 3}];
uniform int highlight;
out vec2 local;
flat out vec4 color;
flat out vec3 params;
float sizeOf(float r) { return clamp(r * sqrt(camera.z), 0.8, 25.0); }
void main() {
  vec2 center = camera.xy + shape.xy * camera.z;
  vec2 pos;
  float pad = 1.0 / ratio;
  if (edge) {
    vec2 delta = (shape.zw - shape.xy) * camera.z;
    float len = length(delta);
    vec2 dir = delta / max(len, 0.0001);
    float halfWidth = foreground ? 0.7 : lineWidth * 0.5;
    float tip = -1.0;
    if (foreground && len >= sizeOf(detail.x) + sizeOf(detail.y) + 13.0)
      tip = len - sizeOf(detail.y) - 2.0;
    local = vec2(mix(-pad, len + pad, corner.x), (corner.y * 2.0 - 1.0) * (halfWidth + pad + (tip > 0.0 ? 3.0 : 0.0)));
    pos = center + dir * local.x + vec2(-dir.y, dir.x) * local.y;
    color = palette[foreground ? highlight : ${nodeColors.length + 1}];
    color.a *= foreground ? 0.82 : (dim ? 0.2 : 0.72);
    params = vec3(halfWidth, len, tip);
  } else {
    float r = sizeOf(shape.z);
    float halo = detail.y > 0.0 ? 6.0 : (r > 6.2 ? 3.0 : 0.0);
    local = (corner * 2.0 - 1.0) * (r + max(halo, 0.725) + pad);
    pos = center + local;
    color = palette[int(shape.w)];
    color.a *= dim ? 0.19 : (detail.x > 0.0 && r <= 6.2 ? 0.42 : 1.0);
    params = vec3(r, halo, detail.y);
  }
  gl_Position = vec4(pos * vec2(2.0, -2.0) / viewport, 0.0, 1.0);
}`

const fragment = `#version 300 es
precision highp float;
precision highp int;
uniform bool edge;
uniform float ratio;
uniform vec4 palette[${nodeColors.length + 3}];
uniform int highlight;
in vec2 local;
flat in vec4 color;
flat in vec3 params;
out vec4 pixel;

float coverage(float distanceToEdge) { return clamp(0.5 - distanceToEdge * ratio, 0.0, 1.0); }
vec4 ink(vec4 c, float alpha) { return vec4(c.rgb, 1.0) * (c.a * alpha); }
vec4 over(vec4 front, vec4 back) { return front + back * (1.0 - front.a); }
void main() {
  float r = params.x;
  if (edge) {
    float d = max(abs(local.y) - r, max(-local.x, local.x - params.y));
    if (params.z > 0.0) {
      // Each wing extends 5px back and 3px out from the tip.
      vec2 arm = vec2(params.z - local.x, abs(local.y));
      float along = dot(arm, vec2(5, 3)) / sqrt(34.0);
      float across = dot(arm, vec2(-3, 5)) / sqrt(34.0);
      d = min(d, max(abs(across) - r, max(-along, along - sqrt(34.0))));
    }
    pixel = ink(color, min(2.0 * r * ratio, coverage(d)));
  } else {
    float d = length(local) - r;
    bool focus = params.z > 0.0;
    pixel = vec4(0);
    if (params.y > 0.0)
      pixel = ink(focus ? palette[highlight] : color, (focus ? 0.22 : 0.13) * coverage(d - params.y));
    pixel = over(ink(color, coverage(d)), pixel);
    if (r > 3.2) {
      float width = focus ? 2.0 : min(1.45, r * 0.19);
      float ring = min(width * ratio, coverage(abs(d) - width * 0.5));
      pixel = over(ink(palette[${nodeColors.length}], color.a * ring), pixel);
    }
    if (focus) pixel = over(ink(palette[highlight], coverage(abs(d - 2.4) - 0.8)), pixel);
  }
}`

function programFor(gl: WebGL2RenderingContext, vertex: string, fragment: string) {
  const program = gl.createProgram()!
  for (const [kind, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
    const shader = gl.createShader(kind)!
    gl.shaderSource(shader, source)
    gl.compileShader(shader)
    gl.attachShader(program, shader)
    gl.deleteShader(shader)
  }
  gl.linkProgram(program)
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    const log = gl.getAttachedShaders(program)!.map(shader => gl.getShaderInfoLog(shader)).join('\n')
    const message = gl.getProgramInfoLog(program)
    gl.deleteProgram(program)
    throw new Error(`GraphGL: ${message}\n${log}`)
  }
  return program
}

interface DrawOptions {
  showGraph: boolean; gridOpacity: number; focus: number; labels: boolean
  dragging: boolean; moving: boolean; resizing: boolean
}

// GPU 保留整张图集，CPU 只暂存当前行新增的连续矩形。
function labelAtlas(gl: WebGL2RenderingContext, g: Geometry) {
  const program = programFor(gl, labelVertex, labelFragment), scale = gl.getUniformLocation(program, 'scale')
  const texture = gl.createTexture(), buffer = gl.createBuffer(), data = new Float32Array(maxLabels * 8)
  gl.bindTexture(gl.TEXTURE_2D, texture)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
  gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true)
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
  gl.bufferData(gl.ARRAY_BUFFER, data.byteLength, gl.DYNAMIC_DRAW)
  const row = document.createElement('canvas'), ctx = row.getContext('2d')!
  const measure = (text: string) => ctx.measureText(text).width
  const slots = new Map<string, {x: number; y: number; w: number}>()
  let side = 1024, x = 0, y = 0, ratio = 0, palette: ThemePalette

  function reset() {
    slots.clear()
    x = y = 0
  }

  function pack(boxes: Label[]) {
    const dirty: {box: Label; x: number; y: number; w: number}[] = []
    let i = 0
    for (const box of boxes) {
      const key = (box.main ? '1' : '0') + box.text
      let slot = slots.get(key)
      if (!slot) {
        // 左右各留一个透明像素，线性采样不会串到相邻文字。
        const w = Math.ceil(box.naturalWidth * ratio) + 2
        if (x + w > side) { x = 0; y += row.height }
        if (y + row.height > side || w > side) return
        slot = {x, y, w}
        slots.set(key, slot)
        dirty.push({box, ...slot})
        x += w
      }
      const width = slot.w * 2 * box.pad / box.naturalWidth
      data[i++] = Math.round(box.x * ratio - width / 2)
      data[i++] = Math.round(box.y * ratio - row.height / 2)
      data[i++] = width; data[i++] = row.height
      data[i++] = slot.x; data[i++] = slot.y; data[i++] = slot.w; data[i++] = row.height
    }
    return dirty
  }

  function draw(p: Projection, cam: Camera, focus: number, labels: boolean, theme: ThemePalette, dpr: number) {
    if (palette !== theme || ratio !== dpr) {
      reset()
      palette = theme; ratio = dpr
      row.height = Math.ceil(24 * ratio)
      prepareLabels(ctx, g)
    }
    const boxes = layoutLabels(g, p, graphView(p, cam), focus, labels, measure)
    if (!boxes.length) return

    // 放不下时先淘汰旧帧，只有单帧超出容量才扩容。整帧排好再上传，避免覆盖已引用的槽位。
    let dirty = pack(boxes)
    if (!dirty) {
      reset()
      dirty = pack(boxes)
      while (!dirty) { reset(); side += 256; dirty = pack(boxes) }
    }
    if (row.width !== side) {
      row.width = side
      prepareLabels(ctx, g)
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, side, side, 0, gl.RGBA, gl.UNSIGNED_BYTE, null)
    }
    if (dirty.length) ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
    for (let i = 0; i < dirty.length;) {
      const start = dirty[i]
      let width = 0
      ctx.clearRect(0, 0, side / ratio, row.height / ratio)
      do {
        const {box, w} = dirty[i++]
        drawLabel(ctx, g, theme, box, (width + w / 2) / ratio, row.height / (2 * ratio), box.naturalWidth / 2)
        width += w
      } while (i < dirty.length && dirty[i].y === start.y)
      gl.texSubImage2D(gl.TEXTURE_2D, 0, start.x, start.y, width, row.height, gl.RGBA, gl.UNSIGNED_BYTE, row)
    }
    gl.useProgram(program)
    gl.uniform3f(scale, 2 / (p.width * ratio), -2 / (p.height * ratio), 1 / side)
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    gl.bufferSubData(gl.ARRAY_BUFFER, 0, data, 0, boxes.length * 8)
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 32, 0)
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 32, 16)
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, boxes.length)
  }

  function dispose() {
    gl.deleteTexture(texture)
    gl.deleteBuffer(buffer)
    gl.deleteProgram(program)
  }
  return {draw, dispose}
}

function resizeSurface(canvas: HTMLCanvasElement, gl: WebGL2RenderingContext, p: Projection, dpr: number, resizing: boolean) {
  const w = Math.round(p.width * dpr), h = Math.round(p.height * dpr)
  const size = (current: number, target: number) => {
    if (!resizing) return target
    return target <= current ? current : Math.ceil(target / 256) * 256
  }
  const width = size(canvas.width, w), height = size(canvas.height, h)
  if (canvas.width !== width) canvas.width = width
  if (canvas.height !== height) canvas.height = height
  const cssW = width / dpr + 'px', cssH = height / dpr + 'px'
  if (canvas.style.width !== cssW) canvas.style.width = cssW
  if (canvas.style.height !== cssH) canvas.style.height = cssH
  gl.viewport(0, height - h, w, h)
}

function createGraphGL(canvas: HTMLCanvasElement, g: Geometry) {
  const gl = canvas.getContext('webgl2', {alpha: true, premultipliedAlpha: true, antialias: false, depth: false})
  if (!gl || gl.isContextLost()) return null
  const grid = programFor(gl, gridVertex, gridFragment)
  const view = gl.getUniformLocation(grid, 'view'), dots = gl.getUniformLocation(grid, 'grid'), dotColor = gl.getUniformLocation(grid, 'dotColor')
  const program = programFor(gl, vertex, fragment), quad = gl.createBuffer(), buffer = gl.createBuffer(), buffers = graphBuffers(g)
  const atlas = labelAtlas(gl, g), shapes = gl.createVertexArray()
  const uniform = (name: string) => gl.getUniformLocation(program, name)
  const viewport = uniform('viewport'), camera = uniform('camera'), ratio = uniform('ratio'), lineWidth = uniform('lineWidth')
  const colors = uniform('palette[0]'), highlight = uniform('highlight'), edge = uniform('edge'), dim = uniform('dim'), foreground = uniform('foreground')
  gl.enable(gl.BLEND)
  gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
  gl.bindVertexArray(shapes)
  gl.bindBuffer(gl.ARRAY_BUFFER, quad)
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 0, 1, 1, 0, 1, 1]), gl.STATIC_DRAW)
  gl.enableVertexAttribArray(0)
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0)
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
  gl.bufferData(gl.ARRAY_BUFFER, buffers.data.byteLength, gl.DYNAMIC_DRAW)
  for (const index of [1, 2]) {
    gl.enableVertexAttribArray(index)
    gl.vertexAttribDivisor(index, 1)
  }
  let last: Projection | undefined, revision: number, selected: number, theme: ThemePalette
  let ranges: ReturnType<typeof packGraph>
  const batch = (start: number, end: number, lines: boolean, front: boolean) => {
    if (start === end) return
    gl.uniform1i(edge, Number(lines))
    gl.uniform1i(dim, Number(!front && selected >= 0))
    gl.uniform1i(foreground, Number(front))
    const bytes = stride * Float32Array.BYTES_PER_ELEMENT
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, bytes, start * bytes)
    gl.vertexAttribPointer(2, 2, gl.FLOAT, false, bytes, start * bytes + 16)
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, end - start)
  }
  const draw = (p: Projection, cam: Camera, palette: ThemePalette, {focus, labels, showGraph, gridOpacity, resizing}: DrawOptions) => {
    const dpr = pixelRatio()
    resizeSurface(canvas, gl, p, dpr, resizing)
    gl.clear(gl.COLOR_BUFFER_BIT)
    if (theme !== palette) {
      const values = packColors(palette)
      gl.useProgram(program)
      gl.uniform4fv(colors, values.subarray(0, -4))
      gl.useProgram(grid)
      gl.uniform4fv(dotColor, values.subarray(-4))
      theme = palette
    }
    if (gridOpacity) {
      const gap = gridGap(cam.zoom)
      // 全屏三角形只读 gl_VertexID，不依赖图谱实例缓冲是否已填充。
      gl.bindVertexArray(null)
      gl.useProgram(grid)
      gl.uniform4f(view, p.width / 2, -p.height / 2, cam.x % gap, cam.y % gap)
      gl.uniform3f(dots, gap, dpr, gridOpacity)
      gl.drawArrays(gl.TRIANGLES, 0, 3)
    }
    if (!showGraph || !g.count) return
    gl.bindVertexArray(shapes)
    gl.useProgram(program)
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    if (last !== p || revision !== p.revision || selected !== focus) {
      ranges = packGraph(buffers, g, p, focus)
      gl.bufferSubData(gl.ARRAY_BUFFER, 0, buffers.data)
      last = p; revision = p.revision; selected = focus
    }
    gl.uniform1i(highlight, palette.accentOnFocus ? nodeColors.length + 2 : focus < 0 ? 0 : g.colors[focus])
    gl.uniform2f(viewport, p.width, p.height)
    gl.uniform3f(camera, cam.x, cam.y, cam.zoom)
    gl.uniform1f(ratio, dpr)
    gl.uniform1f(lineWidth, edgeWidth(g.count, cam.zoom))
    const {backgroundEdges, background, incident, total} = ranges
    batch(0, backgroundEdges, true, false)
    batch(backgroundEdges, background, false, false)
    batch(background, incident, true, true)
    batch(incident, total, false, true)
    if (labels || focus >= 0) atlas.draw(p, cam, focus, labels, palette, dpr)
    else p.labels.length = 0
  }
  const dispose = () => {
    gl.deleteVertexArray(shapes)
    gl.deleteBuffer(quad)
    gl.deleteBuffer(buffer)
    gl.useProgram(null)
    gl.deleteProgram(program)
    gl.deleteProgram(grid)
    atlas.dispose()
  }
  return {draw, dispose}
}

export function graphRenderer(surface: HTMLCanvasElement, overlay: HTMLCanvasElement, g: Geometry, redraw: () => void, signal: AbortSignal) {
  const cache = new GraphCache()
  let gpu: ReturnType<typeof createGraphGL> | undefined
  let dots: HTMLDivElement | undefined, gap: number | undefined
  function removeGrid() {
    dots?.remove()
    dots = undefined; gap = undefined
  }
  surface.addEventListener('webglcontextlost', e => { e.preventDefault(); gpu = null; redraw() }, {signal})
  surface.addEventListener('webglcontextrestored', () => { gpu = undefined; cache.clear(); removeGrid(); redraw() }, {signal})
  return {
    get fallback() { return gpu === null },
    draw(p: Projection, cam: Camera, palette: ThemePalette, options: DrawOptions) {
      const {showGraph, gridOpacity, focus, labels, dragging, moving} = options
      if (!showGraph) {
        p.labels.length = 0
        if (overlay.width) { overlay.width = 0; cache.clear() }
        if (!gridOpacity) {
          if (surface.width) surface.width = 0
          removeGrid()
          return
        }
      }
      if (gpu === undefined) gpu = createGraphGL(surface, g)
      if (gpu) {
        if (overlay.width) overlay.width = 0
        return gpu.draw(p, cam, palette, options)
      }
      if (gridOpacity) {
        if (!dots) {
          dots = document.createElement('div')
          dots.className = 'global-grid'
          dots.setAttribute('aria-hidden', 'true')
          surface.before(dots)
        }
        gap = positionGrid(dots, cam, gap)
      } else removeGrid()
      if (showGraph) paint(overlay, g, p, cam, focus, labels, palette, dragging ? undefined : cache, moving)
    },
    dispose() { removeGrid(); cache.clear(); gpu?.dispose() },
  }
}
