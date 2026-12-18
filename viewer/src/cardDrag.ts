import type {Rect} from './boardGeometry.ts'

export interface CardLimits {minW: number; maxW: number; minH: number; maxH: number}
type Pointer = Pick<PointerEvent, 'clientX' | 'clientY' | 'pointerId'>

export function beginCardDrag(el: HTMLElement, rect: Rect, limits: CardLimits, start: Pointer, resize: boolean, onLive?: (next: Rect | null) => void) {
  const scale = el.getBoundingClientRect().width / el.offsetWidth
  const base = {x: Math.round(rect.x), y: Math.round(rect.y), w: rect.w, h: rect.h}
  let current = base, painted = base, frame: number | undefined
  let guide: HTMLDivElement | undefined

  function preview() {
    frame = undefined
    if (resize) {
      // 预览框和卡片共享画布坐标，正文和终端只在松手时重排。
      if (!guide) {
        guide = document.createElement('div')
        guide.className = 'card-resize-guide'
        guide.setAttribute('aria-hidden', 'true')
        guide.style.transform = `translate3d(${base.x}px,${base.y}px,0)`
        el.parentElement!.append(guide)
      }
      guide.style.width = current.w + 'px'
      guide.style.height = current.h + 'px'
      guide.dataset.size = `${current.w} × ${current.h}`
    } else {
      if (painted === base) el.dataset.dragging = 'true'
      el.style.transform = `translate3d(${current.x}px,${current.y}px,0)`
    }
    painted = current
    onLive?.(current)
  }

  function move(e: Pointer) {
    const dx = (e.clientX - start.clientX) / scale, dy = (e.clientY - start.clientY) / scale
    const next = resize
      ? {...base, w: Math.round(Math.max(limits.minW, Math.min(limits.maxW, base.w + dx))), h: Math.round(Math.max(limits.minH, Math.min(limits.maxH, base.h + dy)))}
      : {...base, x: Math.round(base.x + dx), y: Math.round(base.y + dy)}
    if (next.x === current.x && next.y === current.y && next.w === current.w && next.h === current.h) return
    current = next
    frame ??= requestAnimationFrame(preview)
  }

  function cleanup() {
    if (frame !== undefined) cancelAnimationFrame(frame)
    if (painted !== base) {
      if (guide) guide.remove()
      else delete el.dataset.dragging
      onLive?.(null)
    }
  }

  function cancel() {
    cleanup()
    if (!resize && painted !== base) el.style.transform = `translate(${base.x}px,${base.y}px)`
  }

  function finish() {
    cleanup()
    if (current === base) return
    // The last input can arrive between the last paint and pointerup.
    if (resize) {
      if (current.w !== base.w) el.style.width = current.w + 'px'
      if (current.h !== base.h) el.style.height = current.h + 'px'
    } else el.style.transform = `translate(${current.x}px,${current.y}px)`
    return current
  }

  return {pointerId: start.pointerId, move, finish, cancel}
}
