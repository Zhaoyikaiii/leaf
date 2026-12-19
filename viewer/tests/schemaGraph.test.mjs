import assert from 'node:assert/strict'
import test from 'node:test'
import {buildSchemaGraph, WILDCARD_ID} from '../src/schemaGraphLayout.ts'

test('buildSchemaGraph lays out hierarchy parents to the left of children with live counts and self-loops', () => {
  const overview = {
    has_root_schema: true,
    enforce_lint: true,
    total_notes: 4,
    fallback_note_count: 0,
    entity_counts: {sprint: 1, task: 3},
    relation_counts: {belongs_to: 3, depends_on: 2},
    observed_edges: [
      {from: 'task', to: 'sprint', relation: 'belongs_to', count: 3},
      {from: 'task', to: 'task', relation: 'depends_on', count: 2},
    ],
    files: [{path: 'schema.yaml', entity_count: 2, prop_count: 1, key_count: 0, has_guidelines: false}],
    entities: [
      {
        entity: 'sprint',
        source_file: 'schema.yaml',
        conditions: ['路径匹配 "sprints/*/README.md"'],
        note_count: 1,
      },
      {
        entity: 'task',
        source_file: 'schema.yaml',
        conditions: ['Frontmatter 字段 kind = "task"'],
        required_keys: ['status', 'belongs_to'],
        required_headings: ['背景'],
        naming: {filename: 'README.md', parent_dir_regex: '^[0-9]{2}\\.'},
        layout: {directories: 'sprints/*/*', optional_files: ['00.问题.md'], allow_extra_files: false},
        constraints: [{when: {status: 'in_progress'}, forbid: ['archived_at']}],
        note_count: 3,
      },
    ],
    properties: [],
    relations: [
      {name: 'belongs_to', from: ['task'], to: ['sprint'], is_hierarchy: true},
      {name: 'depends_on', from: ['task'], to: ['task'], acyclic: true},
    ],
    hierarchies: [],
    views: [],
    guidelines: [],
    ignore_paths: [],
    raw_root_yaml: '',
  }

  const graph = buildSchemaGraph(overview)
  const sprint = graph.nodes.find(n => n.id === 'sprint')
  const task = graph.nodes.find(n => n.id === 'task')
  assert.ok(sprint && task)
  assert.ok(sprint.x < task.x, 'hierarchy parent should be placed left of child')
  assert.equal(task.hasNaming, true)
  assert.equal(task.hasLayout, true)
  assert.equal(task.hasConstraints, true)
  assert.equal(task.hasRequiredHeadings, true)

  const belongs = graph.edges.find(e => e.relation === 'belongs_to')
  const depends = graph.edges.find(e => e.relation === 'depends_on')
  assert.ok(belongs && !belongs.selfLoop && belongs.count === 3 && belongs.isHierarchy)
  assert.ok(depends && depends.selfLoop && depends.count === 2 && depends.acyclic)
  assert.ok(graph.width > 0 && graph.height > 0)
})

test('buildSchemaGraph renders observed links for schema-less vaults and wildcard fallback for unused open relations', () => {
  const schemaLess = buildSchemaGraph({
    has_root_schema: false,
    enforce_lint: false,
    total_notes: 12,
    fallback_note_count: 12,
    entity_counts: {note: 12},
    relation_counts: {links_to: 18},
    observed_edges: [{from: 'note', to: 'note', relation: 'links_to', count: 18}],
    files: [],
    entities: [],
    properties: [],
    relations: [],
    hierarchies: [],
    views: [],
    guidelines: [],
    ignore_paths: [],
    raw_root_yaml: '',
  })
  assert.equal(schemaLess.nodes.length, 1)
  assert.equal(schemaLess.nodes[0].id, 'note')
  assert.equal(schemaLess.edges.length, 1)
  assert.equal(schemaLess.edges[0].declared, false)
  assert.equal(schemaLess.edges[0].count, 18)

  const openRel = buildSchemaGraph({
    has_root_schema: true,
    enforce_lint: false,
    total_notes: 0,
    fallback_note_count: 0,
    entity_counts: {},
    files: [],
    entities: [{entity: 'decision', source_file: 'schema.yaml', conditions: [], note_count: 0}],
    properties: [],
    relations: [{name: 'supersedes', is_supersession: true}],
    hierarchies: [],
    views: [],
    guidelines: [],
    ignore_paths: [],
    raw_root_yaml: '',
  })
  assert.ok(openRel.nodes.some(n => n.id === WILDCARD_ID && n.wildcard))
  assert.ok(openRel.edges.some(e => e.relation === 'supersedes' && e.isSupersession))
})
