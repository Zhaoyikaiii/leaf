import assert from 'node:assert/strict'
import test from 'node:test'
import {terminalScroll} from '../src/terminalScroll.ts'

function panel(rows = 120, height = 600) {
  const active = {baseY: 300, viewportY: 300, cursorY: rows - 1, type: 'normal'}
  let marker, following = true
  const term = {
    rows, buffer: {active},
    scrollToLine(line) { active.viewportY = line },
    registerMarker(offset) {
      marker = {line: active.baseY + active.cursorY + offset, dispose() { this.isDisposed = true }}
      return marker
    },
  }
  const grid = {offsetWidth: 1400, offsetHeight: 17 * rows, style: {}, parentElement: {style: {}}}
  const box = Object.assign(new EventTarget(), {
    clientWidth: 700, clientHeight: height, scrollTop: 0,
  })
  Object.defineProperty(box, 'scrollHeight', {get: () => parseFloat(grid.parentElement.style.height)})
  const view = terminalScroll(term, box, grid, false, value => { following = value })
  view.layout(false)
  return {box, active, view, get marker() { return marker }, get following() { return following },
    scroll(top) { box.scrollTop = top; box.dispatchEvent(new Event('scroll')) },
    append(n) { active.baseY += n; active.viewportY = active.baseY; view.update() }}
}

test('moving the TUI cursor up and back does not flash the scrollbar', () => {
  const {active, box, view} = panel()
  const bottom = box.scrollHeight - box.clientHeight
  for (const y of [0, 119, 1, 112, 119]) {
    active.cursorY = y
    view.update()
    assert.equal(box.scrollTop, bottom)
  }
})

test('manual scrolling holds a line within the tall remote grid and into scrollback', () => {
  const p = panel()
  const top = p.box.scrollTop - 300
  p.scroll(top)
  assert.equal(p.following, false)
  p.append(20)
  assert.equal(p.box.scrollTop, top)
  assert.equal(p.active.viewportY, p.active.baseY)
  p.append(100)
  assert.equal(p.box.scrollTop, top)
  assert.equal(p.active.viewportY, Math.floor(top / 17))
  p.scroll(p.box.scrollHeight - p.box.clientHeight)
  assert.equal(p.following, true)
  p.append(4)
  assert.equal(p.box.scrollTop, p.box.scrollHeight - p.box.clientHeight)
})

test('pausing preserves the same line on buffer trim and fit, then jumps to live output', () => {
  const p = panel()
  p.view.follow(false)
  const top = p.box.scrollTop
  p.append(25)
  p.marker.line -= 10
  p.view.update()
  assert.equal(p.box.scrollTop, top - 170)
  p.view.layout(true)
  assert.equal(p.box.scrollTop, (top - 170) / 2)
  p.view.follow(true)
  assert.equal(p.marker.isDisposed, true)
  assert.equal(p.box.scrollTop, p.box.scrollHeight - p.box.clientHeight)
  p.view.dispose()
  p.scroll(0)
  assert.equal(p.following, true)
})

test('a fitted terminal with a partial spare row still displays the cursor row', () => {
  const p = panel(45, 780)
  p.append(42)
  assert.equal(p.box.scrollTop, p.active.baseY * 17)
  assert.equal(p.active.viewportY, p.active.baseY)
  assert.equal(p.box.scrollTop, p.box.scrollHeight - p.box.clientHeight)
})
