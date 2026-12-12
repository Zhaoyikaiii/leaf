import assert from 'node:assert/strict'
import test from 'node:test'
import {bounds, canvasPoint, connector, place} from '../src/boardGeometry.ts'

test('center the first card and continue from the last card by default', () => {
  const first = place([], undefined, 300, 200)
  assert.deepEqual(first, {x: -150, y: -100, w: 300, h: 200})
  const next = place([first], first, 200, 120)
  assert.deepEqual(next, {x: 222, y: -60, w: 200, h: 120})
  assert.deepEqual(place([first, next], undefined, 320, 180), {x: 494, y: -90, w: 320, h: 180})
})

test('branches fill the nearest free space on both sides of the same column', () => {
  const root = {x: 0, y: 0, w: 120, h: 80}
  const cards = [root]
  for (const y of [0, 116, -116, 232, -232]) {
    const branch = place(cards, root, 120, 80)
    assert.deepEqual(branch, {x: 192, y, w: 120, h: 80})
    cards.push(branch)
  }
})

test('dragged cards of different sizes block placement regardless of input order', () => {
  const root = {x: 0, y: 0, w: 120, h: 80}
  const cards = [root, {x: 200, y: -90, w: 120, h: 100}, {x: 230, y: 34, w: 90, h: 20}]
  const next = place(Object.freeze(cards), root, 120, 80)
  assert.deepEqual(next, {x: 192, y: 90, w: 120, h: 80})
  assert.deepEqual(place([...cards].reverse(), root, 120, 80), next)
})

test('connect facing side centers in either direction after dragging', () => {
  const a = {x: 0, y: 0, w: 120, h: 80}
  const b = {x: 200, y: 20, w: 80, h: 60}
  assert.equal(connector(a, b), 'M 120 40 C 160 40 160 50 200 50')
  assert.equal(connector(b, a), 'M 200 50 C 160 50 160 40 120 40')
  b.x = 40
  b.y = -120
  assert.equal(connector(a, b), 'M 60 0 C 60 -30 80 -30 80 -60')
  assert.equal(connector(b, a), 'M 80 -60 C 80 -30 60 -30 60 0')
})

test('bounds include every outer edge and handle an empty board', () => {
  assert.deepEqual(bounds([]), {x: 0, y: 0, w: 0, h: 0})
  assert.deepEqual(
    bounds([
      {x: -80, y: 10, w: 30, h: 100},
      {x: 0, y: -20, w: 40, h: 50},
    ]),
    {x: -80, y: -20, w: 120, h: 130}
  )
})

test('viewport center and double click positions undo both pan and zoom', () => {
  const camera = {x: 120, y: -55, zoom: 0.5}
  assert.deepEqual(canvasPoint(camera), {x: -240, y: 110})
  assert.deepEqual(canvasPoint(camera, 135, -45), {x: 30, y: 20})
})
