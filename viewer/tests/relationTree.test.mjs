import assert from 'node:assert/strict'
import test from 'node:test'
import {buildRelationTree, extractPreviewExcerpt} from '../src/relationTree.ts'

const nodes = new Map([
  ['projects/alpha.md', {path: 'projects/alpha.md', title: 'Alpha Project', node_type: 'project'}],
  ['tasks/t1.md', {path: 'tasks/t1.md', title: 'Build Relation Picker', node_type: 'task'}],
  ['tasks/t2.md', {path: 'tasks/t2.md', title: 'Add SPC SPC Search', node_type: 'task'}],
  ['notes/design.md', {path: 'notes/design.md', title: 'Neovim UX Design', node_type: 'note'}],
  ['notes/home.md', {path: 'notes/home.md', title: 'Home Index', node_type: 'note'}],
])

const edges = [
  {source: 'projects/alpha.md', target: 'tasks/t1.md', relation: 'has_task', is_hierarchy: true},
  {source: 'projects/alpha.md', target: 'tasks/t2.md', relation: 'has_task', is_hierarchy: true},
  {source: 'projects/alpha.md', target: 'notes/design.md', relation: 'links_to'},
  {source: 'notes/home.md', target: 'projects/alpha.md', relation: 'references'},
  // Duplicate edge should be deduplicated cleanly
  {source: 'projects/alpha.md', target: 'notes/design.md', relation: 'links_to'},
]

test('buildRelationTree groups outgoing hierarchy before regular links and incoming edges', () => {
  const openPaths = new Set(['tasks/t2.md'])
  const tree = buildRelationTree('projects/alpha.md', edges, nodes, 'all', '', openPaths)

  assert.deepEqual(tree.counts, {all: 4, outgoing: 3, incoming: 1})
  assert.deepEqual(tree.groups.map(g => `${g.direction}:${g.relation}`), [
    'outgoing:has_task',
    'outgoing:links_to',
    'incoming:references',
  ])
  // Open note surfaces first within its group
  assert.equal(tree.groups[0].entries[0].node.path, 'tasks/t2.md')
  assert.equal(tree.groups[0].entries[0].isOpen, true)
  assert.equal(tree.groups[0].entries[0].isLastInGroup, false)
  assert.equal(tree.groups[0].entries[1].isLastInGroup, true)
  assert.equal(tree.flat.length, 4)
})

test('buildRelationTree filters by direction and fuzzy query on title or relation', () => {
  const incomingOnly = buildRelationTree('projects/alpha.md', edges, nodes, 'incoming')
  assert.equal(incomingOnly.flat.length, 1)
  assert.equal(incomingOnly.flat[0].node.path, 'notes/home.md')
  assert.equal(incomingOnly.counts.all, 4)

  const byRel = buildRelationTree('projects/alpha.md', edges, nodes, 'all', 'has_task')
  assert.equal(byRel.flat.length, 2)

  const byTitle = buildRelationTree('projects/alpha.md', edges, nodes, 'all', 'Neovim')
  assert.equal(byTitle.flat.length, 1)
  assert.equal(byTitle.flat[0].node.path, 'notes/design.md')
})

test('extractPreviewExcerpt splits YAML frontmatter and clips long body cleanly', () => {
  const raw = '---\ntype: project\nstatus: active\n---\n# Alpha\nLine 1\nLine 2\nLine 3\nLine 4'
  const out = extractPreviewExcerpt(raw, 3)
  assert.deepEqual(out.frontmatter, [['type', 'project'], ['status', 'active']])
  assert.equal(out.body, '# Alpha\nLine 1\nLine 2\n…')
})
