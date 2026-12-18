import assert from 'node:assert/strict'
import test from 'node:test'
import {stepCameraZoom, wheelZoom, zoomAround} from '../src/cameraZoom.ts'

test('mouse wheel and Ctrl+wheel produce gentle smoothed zoom steps and clamp spikes', () => {
  const normal = wheelZoom({deltaY: -120, deltaMode: 0})
  assert.equal(normal.smooth, true)
  assert.ok(normal.factor > 1.08 && normal.factor < 1.15, `expected gentle step, got ${normal.factor}`)

  const ctrlWheel = wheelZoom({deltaY: -120, deltaMode: 0, ctrlKey: true})
  assert.equal(ctrlWheel.smooth, true)
  assert.equal(ctrlWheel.factor, normal.factor)

  const lineMode = wheelZoom({deltaY: 3, deltaMode: 1})
  assert.equal(lineMode.smooth, true)
  assert.ok(lineMode.factor > 0.88 && lineMode.factor < 0.94, `expected gentle line step, got ${lineMode.factor}`)

  const spike = wheelZoom({deltaY: -2000, deltaMode: 0, ctrlKey: true})
  assert.ok(spike.factor <= Math.exp(0.18) + 1e-9)

  assert.deepEqual(wheelZoom({deltaY: 0}), {factor: 1, smooth: false})
})

test('trackpad pinch uses continuous unsmoothed scaling while staying controlled', () => {
  const pinch = wheelZoom({deltaY: -8, deltaMode: 0, ctrlKey: true})
  assert.equal(pinch.smooth, false)
  assert.ok(pinch.factor > 1.02 && pinch.factor < 1.06, `expected controlled pinch step, got ${pinch.factor}`)
})

test('zoomAround anchors the cursor point and accumulates across rapid wheel ticks', () => {
  const viewport = {width: 1000, height: 800}
  const limits = {min: 0.015, max: 3}
  const pt = {x: 700, y: 250} // offset (+200, -150) from center
  const start = {zoom: 1, x: 40, y: -20}
  const worldBefore = {x: (pt.x - viewport.width / 2 - start.x) / start.zoom, y: (pt.y - viewport.height / 2 - start.y) / start.zoom}

  let target = start
  for (let i = 0; i < 3; i++) target = zoomAround(target, 1.1, pt, viewport, limits)

  assert.ok(Math.abs(target.zoom - 1.331) < 1e-9)
  const worldAfter = {x: (pt.x - viewport.width / 2 - target.x) / target.zoom, y: (pt.y - viewport.height / 2 - target.y) / target.zoom}
  assert.ok(Math.abs(worldAfter.x - worldBefore.x) < 1e-9)
  assert.ok(Math.abs(worldAfter.y - worldBefore.y) < 1e-9)

  const clamped = zoomAround(start, 10, pt, viewport, limits)
  assert.equal(clamped.zoom, 3)

  // 开卡前已放大到 650%，或关卡前已缩小到 10%，按钮每次仍只走一步。
  const graph = {min: 0.18, max: 24}
  for (const [name, zoom, range, factor, expected] of [
    ['open then zoom out', 6.5, limits, 1 / 1.3, 5],
    ['open above the reading limit', 6.5, limits, 1.3, 6.5],
    ['close then zoom in', 0.1, graph, 1.3, 0.13],
    ['close below the graph limit', 0.1, graph, 1 / 1.3, 0.1],
  ]) {
    const next = zoomAround({...start, zoom}, factor, {x: 500, y: 400}, viewport, range)
    assert.ok(Math.abs(next.zoom - expected) < 1e-9, name)
  }
})

test('stepCameraZoom smoothly converges in log space without drifting the focal point', () => {
  const viewport = {width: 1000, height: 800}
  const pt = {x: 680, y: 310}
  const start = {zoom: 0.8, x: -50, y: 30}
  const sx = pt.x - viewport.width / 2
  const sy = pt.y - viewport.height / 2
  const worldX = (sx - start.x) / start.zoom
  const worldY = (sy - start.y) / start.zoom
  const target = zoomAround(start, 1.5, pt, viewport, {min: 0.015, max: 3})

  let cam = start
  let frames = 0
  let prevZoom = cam.zoom
  while (frames < 60) {
    const res = stepCameraZoom(cam, target, 16)
    cam = res.cam
    frames++
    assert.ok(cam.zoom >= prevZoom)
    prevZoom = cam.zoom
    const curWorldX = (sx - cam.x) / cam.zoom
    const curWorldY = (sy - cam.y) / cam.zoom
    assert.ok(Math.abs(curWorldX - worldX) < 1e-9, `x drifted at frame ${frames}`)
    assert.ok(Math.abs(curWorldY - worldY) < 1e-9, `y drifted at frame ${frames}`)
    if (res.done) break
  }

  assert.ok(frames >= 5 && frames < 45, `expected smooth multi-frame convergence, got ${frames} frames`)
  assert.deepEqual(cam, target)
})
