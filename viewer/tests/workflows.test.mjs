import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import test from 'node:test'
import {buildCron, buildTraces, buildWorkflowAIPrompt, clampWindowFrame, connect, defaultWindowFrame, describeCron, dragWindowFrame, duplicateFlow, extractTraceOutcome, fitView, formatUpcomingRun, freshID, hasTrigger, ids, isValidCron, layout, minWindowWidth, nextCronRuns, nodeHeight, nodeIssues, nodeWidth, parseAgentTrace, parseApprovalPrompt, parseSchedule, placeBlock, readDraft, removeNode, resizeWindowFrame, toFlow, writeDraft} from '../src/workflows.ts'

const sample = () => readDraft(readFileSync(new URL('../../examples/Workspace/.leaf/workflows.yaml', import.meta.url), 'utf8'))

test('traces order by latest activity, keep the original trigger, and link rule steps and cascades', () => {
  const root = {causation_id: 'a', id: 's1', workflow_id: 'start', depth: 0, path: 'I.md',
    trigger: 'status: new → draft', time: '2026-01-01T00:00:00Z', action: {id: 'create'}, status: 'applied'}
  const review = {...root, id: 's2', parent_id: 's1', action: {id: 'review'}, status: 'hint'}
  const child = {...root, id: 's3', parent_id: 's1', workflow_id: 'created', depth: 1, path: 'T.md',
    trigger: 'created', time: '2026-01-01T00:01:00Z', status: 'planned'}
  const records = Object.freeze([
    root, review, {...root, causation_id: 'b'}, child,
    {...child, id: 's4', parent_id: 's3', status: 'failed'}, {...child, id: 's5', parent_id: 's3', status: 'blocked'},
  ])
  const traces = buildTraces(records)
  assert.deepEqual(traces.map(t => t.causation_id), ['a', 'b'])
  const {roots, ...summary} = traces[0]
  assert.deepEqual(summary, {causation_id: 'a', path: 'I.md', trigger: root.trigger, time: root.time,
    total: 5, running: 0, applied: 1, hints: 1, planned: 1, failed: 1, blocked: 1})
  assert.deepEqual(roots.map(s => s.record), [root])
  assert.deepEqual(roots[0].children.map(s => s.record), [review, child])
  assert.deepEqual(roots[0].children[1].children.map(s => s.record.id), ['s4', 's5'])
  assert.deepEqual(traces[1].roots, [{record: records[2], children: []}])
})

test('traces keep orphans, self-links and cycles visible exactly once', () => {
  const links = [['a', 'missing'], ['b', 'c'], ['c', 'b'], ['d', 'd']]
  const [trace] = buildTraces(links.map(([id, parent_id]) => ({causation_id: 'one', id, parent_id})))
  const visit = span => [span.record.id, ...span.children.flatMap(visit)]
  assert.deepEqual(trace.roots.map(s => s.record.id), ['a', 'b', 'd'])
  assert.deepEqual(trace.roots.flatMap(visit), ['a', 'b', 'c', 'd'])
})

test('legacy records without span IDs remain separate roots and missing causes get unique keys', () => {
  assert.deepEqual(buildTraces([]), [])
  const traces = buildTraces([{causation_id: 'old'}, {causation_id: 'old'}, {causation_id: '', path: 'A.md'}, {path: 'B.md'}])
  assert.equal(new Set(traces.map(t => t.causation_id)).size, 3)
  assert.deepEqual(traces.map(t => t.path), ['B.md', 'A.md', undefined])
  assert.equal(traces[2].roots.length, 2)
})

test('round-trips example rules, branch wires, positions and the generated guard layout', () => {
  const draft = sample()
  const [start, finish] = draft.workflows
  assert.deepEqual(start.ui.positions.review, {x: 312, y: 170})
  assert.deepEqual(finish.ui.edges, [{from: 'trigger', to: 'guard'}, {from: 'guard', to: 'action-1'}])
  assert.equal(finish.actions[0].target_entity, 'project')
  assert.deepEqual(readDraft(writeDraft(draft)), draft)
  assert.equal(freshID('action', ids(finish)), 'action-2')
})

