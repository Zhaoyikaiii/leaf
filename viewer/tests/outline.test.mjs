import assert from 'node:assert/strict'
import test from 'node:test'
import {headingOffset, headingTargets, measureSections, sectionAt} from '../src/outline.ts'

test('the outline follows document order and keeps repeated titles distinct when the renderer skips a heading', () => {
  const rendered = [{textContent: 'Overview'}, {textContent: 'Results'}, {textContent: 'Results'}]
  const article = {querySelectorAll: () => rendered}
  const headings = [{text: 'Overview'}, {text: 'Results'}, {text: 'Results'}]
  assert.equal(headingTargets(article, headings)[2], rendered[2])
  headings.splice(1, 0, {text: 'Skipped'})
  const targets = headingTargets(article, headings)
  assert.equal(targets[1], undefined)
  assert.equal(targets[2], rendered[1])
  assert.equal(targets[3], rendered[2])
})

test('heading positions stay in note coordinates regardless of the viewport scroll or canvas scale', () => {
  const card = {}
  const heading = {offsetParent: card, offsetTop: 30153}
  const viewport = {offsetParent: card, offsetTop: 39, scrollTop: 0}
  assert.equal(headingOffset(viewport, heading), 30114)
  viewport.scrollTop = 28517
  assert.equal(headingOffset(viewport, heading), 30114)
})

test('scroll tracking handles insets, missing headings, short notes and the bottom of a long note', () => {
  const sections = [
    {index: 0, top: 40},
    {index: 2, top: 540},
    {index: 3, top: 890},
  ]
  assert.equal(sectionAt(sections, 0, 0), 0)
  assert.equal(sectionAt(sections, 520, 650), 0)
  assert.equal(sectionAt(sections, 528, 650), 2)
  assert.equal(sectionAt(sections, 649.5, 650), 3)
  assert.equal(sectionAt([], 100, 100), 0)
})

test('同一批标题共享视口几何和缩放比例，缺失标题保留原始索引', t => {
  let reads
  globalThis.getComputedStyle = () => { reads.style++; return {height: '200px'} }
  t.after(() => { delete globalThis.getComputedStyle })
  // 同层标题用 offsetTop，只有嵌套标题需要把屏幕坐标换回卡片坐标。
  const parent = {}
  for (const [name, scale, nested, shared] of [
    ['无标题', 1, 0, 0], ['同层', 1, 0, 4], ['缩小', 0.5, 100, 0], ['放大并混排', 2, 50, 50],
  ]) {
    reads = {style: 0, rect: 0, scroll: 0, top: 0, heading: 0}
    const viewport = {
      offsetParent: parent, get offsetTop() { reads.top++; return 40 }, get scrollTop() { reads.scroll++; return 80 },
      getBoundingClientRect() { reads.rect++; return {height: 200 * scale, top: 25} },
    }
    const targets = Array.from({length: nested + shared}, (_, i) => i < nested
      ? {offsetParent: {}, getBoundingClientRect() { reads.heading++; return {top: 25 + scale * (i * 40 - 80)} }}
      : {offsetParent: parent, offsetTop: 40 + i * 40})
    const expected = targets.map((_, i) => ({index: i + 1, top: 40 * i}))
    assert.deepEqual(measureSections(viewport, [undefined, ...targets]), expected, name)
    const once = Number(nested > 0)
    assert.deepEqual(reads, {style: once, rect: once, scroll: once, top: Number(shared > 0), heading: nested}, name)
  }
})
