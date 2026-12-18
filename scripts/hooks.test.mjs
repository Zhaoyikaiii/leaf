import test from 'node:test'
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'

const require = createRequire(import.meta.url)
const {validateCommitMessage} = require('./commit-msg.cjs')

test('accepts standard Conventional Commits headers', () => {
  for (const msg of [
    'feat(hostd): auto-provision remote wuwei-hostd over SSH',
    'fix: prevent duplicate event sequence after daemon restart',
    'refactor(acp)!: route Herdr discovery through wuwei-hostd',
    'chore(ci/release): add 5-platform hostd build matrix',
    'docs: update Chinese README\n\n# commented line\nBody text.',
    '\n# leading git comment\ntest(viewer): verify SSE reconnection',
  ]) {
    const res = validateCommitMessage(msg)
    assert.equal(res.ok, true, `expected valid: ${msg} -> ${res.reason}`)
  }
})

test('accepts standard Git auto-generated headers', () => {
  for (const msg of [
    "Merge branch 'feat/hostd' into main",
    'Merge pull request #42 from Zhaoyikaiii/feat-hostd',
    'Revert "feat(hostd): temporary experiment"',
    'fixup! feat(hostd): auto-provision remote wuwei-hostd',
    'squash! fix(acp): fallback when disabled',
  ]) {
    assert.equal(validateCommitMessage(msg).ok, true, `expected exempt: ${msg}`)
  }
})

test('rejects non-conventional commit headers', () => {
  for (const msg of [
    '',
    '# only comments\n',
    'add hostd support',
    'FEAT(hostd): uppercase type',
    'feat(hostd):missing space',
    'unknown(hostd): unsupported type',
    'feat(): empty scope',
    'feat(bad scope): spaces in scope',
    'feat: ',
  ]) {
    assert.equal(validateCommitMessage(msg).ok, false, `expected invalid: ${JSON.stringify(msg)}`)
  }
})
