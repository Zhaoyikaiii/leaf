import assert from 'node:assert/strict'
import test from 'node:test'
import {parse, stringify} from 'yaml'
import {readSchema} from '../src/vault.ts'
import {
  allPropertyKeys,
  buildQueryRequest,
  defaultRootAnchor,
  emptyQueryState,
  isQueryReady,
  operatorsForProperty,
  propertyRuleFor,
  projectTaskFolder,
  sharedView,
  relationPresetsFor,
  scopedEntityOptions,
  scopedPropertyOptions,
  stateFromSchemaView,
  viewsForCard,
} from '../src/queryBuilder.ts'

const projectSchema = readSchema(`
entities:
  - entity: project
    match: {path: "projects/**"}
  - entity: task
    match: {path: "tasks/**"}
    required_keys: [status]
properties:
  status: {type: enum, values: [todo, doing, done], default: todo}
  priority: {type: integer, min: 1, max: 5}
  confidence: {type: number, min: 0, max: 1}
  verified: {type: boolean}
  reviewed_on: {type: date}
relations:
  - name: parent
    from: task
    to: project
    is_hierarchy: true
  - name: depends_on
    from: task
    to: task
    acyclic: true
  - name: supersedes
supersession_relation: supersedes
`)

test('operators match schema property types', () => {
  assert.deepEqual(operatorsForProperty(projectSchema.properties?.status), ['eq', 'ne'])
  assert.deepEqual(operatorsForProperty(projectSchema.properties?.verified), ['eq', 'ne'])
  assert.deepEqual(operatorsForProperty(projectSchema.properties?.priority), ['eq', 'ne', 'gt', 'gte', 'lt', 'lte'])
  assert.deepEqual(operatorsForProperty(projectSchema.properties?.reviewed_on), ['eq', 'ne', 'gt', 'gte', 'lt', 'lte'])
})

test('relation presets adapt to the anchor entity from schema.yaml', () => {
  const forProject = relationPresetsFor(projectSchema, [], 'project').map((p) => p.id)
  assert.ok(forProject.includes('descendants'))
  assert.ok(forProject.includes('in:parent'))
  assert.ok(!forProject.includes('out:parent'))
  assert.ok(!forProject.includes('out:depends_on'))

  const forTask = relationPresetsFor(projectSchema, [], 'task').map((p) => p.id)
  assert.ok(forTask.includes('out:parent'))
  assert.ok(forTask.includes('out:depends_on'))
  assert.ok(forTask.includes('in:depends_on'))
})

test('relation mode builds "which tasks in Project Alpha are not done"', () => {
  const state = {
    ...emptyQueryState('', 'relation', 'projects/Alpha.md'),
    preset: 'descendants',
    nodeType: 'task',
    enrichAncestors: true,
    where: [{key: 'status', op: 'ne', value: 'done'}],
  }
  assert.equal(isQueryReady(state), true)
  const req = buildQueryRequest(state, projectSchema)
  assert.deepEqual(req, {
    mode: 'graph_only',
    limit: 100,
    include_entities: ['task'],
    where: {status: {ne: 'done'}},
    scope: {
      anchors: ['projects/Alpha.md'],
      direction: 'descendants',
    },
    enrich: {ancestors: true},
  })
})

test('relation mode builds directional outgoing/incoming schema relation queries', () => {
  const outState = {
    ...emptyQueryState('', 'relation', 'tasks/T1.md'),
    preset: 'out:depends_on',
    maxDepth: '2',
  }
  assert.deepEqual(buildQueryRequest(outState, projectSchema), {
    mode: 'graph_only',
    limit: 100,
    scope: {
      anchors: ['tasks/T1.md'],
      direction: 'outgoing',
      include_relations: ['depends_on'],
      max_depth: 2,
    },
  })

  const inState = {
    ...emptyQueryState('', 'relation', 'tasks/T2.md'),
    preset: 'in:depends_on',
  }
  assert.deepEqual(buildQueryRequest(inState, projectSchema), {
    mode: 'graph_only',
    limit: 100,
    scope: {
      anchors: ['tasks/T2.md'],
      direction: 'incoming',
      include_relations: ['depends_on'],
    },
  })
})

test('entity mode isolates from relation anchor and combines typed where + text search', () => {
  const state = {
    ...emptyQueryState('perf', 'entity', 'projects/Alpha.md'),
    textMode: 'hybrid',
    q: 'cache',
    nodeType: 'task',
    folder: 'tasks/',
    includeSuperseded: true,
    where: [
      {key: 'priority', op: 'gte', value: '3'},
      {key: 'priority', op: 'lte', value: '5'},
      {key: 'confidence', op: 'gt', value: '0.8'},
      {key: 'verified', op: 'eq', value: 'true'},
    ],
  }
  assert.equal(isQueryReady(state), true)
  assert.deepEqual(buildQueryRequest(state, projectSchema), {
    mode: 'hybrid',
    q: 'cache',
    limit: 100,
    include_entities: ['task'],
    tags: ['perf'],
    where: {
      priority: {gte: 3, lte: 5},
      confidence: {gt: 0.8},
      verified: true,
    },
    scope: {folder: 'tasks'},
    include_superseded: true,
  })
})