test('reconnects an input, rejects cycles and preserves other branches', () => {
  const [r, guarded] = sample().workflows
  r.ui.edges = connect(r, 'kickoff', 'review')
  assert.deepEqual(r.ui.edges, [{from: 'trigger', to: 'kickoff'}, {from: 'kickoff', to: 'review'}])
  assert.equal(connect(r, 'review', 'kickoff'), null)
  assert.equal(connect(r, 'review', 'review'), null)
  assert.equal(connect(r, 'kickoff', 'trigger'), null)
  assert.equal(connect(guarded, 'trigger', 'action-1'), null)
  const unguarded = removeNode(guarded, 'guard')
  assert.deepEqual(unguarded.ui.edges, [{from: 'trigger', to: 'action-1'}])
  assert.equal(unguarded.ui.positions.guard, undefined)
  const removed = removeNode(r, 'kickoff')
  assert.deepEqual(removed.ui.edges, [])
  assert.deepEqual(ids(removed), ['trigger', 'review'])
  assert.deepEqual(readDraft(writeDraft({workflows: [removed]})).workflows[0].ui.edges, [])
})

test('layout separates siblings and fits the entire diagram with negative coordinates', () => {
  const [r] = sample().workflows
  const positions = layout(r)
  assert.ok(positions.kickoff.y + nodeHeight < positions.review.y)
  assert.ok(positions.trigger.x + nodeWidth < positions.kickoff.x)
  positions.trigger.x = -240
  const cam = fitView(positions, 440, 380)
  for (const {x,y} of Object.values(positions)) {
    assert.ok(cam.x + x * cam.zoom >= 0)
    assert.ok(cam.x + (x + nodeWidth) * cam.zoom <= 440)
    assert.ok(cam.y + y * cam.zoom >= 0)
    assert.ok(cam.y + (y + nodeHeight) * cam.zoom <= 380)
  }
})

test('raw YAML mode rejects malformed documents and keeps explicit disconnections', () => {
  for (const empty of ['', '  \n  ']) assert.throws(() => readDraft(empty), /workflows/)
  for (const bad of ['---\n[]', 'workflows: [', 'workflows: [null]', 'workflows: [{id: a, actions: []}]']) assert.throws(() => readDraft(bad))
  const flow = toFlow({trigger: {entity:'note'}, actions:[{type:'agent_prompt'}], ui:{edges:[]}})
  assert.deepEqual(flow.ui.edges, [])
})

test('raw YAML requires mappings for the layout and positions', () => {
  for (const bad of ['bad', '[]', 'null', 'false']) {
    for (const ui of [bad, `{positions: ${bad}}`]) {
      const source = `workflows: [{id: a, trigger: {entity: note}, actions: [{type: agent_prompt, prompt: test}], ui: ${ui}}]`
      assert.throws(() => readDraft(source), source)
    }
  }
})

test('raw YAML rejects unknown action types and duplicate or reserved node IDs', () => {
  for (const actions of [
    '{type: unknown}',
    '{type: agent_prompt, prompt: test, id: trigger}',
    '{type: agent_prompt, prompt: test, id: guard}',
    '{type: agent_prompt, prompt: test, id: copy}, {type: exec, command: test, id: copy}',
    '{type: agent_prompt, prompt: test}, {type: exec, command: test, id: action-1}',
  ]) {
    const source = `workflows: [{id: a, trigger: {entity: note}, actions: [${actions}]}]`
    assert.throws(() => readDraft(source), source)
  }
})

test('palette additions preserve manual positions and avoid stacking siblings', () => {
  const [r] = sample().workflows
  r.ui.edges.push({from: 'trigger', to: 'extra'})
  const positions = placeBlock(r, 'extra')
  assert.deepEqual(positions.kickoff, r.ui.positions.kickoff)
  assert.ok(positions.extra.y > positions.review.y + nodeHeight)
  const dropped = placeBlock(r, 'extra', {x: -100, y: -24})
  assert.deepEqual(dropped.extra, {x: -100, y: -24})
})

test('nodeIssues flags disconnected nodes and incomplete guard or action fields', () => {
  const [r, guarded] = sample().workflows
  assert.deepEqual(nodeIssues(r), {})
  const disconnected = removeNode(r, 'kickoff')
  disconnected.ui.edges = []
  assert.ok(nodeIssues(disconnected).review?.length)
  guarded.guard = {type: 'all_siblings', field: 'status', value: ''}
  assert.equal(nodeIssues(guarded).guard?.length, 2)
  r.actions[1] = {id: 'review', type: 'agent_prompt', prompt: '   '}
  assert.equal(nodeIssues(r).review?.length, 1)
})

