import assert from 'node:assert/strict'
import test from 'node:test'
import {CanvasViews} from '../src/canvasViews.ts'

const groups = ['one', 'two'].map((id) => ({id, walk: {jump: {to: 'A.md'}}}))
const nodes = [{path: 'A.md'}, {path: 'B.md'}]
const edges = [{source: 'A.md', target: 'B.md'}]
const drawing = {graph: {nodes}, edges, result: {}}
const cam = {x: -110, y: 220, zoom: 0.6}
const otherCam = {x: 10, y: 0, zoom: 3}

test('reuses a graph across filter allocations and groups but isolates cameras and dragged nodes', () => {
  const views = new CanvasViews(groups)
  const first = views.enter('one', 'global', drawing)
  first.view = {cam, p: {x: [32, 18]}, moved: new Set([0]), lastJump: groups[0].walk.jump}
  assert.equal(views.find([...nodes], [...edges]), drawing)
  assert.equal(views.find([...nodes].reverse(), edges), undefined)
  assert.equal(views.find(nodes, [{...edges[0]}]), undefined)
  const second = views.enter('two', 'global', drawing)
  assert.equal(second.view, undefined)
  second.view = {cam: otherCam, p: {x: [30, 18]}, moved: new Set()}
  const back = views.enter('one', 'global', drawing)
  assert.equal(back.view.cam, cam)
  assert.equal(back.view.lastJump, groups[0].walk.jump)
  assert.equal(back.view.p.x[0], 32)
  assert.deepEqual([...back.view.moved], [0])
})

test('keeps global and local views, bounds search results and prunes deleted groups', () => {
  const views = new CanvasViews(groups)
  const first = views.enter('one', 'global', drawing)
  const local = views.enter('one', 'local', drawing)
  const filtered = {graph: {nodes: nodes.slice(1)}, edges: []}
  views.enter('one', 'filtered', filtered)
  assert.equal(views.find([nodes[1]], []), filtered)
  views.enter('one', 'filtered', drawing)
  assert.equal(views.find([nodes[1]], []), undefined)
  assert.equal(views.enter('one', 'global', drawing), first)
  assert.equal(views.enter('one', 'local', drawing), local)
  const other = views.enter('two', 'local', drawing)
  views.remember('one', cam)
  views.prune([groups[1]])
  assert.notEqual(views.enter('one', 'global', drawing), first)
  assert.equal(views.enter('two', 'local', drawing), other)
  assert.deepEqual(JSON.parse(views.serialize()), {})
})

test('only camera coordinates persist, and only the original startup jump is consumed', () => {
  const views = new CanvasViews(groups)
  const moving = {...cam, text: 'private'}
  views.remember('one', moving)
  moving.x = 42
  views.remember('two', otherCam)
  const raw = views.serialize()
  assert.deepEqual(JSON.parse(raw), {one: {cam}, two: {cam: otherCam}})
  const restored = new CanvasViews(groups, raw)
  const first = restored.resume('one')
  assert.deepEqual(first.cam, cam)
  assert.equal(first.lastJump, groups[0].walk.jump)
  assert.notEqual(first.lastJump, {...groups[0].walk.jump})
  assert.equal(restored.resume('one'), undefined)
  restored.prune([groups[0]])
  assert.equal(restored.resume('two'), undefined)
})

test('ignores bad storage and unknown groups while retaining other valid cameras', () => {
  assert.equal(new CanvasViews(groups, '{').resume('one'), undefined)
  // 旧版的 home 不再参与恢复，保留当前相机即可。
  for (const entry of [{cam}, {cam, home: null}, {cam, home: otherCam}]) {
    const bad = {one: {cam: {...cam, zoom: 0}}, two: entry, unknown: {cam}}
    const views = new CanvasViews(groups, JSON.stringify(bad))
    assert.equal(views.resume('one'), undefined)
    assert.deepEqual(views.resume('two'), {cam, lastJump: groups[1].walk.jump})
    assert.deepEqual(JSON.parse(views.serialize()), {two: {cam}})
  }
})

test('invalidate clears cached scenes while preserving latest in-memory cameras', () => {
  const views = new CanvasViews(groups)
  const first = views.enter('one', 'global', drawing)
  first.view = {cam, p: {x: [32, 18]}, moved: new Set([0]), lastJump: groups[0].walk.jump}
  const latest = {x: -45, y: 80, zoom: 1.25}
  views.remember('one', latest)
  const nextGroups = [{id: 'one', walk: {jump: {to: 'B.md'}}}, groups[1]]
  views.invalidate(nextGroups)
  assert.equal(views.find(nodes, edges), undefined)
  const resumed = views.resume('one')
  assert.deepEqual(resumed.cam, latest)
  assert.equal(resumed.lastJump, nextGroups[0].walk.jump)
  assert.equal(views.resume('two'), undefined)
})
