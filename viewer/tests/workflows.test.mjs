import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import test from 'node:test'
import {buildTraces, connect, fitView, freshID, ids, layout, nodeHeight, nodeWidth, placeBlock, readDraft, removeNode, toFlow, writeDraft} from '../src/workflows.ts'

const sample = () => readDraft(readFileSync(new URL('../../examples/Workspace/.leaf/workflows.yaml', import.meta.url), 'utf8'))

test('traces order by latest activity, keep the original trigger, and link rule steps and cascades', () => {
  const root = {causation_id: 'a', id: 's1', workflow_id: 'start', depth: 0, path: 'I.md',
    trigger: 'status: new → draft', time: '2026-01-01T00:00:00Z', action: {id: 'create'}, status: 'applied'}
  const review = {...root, id: 's2', parent_id: 's1', action: {id: 'review'}, status: 'hint'}
  const child = {...root, id: 's3', parent_id: 's1', workflow_id: 'created', depth: 1, path: 'T.md',
    trigger: 'created', time: '2026-01-01T00:01:00Z', status: 'planned'}
  const records = Object.freeze([
    root, review, {...root, causation_id: 'b'}, child,
    {...child, id: 's4', parent_id: 's3', status: 'failed'}, {...child, id: 's5', parent_id: 's3', status: 'blocked'},
  ])
  const traces = buildTraces(records)
  assert.deepEqual(traces.map(t => t.causation_id), ['a', 'b'])
  const {roots, ...summary} = traces[0]
  assert.deepEqual(summary, {causation_id: 'a', path: 'I.md', trigger: root.trigger, time: root.time,
    total: 5, applied: 1, hints: 1, planned: 1, failed: 1, blocked: 1})
  assert.deepEqual(roots.map(s => s.record), [root])
  assert.deepEqual(roots[0].children.map(s => s.record), [review, child])
  assert.deepEqual(roots[0].children[1].children.map(s => s.record.id), ['s4', 's5'])
  assert.deepEqual(traces[1].roots, [{record: records[2], children: []}])
})

test('traces keep orphans, self-links and cycles visible exactly once', () => {
  const links = [['a', 'missing'], ['b', 'c'], ['c', 'b'], ['d', 'd']]
  const [trace] = buildTraces(links.map(([id, parent_id]) => ({causation_id: 'one', id, parent_id})))
  const visit = span => [span.record.id, ...span.children.flatMap(visit)]
  assert.deepEqual(trace.roots.map(s => s.record.id), ['a', 'b', 'd'])
  assert.deepEqual(trace.roots.flatMap(visit), ['a', 'b', 'c', 'd'])
})

test('legacy records without span IDs remain separate roots and missing causes get unique keys', () => {
  assert.deepEqual(buildTraces([]), [])
  const traces = buildTraces([{causation_id: 'old'}, {causation_id: 'old'}, {causation_id: '', path: 'A.md'}, {path: 'B.md'}])
  assert.equal(new Set(traces.map(t => t.causation_id)).size, 3)
  assert.deepEqual(traces.map(t => t.path), ['B.md', 'A.md', undefined])
  assert.equal(traces[2].roots.length, 2)
})

test('round-trips example rules, branch wires, positions and the generated guard layout', () => {
  const draft = sample()
  const [start, finish] = draft.workflows
  assert.deepEqual(start.ui.positions.review, {x: 312, y: 170})
  assert.deepEqual(finish.ui.edges, [{from: 'trigger', to: 'guard'}, {from: 'guard', to: 'action-1'}])
  assert.equal(finish.actions[0].target_entity, 'project')
  assert.deepEqual(readDraft(writeDraft(draft)), draft)
  assert.equal(freshID('action', ids(finish)), 'action-2')
})

test('reconnects an input, rejects cycles and preserves other branches', () => {
  const [r, guarded] = sample().workflows
  r.ui.edges = connect(r, 'kickoff', 'review')
  assert.deepEqual(r.ui.edges, [{from: 'trigger', to: 'kickoff'}, {from: 'kickoff', to: 'review'}])
  assert.equal(connect(r, 'review', 'kickoff'), null)
  assert.equal(connect(r, 'review', 'review'), null)
  assert.equal(connect(r, 'kickoff', 'trigger'), null)
  assert.equal(connect(guarded, 'trigger', 'action-1'), null)
  const unguarded = removeNode(guarded, 'guard')
  assert.deepEqual(unguarded.ui.edges, [{from: 'trigger', to: 'action-1'}])
  assert.equal(unguarded.ui.positions.guard, undefined)
  const removed = removeNode(r, 'kickoff')
  assert.deepEqual(removed.ui.edges, [])
  assert.deepEqual(ids(removed), ['trigger', 'review'])
  assert.deepEqual(readDraft(writeDraft({workflows: [removed]})).workflows[0].ui.edges, [])
})

test('layout separates siblings and fits the entire diagram with negative coordinates', () => {
  const [r] = sample().workflows
  const positions = layout(r)
  assert.ok(positions.kickoff.y + nodeHeight < positions.review.y)
  assert.ok(positions.trigger.x + nodeWidth < positions.kickoff.x)
  positions.trigger.x = -240
  const cam = fitView(positions, 440, 380)
  for (const {x,y} of Object.values(positions)) {
    assert.ok(cam.x + x * cam.zoom >= 0)
    assert.ok(cam.x + (x + nodeWidth) * cam.zoom <= 440)
    assert.ok(cam.y + y * cam.zoom >= 0)
    assert.ok(cam.y + (y + nodeHeight) * cam.zoom <= 380)
  }
})

test('raw YAML mode rejects malformed documents and keeps explicit disconnections', () => {
  for (const empty of ['', '  \n  ']) assert.throws(() => readDraft(empty), /workflows/)
  for (const bad of ['---\n[]', 'workflows: [', 'workflows: [null]', 'workflows: [{id: a, actions: []}]']) assert.throws(() => readDraft(bad))
  const flow = toFlow({trigger: {entity:'note'}, actions:[{type:'agent_prompt'}], ui:{edges:[]}})
  assert.deepEqual(flow.ui.edges, [])
})

test('raw YAML requires mappings for the layout and positions', () => {
  for (const bad of ['bad', '[]', 'null', 'false']) {
    for (const ui of [bad, `{positions: ${bad}}`]) {
      const source = `workflows: [{id: a, trigger: {entity: note}, actions: [{type: agent_prompt, prompt: test}], ui: ${ui}}]`
      assert.throws(() => readDraft(source), source)
    }
  }
})

test('raw YAML rejects unknown action types and duplicate or reserved node IDs', () => {
  for (const actions of [
    '{type: unknown}',
    '{type: agent_prompt, prompt: test, id: trigger}',
    '{type: agent_prompt, prompt: test, id: guard}',
    '{type: agent_prompt, prompt: test, id: copy}, {type: exec, command: test, id: copy}',
    '{type: agent_prompt, prompt: test}, {type: exec, command: test, id: action-1}',
  ]) {
    const source = `workflows: [{id: a, trigger: {entity: note}, actions: [${actions}]}]`
    assert.throws(() => readDraft(source), source)
  }
})

test('palette additions preserve manual positions and avoid stacking siblings', () => {
  const [r] = sample().workflows
  r.ui.edges.push({from: 'trigger', to: 'extra'})
  const positions = placeBlock(r, 'extra')
  assert.deepEqual(positions.kickoff, r.ui.positions.kickoff)
  assert.ok(positions.extra.y > positions.review.y + nodeHeight)
  const dropped = placeBlock(r, 'extra', {x: -100, y: -24})
  assert.deepEqual(dropped.extra, {x: -100, y: -24})
})
