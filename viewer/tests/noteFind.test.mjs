import assert from 'node:assert/strict'
import test from 'node:test'
import {findTextMatches, initialMatchIndex, isCaseSensitiveQuery, stepMatchIndex} from '../src/noteFind.ts'

test('findTextMatches applies Neovim smartcase and computes exact 1-based line numbers', () => {
  const doc = [
    '# Agent Architecture',
    'Token attention with Wq and Wk.',
    'Another token line here.',
    'TOKEN uppercase line.',
  ].join('\n')

  assert.equal(isCaseSensitiveQuery('token'), false)
  assert.equal(isCaseSensitiveQuery('Token'), true)

  const smartLower = findTextMatches(doc, 'token')
  assert.deepEqual(smartLower.map(m => m.line), [2, 3, 4])

  const smartUpper = findTextMatches(doc, 'Token')
  assert.deepEqual(smartUpper.map(m => m.line), [2])

  const allCaps = findTextMatches(doc, 'TOKEN')
  assert.deepEqual(allCaps.map(m => m.line), [4])
})

test('initialMatchIndex and stepMatchIndex handle forward (/) and reverse (?) search with wrap-around', () => {
  const positions = [100, 320, 640, 980]

  // Forward (/): starts at first match at or after viewport anchor, or index 0.
  assert.equal(initialMatchIndex(positions, 'forward'), 0)
  assert.equal(initialMatchIndex(positions, 'forward', 250), 1)
  assert.equal(initialMatchIndex(positions, 'forward', 1200), 0)

  // Reverse (?): starts at last match at or before anchor, or last match when at top.
  assert.equal(initialMatchIndex(positions, 'backward'), 3)
  assert.equal(initialMatchIndex(positions, 'backward', 500), 1)
  assert.equal(initialMatchIndex(positions, 'backward', 50), 3)

  // Forward stepping: n (+1) goes forward, N (-1) goes backward.
  assert.equal(stepMatchIndex(0, 4, 'forward', 1), 1)
  assert.equal(stepMatchIndex(3, 4, 'forward', 1), 0)
  assert.equal(stepMatchIndex(0, 4, 'forward', -1), 3)

  // Reverse stepping: n (+1) goes backward, N (-1) goes forward!
  assert.equal(stepMatchIndex(3, 4, 'backward', 1), 2)
  assert.equal(stepMatchIndex(0, 4, 'backward', 1), 3)
  assert.equal(stepMatchIndex(3, 4, 'backward', -1), 0)
})
