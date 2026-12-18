import assert from 'node:assert/strict'
import test from 'node:test'
import {defaults, sanitizePrefs, writingChange, writingLimits} from '../src/writingPreferences.ts'

test('writing changes only patch the edited field and reject incomplete folders', () => {
  assert.deepEqual(writingChange('folder', ' 附件/图片 '), {folder: '附件/图片'})
  for (const path of ['', ' ', '.', '..', '../a', 'a/./b', 'a/../b', 'a//b', 'a/', '/a', 'a\\b', 'a#b', '[a]', 'a|b']) {
    assert.equal(writingChange('folder', path), null, path)
  }
})

test('writing inputs reject empty, partial and out-of-range numbers without clamping', () => {
  for (const [field, [min, max]] of Object.entries(writingLimits)) {
    for (const n of [min, defaults[field], max]) {
      assert.deepEqual(writingChange(field, String(n)), {[field]: n})
    }
    for (const input of ['', '0', '-', '1e', 'a', String(min - 1), String(min + 0.5), String(max + 1)]) {
      assert.equal(writingChange(field, input), null, field + ' ' + input)
    }
  }
})

test('stored writing preferences retain legacy defaults and bounds', () => {
  assert.deepEqual(sanitizePrefs(null), defaults)
  assert.deepEqual(sanitizePrefs({folder: ' ', font: 9, width: 1900, delay: -10}),
    {...defaults, font: 12, width: 1600})
})