test('relation mode defaults empty anchor to vault root README.md when present', () => {
  const root = defaultRootAnchor([{path: 'projects/README.md'}, {path: 'README.md'}])
  assert.equal(root, 'README.md')

  const state = {
    ...emptyQueryState('', 'relation', ''),
    preset: 'descendants',
    nodeType: 'project',
  }
  assert.equal(isQueryReady(state), false)
  assert.equal(isQueryReady(state, root), true)
  assert.deepEqual(buildQueryRequest(state, projectSchema, root), {
    mode: 'graph_only',
    limit: 100,
    include_entities: ['project'],
    scope: {
      anchors: ['README.md'],
      direction: 'descendants',
    },
  })
})

test('scopedEntityOptions only lists entities present in scope with counts', () => {
  const all = ['attachment', 'book', 'project', 'sprint', 'task']
  assert.deepEqual(
    scopedEntityOptions(all, {task: 12, sprint: 4, book: 0}),
    [
      {entity: 'sprint', count: 4},
      {entity: 'task', count: 12},
    ]
  )
  assert.deepEqual(
    scopedEntityOptions(all, {project: 4}, 'task'),
    [
      {entity: 'project', count: 4},
      {entity: 'task', count: 0},
    ]
  )
  assert.deepEqual(
    scopedEntityOptions(['project', 'task']),
    [{entity: 'project'}, {entity: 'task'}]
  )
})

test('scopedPropertyOptions only lists present properties and prioritizes required_keys', () => {
  const all = ['confidence', 'priority', 'reviewed_on', 'status', 'verified']
  assert.deepEqual(
    scopedPropertyOptions(projectSchema, all, {priority: 12, status: 8, verified: 0}, 'task'),
    [
      {key: 'status', count: 8},
      {key: 'priority', count: 12},
    ]
  )
  assert.deepEqual(
    scopedPropertyOptions(projectSchema, all, {status: 8}, 'task', ['verified']),
    [
      {key: 'status', count: 8},
      {key: 'verified', count: 0},
    ]
  )
})

test('propertyRuleFor resolves entity-specific enums and merges union for unscoped queries', () => {
  const perEntitySchema = readSchema(`
properties:
  status:
    type: enum
    values: [draft, active, archived]
entities:
  - entity: project
    match: {path: "projects/**"}
    properties:
      status:
        type: enum
        values: [active, paused, archived]
  - entity: task
    match: {path: "tasks/**"}
    properties:
      status:
        type: enum
        values: [todo, in_progress, blocked, done]
      effort:
        type: enum
        values: [s, m, l]
`)
  assert.deepEqual(propertyRuleFor(perEntitySchema, 'status', 'task')?.values, ['todo', 'in_progress', 'blocked', 'done'])
  assert.deepEqual(propertyRuleFor(perEntitySchema, 'status', 'project')?.values, ['active', 'paused', 'archived'])
  assert.deepEqual(propertyRuleFor(perEntitySchema, 'status', 'note')?.values, ['draft', 'active', 'archived'])
  assert.deepEqual(propertyRuleFor(perEntitySchema, 'status', '')?.values, [
    'draft',
    'active',
    'archived',
    'paused',
    'todo',
    'in_progress',
    'blocked',
    'done',
  ])
  assert.deepEqual(allPropertyKeys(perEntitySchema), ['effort', 'status'])
})

test('folder_descendants preset queries the anchor directory via folder_tree', () => {
  const presets = relationPresetsFor(projectSchema, [], 'project', 'projects/dataLink/unifyQuery/README.md')
  assert.ok(presets.some((p) => p.id === 'folder_descendants'))
  assert.ok(!relationPresetsFor(projectSchema, [], 'moc', 'README.md').some((p) => p.id === 'folder_descendants'))

  const state = {
    ...emptyQueryState('', 'relation', 'projects/dataLink/unifyQuery/README.md'),
    preset: 'folder_descendants',
    nodeType: 'task',
  }
  assert.deepEqual(buildQueryRequest(state, projectSchema), {
    mode: 'graph_only',
    limit: 100,
    include_entities: ['task'],
    scope: {
      anchors: ['projects/dataLink/unifyQuery'],
      direction: 'descendants',
      tree_scope: 'folder_tree',
    },
  })
})

