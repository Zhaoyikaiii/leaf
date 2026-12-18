import type {Camera, Point} from './graphDrawing'

export interface WheelZoomInput {
  deltaY: number
  deltaMode?: number
  ctrlKey?: boolean
  metaKey?: boolean
}

export interface ZoomLimits {
  min: number
  max: number
}

const LINE_PX = 32
const PAGE_PX = 120
const PINCH_SENSITIVITY = 0.005
const WHEEL_SENSITIVITY = 0.0009
const MAX_STEP_LOG = 0.18
const DEFAULT_RATE = 16
const ZOOM_EPSILON = 0.0005
const PAN_EPSILON = 0.2

export function wheelZoom(e: WheelZoomInput): {factor: number; smooth: boolean} {
  const mode = e.deltaMode ?? 0
  const raw = e.deltaY
  if (!Number.isFinite(raw) || raw === 0) return {factor: 1, smooth: false}
  const dy = mode === 1 ? raw * LINE_PX : mode === 2 ? Math.sign(raw) * PAGE_PX : raw
  // Browser trackpad pinch emits ctrlKey with small pixel deltas; Ctrl+mouse wheel sends large or line-mode deltas.
  const pinch = !!e.ctrlKey && mode === 0 && Math.abs(raw) < 40
  const logDelta = Math.max(-MAX_STEP_LOG, Math.min(MAX_STEP_LOG, dy * (pinch ? PINCH_SENSITIVITY : WHEEL_SENSITIVITY)))
  return {factor: Math.exp(-logDelta), smooth: !pinch}
}

export function zoomAround(
  cam: Camera,
  factor: number,
  pt: Point,
  viewport: {width: number; height: number},
  limits: ZoomLimits,
): Camera {
  // 开关卡片会切换缩放范围。保留当前比例，避免第一次按 + 或 - 时反向跳变。
  const min = Math.min(limits.min, cam.zoom), max = Math.max(limits.max, cam.zoom)
  const zoom = Math.min(max, Math.max(min, cam.zoom * factor))
  const x = pt.x - viewport.width / 2
  const y = pt.y - viewport.height / 2
  return {
    zoom,
    x: x - ((x - cam.x) * zoom) / cam.zoom,
    y: y - ((y - cam.y) * zoom) / cam.zoom,
  }
}

export function stepCameraZoom(
  current: Camera,
  target: Camera,
  dtMs: number,
  rate = DEFAULT_RATE,
): {cam: Camera; done: boolean} {
  const logCur = Math.log(current.zoom)
  const logDst = Math.log(target.zoom)
  const logDiff = logDst - logCur
  if (Math.abs(logDiff) <= ZOOM_EPSILON && Math.hypot(target.x - current.x, target.y - current.y) <= PAN_EPSILON) {
    return {cam: {...target}, done: true}
  }
  const dt = Math.min(50, Math.max(1, dtMs)) / 1000
  const alpha = 1 - Math.exp(-dt * rate)
  const nextZoom = Math.exp(logCur + logDiff * alpha)
  const zoomDelta = target.zoom - current.zoom
  const u = Math.abs(zoomDelta) > 1e-9 ? (nextZoom - current.zoom) / zoomDelta : alpha
  const next: Camera = {
    zoom: nextZoom,
    x: current.x + (target.x - current.x) * u,
    y: current.y + (target.y - current.y) * u,
  }
  if (Math.abs(Math.log(target.zoom / next.zoom)) <= ZOOM_EPSILON && Math.hypot(target.x - next.x, target.y - next.y) <= PAN_EPSILON) {
    return {cam: {...target}, done: true}
  }
  return {cam: next, done: false}
}
