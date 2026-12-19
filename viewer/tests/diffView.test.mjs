import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildBreadcrumbSegments,
  buildConnectorPath,
  computeInlineDiff,
  joinVaultPath,
  mapPiecewiseY,
  parseSplitDiff,
} from '../src/diffView.ts'

test('parseSplitDiff builds paired modification, pure insertion, and deletion blocks without filler rows', () => {
  const patch = [
    'diff --git a/src/theme.rs b/src/theme.rs',
    'index 1111111..2222222 100644',
    '--- a/src/theme.rs',
    '+++ b/src/theme.rs',
    '@@ -1,6 +1,8 @@',
    '-//! 内置主题。',
    '+//! 内置主题，含四套背景图主题。',
    ' ',
    ' pub struct Theme {',
    '     pub name: str,',
    '+    /// 卡片半透明',
    '+    pub veil: bool,',
    ' }',
    '-// removed comment',
  ].join('\n')

  const model = parseSplitDiff(patch)
  assert.equal(model.binaryNote, '')
  assert.equal(model.blocks.length, 3)

  // Block 0: modified line 1 <-> line 1 with inline segments
  assert.deepEqual(model.blocks[0], {index: 0, kind: 'mod', leftStart: 0, leftEnd: 1, rightStart: 0, rightEnd: 1})
  assert.equal(model.leftRows[0].lineNum, 1)
  assert.equal(model.rightRows[0].lineNum, 1)
  assert.ok(model.rightRows[0].segments?.some(s => s.changed && s.text.includes('含四套背景图主题')))

  // Block 1: pure insertion (0 left rows, 2 right rows) -> right shifts by +2
  assert.deepEqual(model.blocks[1], {index: 1, kind: 'add', leftStart: 4, leftEnd: 4, rightStart: 4, rightEnd: 6})
  assert.equal(model.rightRows[4].lineNum, 5)
  assert.equal(model.rightRows[5].lineNum, 6)

  // Block 2: pure deletion (1 left row, 0 right rows)
  assert.deepEqual(model.blocks[2], {index: 2, kind: 'del', leftStart: 5, leftEnd: 6, rightStart: 7, rightEnd: 7})
  assert.equal(model.leftRows[5].lineNum, 6)
})

test('parseSplitDiff inserts fold dividers between distant hunks and detects binary files', () => {
  const multi = [
    '@@ -10,2 +10,2 @@ fn first()',
    '-old1',
    '+new1',
    ' ctx',
    '@@ -30,2 +30,2 @@ fn second()',
    '-old2',
    '+new2',
    ' ctx2',
  ].join('\n')

  const model = parseSplitDiff(multi)
  assert.equal(model.leftRows[0].kind, 'fold')
  assert.equal(model.rightRows[0].kind, 'fold')
  assert.ok(model.leftRows.some((r, idx) => idx > 0 && r.kind === 'fold'))
  assert.equal(model.blocks.length, 2)

  const bin = parseSplitDiff('--- a/a.bin\n+++ b/a.bin\nBinary files a/a.bin and b/a.bin differ')
  assert.equal(bin.binaryNote, 'Binary files a/a.bin and b/a.bin differ')
  assert.equal(bin.blocks.length, 0)
})

test('computeInlineDiff highlights only changed substring and skips completely unrelated lines', () => {
  const mod = computeInlineDiff('pub const THEMES: [Theme; 4] = [', 'pub const THEMES: [Theme; 8] = [')
  assert.deepEqual(
    mod.oldSegs.filter(s => s.changed).map(s => s.text),
    ['4'],
  )
  assert.deepEqual(
    mod.newSegs.filter(s => s.changed).map(s => s.text),
    ['8'],
  )

  const unrelated = computeInlineDiff('abcdef', '123456')
  assert.equal(unrelated.oldSegs.some(s => s.changed), false)
  assert.equal(unrelated.newSegs.some(s => s.changed), false)
})

test('mapPiecewiseY aligns left and right scroll coordinates across asymmetric insertions', () => {
  const anchors = [
    {leftY: 0, rightY: 0},
    {leftY: 100, rightY: 100},
    {leftY: 100, rightY: 180}, // 80px insertion on right
    {leftY: 200, rightY: 280},
  ]
  assert.equal(mapPiecewiseY(50, anchors, 'leftToRight'), 50)
  assert.equal(mapPiecewiseY(150, anchors, 'leftToRight'), 230)
  assert.equal(mapPiecewiseY(140, anchors, 'rightToLeft'), 100)
  assert.equal(mapPiecewiseY(230, anchors, 'rightToLeft'), 150)
})

test('buildConnectorPath creates valid SVG Bezier ribbons and enforces minimum seam thickness', () => {
  const conn = buildConnectorPath(176, 176, 176, 220, 44)
  assert.match(conn.topStroke, /^M 0 175 C /)
  assert.match(conn.bottomStroke, /^M 0 177 C /)
  assert.ok(conn.fill.endsWith(' Z'))
})

test('buildBreadcrumbSegments splits vault root, nested folders, and file cleanly', () => {
  assert.deepEqual(buildBreadcrumbSegments('TheForest', 'projects/wuwei/design.md'), [
    {label: 'TheForest', path: '', isRoot: true, isFile: false},
    {label: 'projects', path: 'projects/', isRoot: false, isFile: false},
    {label: 'wuwei', path: 'projects/wuwei/', isRoot: false, isFile: false},
    {label: 'design.md', path: 'projects/wuwei/design.md', isRoot: false, isFile: true},
  ])
  assert.deepEqual(buildBreadcrumbSegments('winc', 'crates/winc-app/src/', true), [
    {label: 'winc', path: '', isRoot: true, isFile: false},
    {label: 'crates', path: 'crates/', isRoot: false, isFile: false},
    {label: 'winc-app', path: 'crates/winc-app/', isRoot: false, isFile: false},
    {label: 'src', path: 'crates/winc-app/src/', isRoot: false, isFile: false},
  ])
  assert.equal(joinVaultPath('C:\\Users\\zhaoy\\TheForest\\', 'projects/wuwei/note.md'), 'C:\\Users\\zhaoy\\TheForest\\projects\\wuwei\\note.md')
  assert.equal(joinVaultPath('/Users/zhaoy/TheForest/', 'projects/wuwei/note.md'), '/Users/zhaoy/TheForest/projects/wuwei/note.md')
  assert.equal(joinVaultPath('C:\\Users\\zhaoy\\TheForest', ''), 'C:\\Users\\zhaoy\\TheForest')
})
