import assert from 'node:assert/strict'
import test from 'node:test'
import {viewGroups} from '../src/viewGroups.ts'

test('归属视图按完整路径区分同名目录，只统计当前时间范围的匹配项', () => {
  const nodes = ['A', 'B'].map(path => ({path, title: 'Sprint 09'}))
  const member = {is_hierarchy: true, relation: 'belongs_to', tree_scope: 'membership'}
  const edges = [
    {...member, source: 'one', target: 'A'},
    {...member, source: 'one', target: 'A'},
    {...member, source: 'two', target: 'B'},
    {...member, source: 'two', target: 'A', tree_scope: 'outline'},
    {...member, source: 'one', target: 'B', is_hierarchy: false},
  ]
  const rule = {ancestors: true, tree_scope: 'membership'}
  for (const [filter, paths, expected] of [
    [rule, ['one', 'two'], [['B', ['two']], ['A', ['one']]]],
    [rule, ['one'], [['A', ['one']]]],
    [{...rule, relation: 'other'}, ['one'], []],
    [{ancestors: true}, ['one'], []],
    [rule, [], []],
  ]) {
    const groups = viewGroups({nodes, edges}, new Set(paths), filter) || []
    assert.equal(new Set(groups.map(g => g.title)).size, groups.length)
    assert.deepEqual(groups.map(g => [g.path, [...g.members]]), expected)
  }
})
