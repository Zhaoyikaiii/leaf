type Pointer = Pick<PointerEvent, 'pointerId' | 'clientX'>

export function beginSidebarResize(start: Pointer, sidebar: HTMLElement, resize: (width: number) => void) {
  const width = sidebar.offsetWidth
  const origin = width - start.clientX
  let current = width, applied = width, frame: number | undefined
  sidebar.dataset.resizing = 'true'

  function flush() {
    frame = undefined
    if (current === applied) return
    applied = current
    resize(current)
  }

  function move(e: Pointer) {
    current = origin + e.clientX
    frame ??= requestAnimationFrame(flush)
  }

  function cancel() {
    if (frame !== undefined) cancelAnimationFrame(frame)
    delete sidebar.dataset.resizing
  }

  function finish(up?: Pointer) {
    cancel()
    // 丢失捕获时事件坐标可能为零，沿用最后一次移动。
    if (up) current = origin + up.clientX
    flush()
  }

  return {pointerId: start.pointerId, move, finish, cancel}
}
