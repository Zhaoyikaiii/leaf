import assert from 'node:assert/strict'
import test from 'node:test'
import {beginSidebarResize} from '../src/sidebarResize.ts'

test('分隔条每帧提交最后一次移动，松手或丢失捕获时同步收尾', t => {
  const pointer = clientX => ({pointerId: 2, clientX})
  const frames = new Map()
  let id = 0
  globalThis.requestAnimationFrame = fn => { frames.set(id, fn); return id++ }
  globalThis.cancelAnimationFrame = key => frames.delete(key)
  t.after(() => { delete globalThis.requestAnimationFrame; delete globalThis.cancelAnimationFrame })
  for (const [name, tick, end, expected] of [
    ['首帧前松手', false, 430, [420]], ['最后一帧后松手', true, 430, [390, 420]],
    ['丢失捕获', true, null, [390, 400]], ['相同宽度不重复提交', true, 400, [390]],
    ['卸载', true, 'cancel', [390]], ['首帧前卸载', false, 'cancel', []],
  ]) {
    // 按下位置比当前宽度多 10px，分隔条不能在首次移动时跳动。
    const sidebar = {dataset: {}, offsetWidth: 370}
    const widths = [], drag = beginSidebarResize(pointer(380), sidebar, w => widths.push(w))
    assert.equal(sidebar.dataset.resizing, 'true', name)
    drag.move(pointer(385)); drag.move(pointer(400))
    assert.equal(frames.size, 1, name)
    assert.deepEqual(widths, [], name)
    if (tick) { const [run] = frames.values(); frames.clear(); run() }
    drag.move(pointer(410))
    assert.equal(sidebar.dataset.resizing, 'true', name)
    if (end === 'cancel') drag.cancel()
    else drag.finish(end === null ? undefined : pointer(end))
    assert.deepEqual(widths, expected, name)
    assert.equal(frames.size, 0, name)
    assert.deepEqual(sidebar.dataset, {}, name)
  }
})
