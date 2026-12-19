import assert from 'node:assert/strict'
import test from 'node:test'
import {buildSchemaGraph, WILDCARD_ID} from '../src/schemaGraphLayout.ts'

test('buildSchemaGraph attaches directories, rules, and self-relations to cards and keeps inter-entity edges clean', () => {
  const overview = {
    has_root_schema: true,
    enforce_lint: true,
    total_notes: 4,
    fallback_note_count: 0,
    entity_counts: {sprint: 1, task: 3},
    folder_counts: {sprints: 4},
    relation_counts: {belongs_to: 3, depends_on: 2},
    observed_edges: [
      {from: 'task', to: 'sprint', relation: 'belongs_to', count: 3},
      {from: 'task', to: 'task', relation: 'depends_on', count: 2},
      {from: 'task', to: 'task', relation: 'links_to', count: 9},
    ],
    files: [{path: 'schema.yaml', entity_count: 2, prop_count: 1, key_count: 0, has_guidelines: false}],
    entities: [
      {
        entity: 'sprint',
        match_path: 'sprints/*/README.md',
        source_file: 'schema.yaml',
        conditions: ['路径匹配 "sprints/*/README.md"'],
        note_count: 1,
      },
      {
        entity: 'task',
        match_path: 'sprints/**',
        source_file: 'schema.yaml',
        conditions: ['Frontmatter 字段 kind = "task"'],
        required_keys: ['status', 'belongs_to'],
        required_headings: ['背景'],
        naming: {filename: 'README.md', parent_dir_regex: '^[0-9]{2}\\.'},
        layout: {directories: 'sprints/*/*', optional_files: ['00.问题.md'], allowed_directories: ['evidence'], allow_extra_files: false},
        constraints: [{when: {status: 'in_progress'}, forbid: ['archived_at']}],
        properties: [{name: 'status', type: 'enum', values: ['todo', 'in_progress', 'done']}],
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
  assert.deepEqual(sprint.directories, ['sprints/*/README.md'])
  assert.deepEqual(task.directories, ['sprints/*/*'])
  assert.deepEqual(task.namingSummary, ['README.md', '^[0-9]{2}\\.'])
  assert.deepEqual(task.layoutSummary, ['00.问题.md', 'evidence/'])
  assert.deepEqual(task.requiredKeys, ['status', 'belongs_to'])
  assert.deepEqual(task.requiredHeadings, ['背景'])
  assert.equal(task.constraintCount, 1)
  // Self-relations stay cleanly on the card rather than producing overlapping self-loop edges.
  assert.equal(task.selfRelations.length, 1)
  assert.equal(task.selfRelations[0].relation, 'depends_on')
  assert.equal(task.selfRelations[0].count, 2)
  assert.equal(graph.edges.length, 1)
  assert.equal(graph.edges[0].relation, 'belongs_to')
  assert.equal(graph.edges[0].count, 3)
})

test('buildSchemaGraph handles wildcard open relations cleanly without duplicating self-loops', () => {
  const openRel = buildSchemaGraph({
    has_root_schema: true,
    enforce_lint: false,
    total_notes: 0,
    fallback_note_count: 0,
    entity_counts: {},
    files: [],
    entities: [{entity: 'decision', match_path: 'decisions/**', source_file: 'schema.yaml', conditions: [], note_count: 0}],
    properties: [],
    relations: [{name: 'supersedes', from: ['decision'], is_supersession: true}],
    hierarchies: [],
    views: [],
    guidelines: [],
    ignore_paths: [],
    raw_root_yaml: '',
  })
  assert.ok(openRel.nodes.some(n => n.id === WILDCARD_ID && n.wildcard))
  assert.ok(openRel.edges.some(e => e.relation === 'supersedes' && e.isSupersession && e.from === 'decision' && e.to === WILDCARD_ID))
})

test('buildSchemaGraph infers a folder-relation graph when no schema.yaml exists', () => {
  const inferred = buildSchemaGraph({
    has_root_schema: false,
    enforce_lint: false,
    total_notes: 120,
    fallback_note_count: 120,
    entity_counts: {note: 120},
    folder_counts: {projects: 70, resources: 40, clippings: 10},
    folder_subdirs: {projects: ['tencent/', 'opensource/'], resources: ['knowledge/', 'course/']},
    folder_edges: [
      {from: 'projects', to: 'resources', relation: 'related_to', count: 14},
      {from: 'projects', to: 'resources', relation: 'links_to', count: 50},
      {from: 'clippings', to: 'projects', relation: 'links_to', count: 6},
      {from: 'projects', to: 'projects', relation: 'related_to', count: 25},
    ],
    relation_counts: {links_to: 56, related_to: 39},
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
  assert.equal(inferred.mode, 'inferred')
  assert.equal(inferred.nodes.length, 3)
  const projects = inferred.nodes.find(n => n.id === 'projects')
  assert.ok(projects && projects.isFolder)
  assert.deepEqual(projects.directories, ['projects/**'])
  assert.deepEqual(projects.layoutSummary, ['tencent/', 'opensource/'])
  assert.equal(projects.selfRelations.length, 1)
  assert.equal(projects.selfRelations[0].relation, 'related_to')
  // Cross-folder typed edge takes priority over links_to on the same pair, while clippings->projects keeps links_to.
  assert.equal(inferred.edges.length, 2)
  assert.ok(inferred.edges.some(e => e.from === 'projects' && e.to === 'resources' && e.relation === 'related_to'))
  assert.ok(inferred.edges.some(e => e.from === 'clippings' && e.to === 'projects' && e.relation === 'links_to'))
})
