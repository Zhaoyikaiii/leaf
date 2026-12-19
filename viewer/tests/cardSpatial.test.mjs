import assert from 'node:assert/strict'
import test from 'node:test'
import {fuzzyFindNotesByName, pickSpatialCard} from '../src/cardSpatial.ts'

test('pickSpatialCard navigates 2D tiled cards with hjkl directions and wraps cleanly', () => {
  const grid = [
    {path: 'tl.md', x: 0, y: 0, w: 300, h: 300},
    {path: 'tr.md', x: 340, y: 0, w: 300, h: 300},
    {path: 'bl.md', x: 0, y: 340, w: 300, h: 300},
    {path: 'br.md', x: 340, y: 340, w: 300, h: 300},
  ]

  assert.equal(pickSpatialCard(grid, 'tl.md', 'right'), 'tr.md')
  assert.equal(pickSpatialCard(grid, 'tl.md', 'down'), 'bl.md')
  assert.equal(pickSpatialCard(grid, 'br.md', 'left'), 'bl.md')
  assert.equal(pickSpatialCard(grid, 'br.md', 'up'), 'tr.md')
  // Wrap at edge
  assert.equal(pickSpatialCard(grid, 'tl.md', 'left'), 'br.md')
  assert.equal(pickSpatialCard(grid, 'br.md', 'right'), 'tl.md')
})

test('pickSpatialCard leaves a right-side canvas terminal card in every arrow direction', () => {
  const rowWithTerminal = [
    {path: 'note:a.md', x: -600, y: -300, w: 380, h: 600},
    {path: 'note:b.md', x: -200, y: -300, w: 380, h: 600},
    {path: 'term:cterm-1', x: 200, y: -300, w: 420, h: 600},
  ]
  for (const dir of ['left', 'right', 'up', 'down']) {
    const next = pickSpatialCard(rowWithTerminal, 'term:cterm-1', dir)
    assert.ok(next && next.startsWith('note:'), `expected Shift+${dir} to leave terminal, got ${next}`)
  }
})

test('fuzzyFindNotesByName prioritizes exact/prefix titles and surfaces open notes when empty', () => {
  const nodes = [
    {path: 'notes/misc.md', title: 'Random Note', node_type: 'note'},
    {path: 'projects/wuwei.md', title: 'Wuwei Architecture', node_type: 'project'},
    {path: 'projects/wuwei-guide.md', title: 'Wuwei', node_type: 'note'},
    {path: 'archive/old-wuwei.md', title: 'Old Archive', node_type: 'note'},
  ]
  const open = new Set(['notes/misc.md'])

  const empty = fuzzyFindNotesByName(nodes, '', open)
  assert.equal(empty[0].node.path, 'notes/misc.md')
  assert.equal(empty[0].isOpen, true)

  const matches = fuzzyFindNotesByName(nodes, 'wuwei', open)
  assert.equal(matches[0].node.path, 'projects/wuwei-guide.md')
  assert.equal(matches[1].node.path, 'projects/wuwei.md')
  assert.equal(matches[2].node.path, 'archive/old-wuwei.md')
})