test('duplicateFlow deep-clones rule with a fresh id and independent layout', () => {
  const draft = sample()
  const copy = duplicateFlow(draft.workflows[0], draft.workflows.map(w => w.id))
  assert.notEqual(copy.id, draft.workflows[0].id)
  assert.equal(copy.id, 'project-kickoff-1')
  copy.actions[0].properties.status = 'done'
  copy.ui.positions.trigger.x = 999
  assert.equal(draft.workflows[0].actions[0].properties.status, 'todo')
  assert.equal(draft.workflows[0].ui.positions.trigger.x, 36)
})

test('floating window frame supports centering, Herdr right-inset docking, dragging and 8-edge resizing', () => {
  const docked = defaultWindowFrame(1440, 900, 480)
  assert.ok(docked.x + docked.w <= 1440 - 480)
  const clamped = clampWindowFrame({x: 1300, y: 800, w: 900, h: 700}, 1200, 800)
  assert.ok(clamped.x >= 8 && clamped.x + clamped.w <= 1192)
  assert.ok(clamped.y >= 8 && clamped.y + clamped.h <= 792)
  const dragged = dragWindowFrame({x: 100, y: 100, w: 600, h: 500}, 50, -300, 1200, 800)
  assert.equal(dragged.y, 6)
  const shrunkLeft = resizeWindowFrame({x: 200, y: 100, w: 600, h: 500}, 'w', 400, 0, 1200, 800)
  assert.equal(shrunkLeft.w, minWindowWidth)
  assert.equal(shrunkLeft.x + shrunkLeft.w, 800)
  const grownSE = resizeWindowFrame({x: 200, y: 100, w: 600, h: 500}, 'se', 100, 80, 1200, 800)
  assert.deepEqual(grownSE, {x: 200, y: 100, w: 700, h: 580})
})

test('buildWorkflowAIPrompt includes schema summary, focused workflow and MCP guidance', () => {
  const [flow] = sample().workflows
  const prompt = buildWorkflowAIPrompt({
    root: '/vault',
    schema: {
      entities: [{entity: 'project'}, {entity: 'task'}],
      relations: [{name: 'belongs_to', from: 'task', to: 'project'}],
      properties: {status: {type: 'enum', values: ['todo', 'done']}},
    },
    flow,
  })
  assert.match(prompt, /project, task, note/)
  assert.match(prompt, /belongs_to \(task -> project\)/)
  assert.match(prompt, /status: \[todo, done\]/)
  assert.match(prompt, /project-kickoff/)
  assert.match(prompt, /save_workflows/)
})

test('schedule workflows round-trip cron expressions and validate agent dispatch fields', () => {
  assert.equal(isValidCron('0 9 * * 1-5'), true)
  assert.equal(isValidCron('*/15 * * * *'), true)
  assert.equal(isValidCron('61 9 * * *'), false)
  assert.equal(isValidCron('0 9 * *'), false)
  const yaml = `workflows:
  - id: daily-agent
    name: 每日汇报
    trigger: {type: schedule, cron: "0 9 * * 1-5"}
    actions:
      - id: dispatch
        type: agent_prompt
        machine: workspace
        agent: claude
        cwd: /data/work
        prompt: "汇总 {{date}}"
`
  const draft = readDraft(yaml)
  const [flow] = draft.workflows
  assert.equal(hasTrigger(flow), true)
  assert.deepEqual(ids(flow), ['trigger', 'dispatch'])
  assert.deepEqual(nodeIssues(flow), {})
  flow.actions[0].agent = ''
  assert.ok(nodeIssues(flow).dispatch?.length === 1)
  flow.trigger.cron = 'bad'
  assert.ok(nodeIssues(flow).trigger?.length === 1)
  const now = new Date(2026, 11, 15, 10, 50, 0)
  const upcoming = formatUpcomingRun(new Date(2026, 11, 15, 12, 0, 0).toISOString(), now)
  assert.equal(upcoming?.clock, '今天 12:00')
  assert.match(upcoming?.relative || '', /1.*10/)
})

