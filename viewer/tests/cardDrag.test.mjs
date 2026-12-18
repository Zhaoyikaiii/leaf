import assert from 'node:assert/strict'
import test from 'node:test'
import {beginCardDrag} from '../src/cardDrag.ts'

const limits = {minW: 200, maxW: 800, minH: 100, maxH: 600}
const rect = {x: 10, y: -20, w: 400, h: 300}
const pointer = (clientX, clientY) => ({pointerId: 1, clientX, clientY})

test('拖动和缩放每帧只写入最后一次输入，松手不丢失帧间位移', t => {
  // 画布缩小到 50%，屏幕上移动一像素等于卡片坐标移动两像素。
  const pending = new Map()
  let id = 0
  globalThis.requestAnimationFrame = fn => { pending.set(id, fn); return id++ }
  globalThis.cancelAnimationFrame = key => pending.delete(key)
  const guides = new Set()
  globalThis.document = {createElement: () => ({dataset: {}, style: {}, setAttribute() {}, remove() { guides.delete(this) }})}
  t.after(() => { delete globalThis.requestAnimationFrame; delete globalThis.cancelAnimationFrame; delete globalThis.document })
  function tick() {
    assert.equal(pending.size, 1)
    for (const fn of pending.values()) fn()
    pending.clear()
  }

  for (const [name, resize, preview, final, previewStyle, finalStyle] of [
    ['拖动', false, {...rect, x: 34, y: -32}, {...rect, x: 610, y: -420},
      {transform: 'translate3d(34px,-32px,0)'}, {transform: 'translate(610px,-420px)'}],
    ['缩放并触及上下限', true, {...rect, w: 424, h: 288}, {...rect, w: 800, h: 100},
      {}, {width: '800px', height: '100px'}],
  ]) {
    for (const end of ['松手', '首帧前松手', '卸载', '首帧前卸载', '单击']) {
      const el = {style: {}, dataset: {}, parentElement: {append: el => guides.add(el)}, offsetWidth: 400, getBoundingClientRect: () => ({width: 200})}
      const live = [], d = beginCardDrag(el, rect, limits, pointer(8, 10), resize, next => live.push(next))
      const label = name + end
      if (end === '单击') {
        d.move(pointer(8, 10))
        assert.equal(d.finish(), undefined, label)
        assert.equal(pending.size, 0, label)
        continue
      }
      d.move(pointer(10, 8)); d.move(pointer(14, 6)); d.move(pointer(20, 4))
      assert.deepEqual([el.style, el.dataset, live, pending.size], [{}, {}, [], 1], label)
      const painted = !end.startsWith('首帧前')
      if (painted) {
        tick()
        assert.deepEqual(el.style, previewStyle, label)
        assert.deepEqual(live, [preview], label)
        assert.deepEqual(el.dataset, resize ? {} : {dragging: 'true'}, label)
        assert.equal(guides.size, Number(resize), label)
        if (resize) {
          const [guide] = guides
          assert.equal(guide.className, 'card-resize-guide', label)
          assert.deepEqual(guide.style, {transform: 'translate3d(10px,-20px,0)', width: '424px', height: '288px'}, label)
          assert.equal(guide.dataset.size, '424 × 288', label)
        }
        d.move(pointer(20, 4))
        assert.equal(pending.size, 0, label)
      }
      d.move(pointer(308, -190))
      if (end.endsWith('卸载')) {
        d.cancel()
        if (resize) assert.deepEqual(el.style, {}, label)
      }
      else {
        assert.deepEqual(d.finish(), final, label)
        assert.deepEqual(el.style, finalStyle, label)
      }
      assert.equal(pending.size, 0, label)
      assert.equal(guides.size, 0, label)
      assert.deepEqual(el.dataset, {}, label)
      assert.deepEqual(live, painted ? [preview, null] : [], label)
    }
  }

  // 模拟连续 60 帧，终端没有连线回调，也必须保持真实视口不变。
  const updates = []
  for (const [name, onLive] of [['笔记', next => updates.push(next)], ['终端', undefined]]) {
    const writes = []
    const style = new Proxy({}, {set(o, k, v) { writes.push([k, v]); return Reflect.set(o, k, v) }})
    const el = {style, offsetWidth: 400, parentElement: {append: el => guides.add(el)}, getBoundingClientRect: () => ({width: 400})}
    const d = beginCardDrag(el, rect, limits, pointer(0, 0), true, onLive)
    for (let i = 1; i <= 60; i++) {
      d.move(pointer(i, 2 * i)); tick()
      const [guide] = guides
      assert.equal(guides.size, 1, name)
      assert.equal(guide.dataset.size, `${400 + i} × ${300 + 2 * i}`, name)
      if (onLive) assert.deepEqual(updates.at(-1), {...rect, w: 400 + i, h: 300 + 2 * i})
    }
    assert.deepEqual(writes, [], name)
    assert.deepEqual(d.finish(), {...rect, w: 460, h: 420}, name)
    assert.deepEqual(writes, [['width', '460px'], ['height', '420px']], name)
    assert.equal(guides.size, 0, name)
  }
})