test('shared views hydrate into relation and entity query states', () => {
  const schemaWithViews = readSchema(`
properties:
  status: {type: enum, values: [todo, in_progress, done]}
  priority: {type: integer, min: 1, max: 5}
`)
  const {views} = parse(`
views:
  - name: 进行中的任务
    anchor: README.md
    direction: descendants
    entity: task
    where:
      status: in_progress
    ancestors: true
  - name: 高优任务
    entity: task
    where:
      priority: {gte: 4}
`)
  assert.equal(views?.length, 2)
  const relState = stateFromSchemaView(views[0])
  assert.equal(relState.kind, 'relation')
  assert.equal(relState.anchor, 'README.md')
  assert.equal(relState.preset, 'descendants')
  assert.equal(relState.nodeType, 'task')
  assert.equal(relState.enrichAncestors, true)
  assert.deepEqual(relState.where, [{key: 'status', op: 'eq', value: 'in_progress'}])

  const req = buildQueryRequest(relState, schemaWithViews)
  assert.deepEqual(req, {
    mode: 'graph_only',
    limit: 100,
    include_entities: ['task'],
    where: {status: 'in_progress'},
    scope: {anchors: ['README.md'], direction: 'descendants'},
    enrich: {ancestors: true},
  })

  const entityState = stateFromSchemaView(views[1])
  assert.equal(entityState.kind, 'entity')
  assert.deepEqual(entityState.where, [{key: 'priority', op: 'gte', value: '4'}])

  assert.deepEqual(
    viewsForCard(views, 'README.md').map((v) => v.name),
    ['进行中的任务', '高优任务']
  )
  assert.deepEqual(
    viewsForCard(views, 'projects/Other.md').map((v) => v.name),
    ['高优任务']
  )
})

test('shared view JSON preserves typed filters when reopened in Search', () => {
  const request = buildQueryRequest({
    ...emptyQueryState('perf', 'entity'),
    q: ' cache ', nodeType: 'task', folder: 'tasks/', includeSuperseded: true, enrichAncestors: true,
    where: [{key: 'priority', op: 'gte', value: '4'}, {key: 'verified', op: 'eq', value: 'false'}],
  }, projectSchema)
  const view = JSON.parse(JSON.stringify(sharedView('  Priority  ', request)))
  assert.deepEqual(view, {
    name: 'Priority', q: 'cache', entity: 'task', folder: 'tasks', tags: ['perf'],
    where: {priority: {gte: 4}, verified: false}, include_superseded: true, ancestors: true,
  })
  assert.deepEqual(buildQueryRequest(stateFromSchemaView(view), projectSchema), request)
})

test('共享视图保留方向、关系过滤及目录深度', () => {
  for (const direction of ['self', 'incoming', 'outgoing', 'neighbors', 'descendants', 'ancestors', 'siblings']) {
    const view = {name: '查询', anchor: 'A.md', direction, relation: 'parent', max_depth: 2}
    const state = stateFromSchemaView(view)
    const presets = relationPresetsFor(projectSchema, [], 'project', view.anchor, state.preset)
    assert.ok(presets.some(p => p.id === state.preset))
    const req = buildQueryRequest(state, projectSchema)
    assert.deepEqual(req.scope, {anchors: ['A.md'], direction, include_relations: ['parent'], max_depth: 2})
    assert.deepEqual(parse(stringify(sharedView('查询', req))), view)
  }
  const state = stateFromSchemaView({name: '目录', folder: 'docs', max_depth: 1}, 'README.md')
  assert.deepEqual(buildQueryRequest(state, projectSchema, 'README.md').scope, {folder: 'docs', max_depth: 1})
  assert.deepEqual(scopedEntityOptions(['note'], undefined, 'task'), [{entity: 'note'}, {entity: 'task', count: 0}])
})

test('项目任务目录和类别默认值取决于目标路径', () => {
  const schema = readSchema(`
entities:
  - entity: project
    match: {path: 'personal/**'}
    properties: {category: {type: string, default: personal}}
  - entity: project
    match: {path: 'company/**'}
    properties: {category: {type: string, default: company}}
  - entity: task
    match: {frontmatter: {key: kind, equals: task}}
relations:
  - {name: belongs_to, is_hierarchy: true, from: task, to: project}
`)
  for (const [path, category, dir] of [
    ['personal/demo/README.md', 'personal', 'personal/demo/tasks/'],
    ['company/demo.md', 'company', 'company/demo/tasks/'],
    ['README.md', undefined, 'tasks/'],
  ]) {
    assert.equal(projectTaskFolder(schema, path, 'project'), dir)
    assert.equal(propertyRuleFor(schema, 'category', 'project', path)?.default, category)
  }
  assert.equal(projectTaskFolder(schema, 'A.md', 'note'), '')
  assert.equal(projectTaskFolder(projectSchema, 'A.md', 'project'), '')
})
