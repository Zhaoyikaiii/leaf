import type {IMarker, Terminal} from '@xterm/xterm'

// The remote screen can be taller than the panel. Put its rows and xterm's
// scrollback on ONE scroll axis, with a marker on the first visible line.
export function terminalScroll(t: Terminal, box: HTMLElement, grid: HTMLElement, control: boolean,
  onFollow: (following: boolean) => void) {
  const space = grid.parentElement!
  let following = true, top = 0, tail = 0, row = 0, scale = 1
  let buffer = t.buffer.active.type
  let anchor: IMarker | undefined, fraction = 0

  function pin() {
    anchor?.dispose()
    anchor = undefined
    const b = t.buffer.active
    if (!following && row && b.type === 'normal') {
      const line = Math.floor(top / row)
      fraction = top / row - line
      anchor = t.registerMarker(line - b.baseY - b.cursorY)
    }
  }
  function paint() {
    const b = t.buffer.active
    const start = Math.min(b.baseY, Math.floor(top / row))
    if (b.viewportY !== start) t.scrollToLine(start)
    const y = t.rows * row <= box.clientHeight ? top : start * row
    if (scale === 1) {
      const snapped = Math.round(y)
      grid.style.transform = snapped ? 'translateY(' + snapped + 'px)' : ''
    } else {
      grid.style.transform = 'translateY(' + y + 'px) scale(' + scale + ')'
    }
  }
  function scroll() {
    if (!row || box.scrollTop === top) return
    top = Math.max(0, box.scrollTop)
    const atBottom = box.scrollHeight - box.clientHeight - top <= 1
    if (following !== atBottom) onFollow(following = atBottom)
    pin()
    paint()
  }
  function update() {
    if (!row) return
    // A drag can precede its scroll event. Capture it before changing geometry.
    scroll()
    const b = t.buffer.active
    if (buffer !== b.type) {
      buffer = b.type
      tail = 0
      anchor?.dispose()
      anchor = undefined
    }
    // TUIs move the cursor up for transient redraws. Only advance the tail.
    tail = Math.min(t.rows, Math.max(tail, b.cursorY + 1))
    // Keep spare pixels below the grid so the final cursor row stays visible.
    const screen = Math.max(t.rows * row, box.clientHeight)
    const height = Math.ceil(b.baseY * row + screen) + 'px'
    if (space.style.height !== height) space.style.height = height
    const target = following ? Math.ceil(b.baseY * row + Math.max(0, tail * row - box.clientHeight))
      : anchor ? (anchor.isDisposed ? 0 : (anchor.line + fraction) * row) : top
    if (Math.abs(target - box.scrollTop) >= 0.5) box.scrollTop = target
    top = Math.max(0, box.scrollTop)
    paint()
  }
  function follow(value: boolean) {
    if (following === value) return
    onFollow(following = value)
    pin()
    update()
  }
  function layout(fit: boolean) {
    scale = fit && grid.offsetWidth ? Math.min(1, box.clientWidth / grid.offsetWidth) : 1
    row = grid.offsetHeight * scale / t.rows
    space.style.width = Math.ceil(grid.offsetWidth * scale) + 'px'
    update()
    return scale
  }
  function wheel(e: WheelEvent) {
    // Let the browser scroll the outer surface. Forward mouse reports only
    // when a full-screen program owns the wheel and there is no history.
    if (control && t.buffer.active.type === 'alternate' && box.scrollHeight <= box.clientHeight) return
    e.stopPropagation()
    if (e.deltaY < 0) follow(false)
  }
  box.addEventListener('scroll', scroll)
  box.addEventListener('wheel', wheel, {capture: true, passive: true})
  return {layout, follow, update, dispose() {
    anchor?.dispose()
    box.removeEventListener('scroll', scroll)
    box.removeEventListener('wheel', wheel, true)
    space.style.height = space.style.width = grid.style.transform = ''
  }}
}