test('visual schedule helpers round-trip interval, daily, weekly, monthly crons and preview upcoming runs', () => {
  assert.deepEqual(parseSchedule('0 */4 * * *'), {mode: 'interval', unit: 'hour', every: 4, minute: 0})
  assert.equal(buildCron({mode: 'interval', unit: 'hour', every: 4, minute: 0}), '0 */4 * * *')
  assert.equal(describeCron('0 */4 * * *'), '每 4 小时')

  assert.deepEqual(parseSchedule('*/15 * * * *'), {mode: 'interval', unit: 'minute', every: 15, minute: 0})
  assert.equal(buildCron({mode: 'interval', unit: 'minute', every: 15, minute: 0}), '*/15 * * * *')
  assert.equal(describeCron('*/15 * * * *'), '每 15 分钟')

  assert.deepEqual(parseSchedule('30 9 * * *'), {mode: 'daily', hour: 9, minute: 30})
  assert.equal(buildCron({mode: 'daily', hour: 9, minute: 30}), '30 9 * * *')
  assert.equal(describeCron('30 9 * * *'), '每天 09:30')

  assert.deepEqual(parseSchedule('0 9 * * 1-5'), {mode: 'weekly', days: [1, 2, 3, 4, 5], hour: 9, minute: 0})
  assert.equal(buildCron({mode: 'weekly', days: [1, 2, 3, 4, 5], hour: 9, minute: 0}), '0 9 * * 1-5')
  assert.equal(describeCron('0 9 * * 1-5'), '工作日 09:00')
  assert.equal(describeCron('0 18 * * 1,3,5'), '每周一、三、五 18:00')

  assert.deepEqual(parseSchedule('15 10 1 * *'), {mode: 'monthly', day: 1, hour: 10, minute: 15})
  assert.equal(buildCron({mode: 'monthly', day: 1, hour: 10, minute: 15}), '15 10 1 * *')
  assert.equal(describeCron('15 10 1 * *'), '每月 1 日 10:15')

  assert.deepEqual(parseSchedule('0 9,18 * * *'), {mode: 'custom', raw: '0 9,18 * * *'})

  const base = new Date(2026, 11, 15, 10, 50, 0)
  const runs = nextCronRuns('0 */4 * * *', 3, base)
  assert.equal(runs.length, 3)
  assert.deepEqual(runs.map(d => d.getHours()), [12, 16, 20])
})

test('parseApprovalPrompt extracts command and folder-trust details cleanly', () => {
  const cmdPrompt = `
Command
────────────────────────
Requesting permission for:
   ls -la /root/.gemini/

Run this command?
> 1. Yes, run command
  2. Yes, and always allow
`
  const cmd = parseApprovalPrompt(cmdPrompt)
  assert.equal(cmd.kind, 'command')
  assert.equal(cmd.subject, 'ls -la /root/.gemini/')
  assert.equal(cmd.selected, '1. Yes, run command')

  const trustPrompt = `
Accessing workspace:
/data/workspace

Do you trust the contents of this project?
> Yes, I trust this folder
  No, exit
`
  const trust = parseApprovalPrompt(trustPrompt)
  assert.equal(trust.kind, 'trust')
  assert.equal(trust.subject, '/data/workspace')
  assert.equal(trust.selected, 'Yes, I trust this folder')
})

