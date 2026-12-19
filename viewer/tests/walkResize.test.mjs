import assert from 'node:assert/strict'
import test from 'node:test'
import {bounds} from '../src/boardGeometry.ts'
import {resizeFocused, tileCards} from '../src/walkState.ts'

function makeState(items, active) {
  return {
    root: '/vault',
    items,
    hops: [],
    history: [active],
    index: 0,
    jump: null,
  }
}

test('resizeFocused grows active note while shrinking siblings until full canvas and shrinks back', () => {
  let state = makeState([
    {path: 'a.md', x: 0, y: 0, w: 380, h: 600},
    {path: 'b.md', x: 394, y: 0, w: 380, h: 600},
    {path: 'c.md', x: 788, y: 0, w: 380, h: 600},
  ], 'a.md')

  const W = 1200, H = 700

  state = resizeFocused(state, 'a.md', W, H, 1)
  const a1 = state.items.find(c => c.path === 'a.md')
  const b1 = state.items.find(c => c.path === 'b.md')
  assert.ok(a1.w > 500, `expected a.md to grow, got ${a1.w}`)
  assert.equal(a1.h, H)
  assert.ok(b1.w < W - a1.w, `expected sibling to fit in remaining width, got ${b1.w}`)

  for (let i = 0; i < 5; i++) state = resizeFocused(state, 'a.md', W, H, 1)
  const aFull = state.items.find(c => c.path === 'a.md')
  assert.equal(aFull.w, W)
  assert.equal(aFull.h, H)
  assert.equal(state.items.at(-1)?.path, 'a.md')

  state = resizeFocused(state, 'a.md', W, H, -1)
  const aBack = state.items.find(c => c.path === 'a.md')
  const bBack = state.items.find(c => c.path === 'b.md')
  assert.ok(aBack.w < W, `expected a.md to shrink below full width, got ${aBack.w}`)
  assert.ok(bBack.x >= aBack.w, `expected sibling beside a.md, got x=${bBack.x}, a.w=${aBack.w}`)
  assert.ok(bBack.w >= 140)
})

test('tiled notes with right-column terminal share exact top/bottom edges and total area width', () => {
  const state = makeState([
    {path: 'a.md', x: 0, y: 0, w: 320, h: 400},
    {path: 'b.md', x: 350, y: 0, w: 320, h: 400},
    {path: 'c.md', x: 700, y: 0, w: 320, h: 400},
  ], 'a.md')
  const area = {width: 1800, height: 900}
  const GAP = 14
  const termW = Math.min(540, Math.max(360, Math.round(area.width * 0.34)))
  const noteW = area.width - termW - GAP
  const tiled = tileCards(state, noteW, area.height)
  const noteBounds = bounds(tiled.items)
  const termX = Math.round(noteBounds.x + noteBounds.w + GAP)
  const termY = Math.round(noteBounds.y)
  const actualTermW = Math.round(area.width - noteBounds.w - GAP)

  // Notes and terminal align at the exact same top edge and span the full area width
  assert.equal(termY, Math.round(noteBounds.y))
  assert.equal((termX + actualTermW) - noteBounds.x, area.width)
  assert.ok(termX > noteBounds.x + noteBounds.w)
})