test('parseAgentTrace strips CLI banner & echoed prompt and builds a structured step tree', () => {
  const sample = `
      ▄▀▀▄        Antigravity CLI 1.5.31
     ▀▀▀▀▀▀       user@example.com
────────────────────────────────────────
> [定时巡检 2026-12-15 14:32] 请自动巡检本人在 GitHub 上的全部相关 PR...

  1. 动态收集待检查 PR 列表...

○ Thought for 45.0s (Review status shows approval from reviewer.)
● Ran 4 commands (+3 · ls /tmp · gh search prs --author=@me)
● Explored 1 file (query_vault.json)
● Called 1 MCP tool (theforest/query_vault)

  定时巡检摘要（2026-12-15 14:32）
  所有 3 个 OPEN PR 均无新增未处理评论。

────────────────────────────────────────
>
? for shortcuts    Gemini 4 Neon · high
`
  const nodes = parseAgentTrace(sample)
  assert.deepEqual(nodes.map(n => n.kind), ['thought', 'command', 'file', 'mcp', 'result'])
  assert.equal(nodes[0].meta, '45.0s')
  assert.equal(nodes[1].children?.length, 3)
  assert.equal(nodes[2].children?.[0], 'query_vault.json')
  assert.equal(nodes[3].meta, 'theforest/query_vault')
  assert.match(nodes[4].detail || '', /定时巡检摘要/)
  assert.doesNotMatch(nodes[4].detail || '', /for shortcuts|动态收集待检查/)

  const okOutcome = extractTraceOutcome({status: 'applied', output: sample})
  assert.equal(okOutcome.verdict, 'ok')
  assert.equal(okOutcome.badge, '巡检正常')
  assert.equal(okOutcome.stepsCount, 4)
  assert.match(okOutcome.headline, /3 个 OPEN PR|定时巡检摘要/)

  const warnOutcome = extractTraceOutcome({
    status: 'applied',
    output: '● Ran 2 commands (gh search prs)\n\n• 阻塞提示：theforest MCP 鉴权失败\n结论：3 个 PR 均无新增评论，但建议排查 MCP 鉴权问题。',
  })
  assert.equal(warnOutcome.verdict, 'attention')
  assert.match(warnOutcome.headline, /3 个 PR/)
  assert.equal(warnOutcome.highlights.length, 1)

  // While booting, an echoed user prompt without any agent response must NOT be shown as a result node.
  const bootingPrompt = '[定时巡检 2026-12-15 14:52] 请自动巡检本人在 GitHub 上的全部相关 PR\n1. 动态收集待检查 PR 列表\n2. 分类处理'
  const bootingScreen = `
      ▄▀▀▄        Antigravity CLI 1.5.31
────────────────────────────────────────
> [定时巡检 2026-12-15 14:52] 请自动巡检本人在 GitHub 上的全部相关 PR

  1. 动态收集待检查 PR 列表
  2. 分类处理
`
  assert.deepEqual(parseAgentTrace(bootingScreen, bootingPrompt), [])
  // Pure banner-only screen (before any prompt or agent output) must also return [].
  assert.deepEqual(parseAgentTrace('      ▄▀▀▄        Antigravity CLI 1.5.31\n     ▀▀▀▀▀▀       /data/workspace\n────────────────────────\n>\n────────────────────────\n? for shortcuts'), [])

  // Live Braille-spinner thinking lines should parse into a concise '思考中' thought node with full text in detail (never overflowing as a giant title).
  const liveSpinner = `
      ▄▀▀▄        Antigravity CLI 1.5.31
────────────────────────────────────────
> [定时巡检] 检查 PR

⠋ The environment rules mandate routing all vault interactions through a dedicated service endpoint rather than direct file edits. 4s
`
  const liveNodes = parseAgentTrace(liveSpinner, '[定时巡检] 检查 PR')
  assert.equal(liveNodes.length, 1)
  assert.equal(liveNodes[0].kind, 'thought')
  assert.equal(liveNodes[0].title, '思考中')
  assert.equal(liveNodes[0].meta, '4s')
  assert.match(liveNodes[0].detail || '', /dedicated service endpoint/)

  const liveOutcome = extractTraceOutcome({status: 'running', output: liveSpinner, action: {prompt: '[定时巡检] 检查 PR'}})
  assert.equal(liveOutcome.headline, '思考中 · 4s')
})

test('workflow record entity target round-trips through YAML and duplicateFlow', () => {
  const yaml = `workflows:
  - id: pr-check
    name: PR Check
    trigger:
      type: schedule
      cron: "0 */4 * * *"
    record:
      note: projects/company/unify-query/README.md
      relation: belongs_to
      folder: projects/company/unify-query/runs
    actions:
      - id: run
        type: agent_prompt
        agent: agy
        model: gemini-4-neon-high
        prompt: "Check PRs"
`
  const draft = readDraft(yaml)
  assert.equal(draft.workflows[0].record?.note, 'projects/company/unify-query/README.md')
  assert.equal(draft.workflows[0].record?.relation, 'belongs_to')
  assert.equal(draft.workflows[0].actions[0].model, 'gemini-4-neon-high')
  const roundTripped = readDraft(writeDraft(draft))
  assert.deepEqual(roundTripped.workflows[0].record, draft.workflows[0].record)
  assert.equal(roundTripped.workflows[0].actions[0].model, 'gemini-4-neon-high')
  const copy = duplicateFlow(draft.workflows[0], ['pr-check'])
  assert.deepEqual(copy.record, draft.workflows[0].record)
  assert.notEqual(copy.record, draft.workflows[0].record)
  assert.equal(copy.actions[0].model, 'gemini-4-neon-high')

  // Specifying model without agent should be flagged by nodeIssues.
  const noAgent = {...draft.workflows[0], actions: [{...draft.workflows[0].actions[0], agent: undefined, model: 'gpt-5.4'}]}
  assert.ok(nodeIssues(noAgent).run?.length)
})
