import test from 'node:test'
import assert from 'node:assert/strict'
import {canDistribute, distributeRules, hasOverride, inheritedRule, scopeKey, updateRule} from '../src/capabilities.ts'

test('MCP and Skill saves and resets preserve the other tab and provider settings', () => {
  const initial = {default_provider: 'herdr:codex', providers: {'herdr:codex': {args: ['custom']}}}
  const mcp = {agent: 'codex', mcp: 'only', servers: ['docs'], tools: {docs: ['list']}}
  const skills = {agent: 'codex', skills: 'except', skill_names: ['deploy']}
  const first = updateRule(initial, 'mcp', mcp)
  const second = updateRule(first, 'skill', skills)
  assert.deepEqual(second.capabilities[0].tools, mcp.tools)
  assert.deepEqual(second.capabilities[0].skill_names, skills.skill_names)
  assert.deepEqual(second.providers, initial.providers)
  const cleared = updateRule(second, 'mcp', {agent: 'codex'})
  assert.equal(cleared.capabilities[0].mcp, undefined)
  assert.equal(cleared.capabilities[0].skills, 'except')
  assert.deepEqual(updateRule(cleared, 'skill', {agent: 'codex'}).capabilities, [])
  assert.deepEqual(updateRule(second, 'skill', {agent: 'codex'}).capabilities[0].servers, ['docs'])
})

test('each tab inherits its closest policy within a vault or workflow', () => {
  const rules = [{workspace: 'metadata', skills: 'off'}, {agent: 'codex', mcp: 'only', servers: ['docs']},
    {root: 'a', group: 'g', mcp: 'default'}, {root: 'b', group: 'g', skills: 'only'}]
  const group = inheritedRule(rules, {root: 'a', group: 'g', agent: 'codex'})
  assert.equal(group.skills, 'off')
  assert.equal(group.mcp, 'default')
  assert.equal(group.servers, undefined)
  assert.equal(group.workspace, 'metadata')
  const node = inheritedRule(rules, {root: 'a', workflow: 'w', node: 'n', agent: 'codex'})
  assert.deepEqual(node.servers, ['docs'])
  assert.equal(node.skills, 'off')
})


test('distributing skills updates selected targets only and deleting one restores inheritance', () => {
  const source = {agent: 'codex', skills: 'except', skill_names: ['draft']}
  const a = {root: 'one', group: 'work', agent: 'codex'}
  const b = {root: 'one', group: 'work', agent: 'claude'}
  const c = {...a, root: 'two', skills: 'off'}
  const config = {capabilities: [source, {...a, mcp: 'only', servers: ['git'], skills: 'off'}, c], proxy: 'test'}
  const next = distributeRules(config, 'skill', source, [a, b])
  const read = (cfg, target) => cfg.capabilities.find(r => scopeKey(r) === scopeKey(target))
  assert.equal(config.capabilities[1].skills, 'off')
  assert.equal(next.proxy, 'test')
  assert.deepEqual(read(next, a).skill_names, ['draft'])
  assert.equal(read(next, b).skills, 'except')
  assert.deepEqual(read(next, c), c)
  const cleared = updateRule(next, 'skill', a)
  assert.equal(hasOverride('skill', read(cleared, a)), false)
  assert.deepEqual(read(cleared, a).servers, ['git'])
  assert.equal(read(cleared, b).skills, 'except')
  assert.equal(inheritedRule(cleared.capabilities, a).skills, 'except')
  assert.equal(updateRule(cleared, 'skill', b).capabilities.length, 3)
})

test('MCP distribution respects group grants and leaves omitted settings alone', () => {
  const a = {root: 'one', group: 'a'}, b = {root: 'one', group: 'b'}
  const target = {...b, agent: 'codex'}
  const source = {...a, workspace: 'metadata', mcp: 'only', servers: ['docs']}
  const config = {capabilities: [source, {...b, workspace: 'off', skills: 'only', skill_names: ['write']}]}
  const next = distributeRules(config, 'mcp', source, [b, target])
  assert.equal(next.capabilities[1].workspace, 'metadata')
  assert.deepEqual(next.capabilities[1].skill_names, ['write'])
  assert.equal(next.capabilities[2].workspace, undefined)
  assert.deepEqual(next.capabilities[2].servers, ['docs'])
  const grants = distributeRules(next, 'mcp', {...a, workspace: 'off'}, [b])
  assert.deepEqual(grants.capabilities.at(-1).servers, ['docs'])
  const servers = distributeRules(grants, 'mcp', {agent: 'claude', mcp: 'only', servers: []}, [b])
  assert.equal(servers.capabilities.at(-1).workspace, 'off')
  assert.deepEqual(servers.capabilities.at(-1).servers, [])
})

test('incompatible targets never silently broaden the source policy', () => {
  const source = {agent: 'codex', mcp: 'only', servers: ['docs'], tools: {docs: ['lookup']}}
  const valid = {root: 'one', group: 'work', agent: 'codex'}
  assert.deepEqual(distributeRules({}, 'mcp', source, [valid]).capabilities[0].tools, source.tools)
  assert.equal(canDistribute('mcp', source, source), false)
  assert.equal(canDistribute('mcp', source, {}), false)
  assert.equal(canDistribute('mcp', {workspace: 'off'}, valid), false)
  assert.equal(canDistribute('skill', {skills: 'off'}, {agent: 'agy'}), false)
  assert.equal(canDistribute('skill', source, valid), false)
  assert.throws(() => distributeRules({}, 'mcp', source, [valid, {agent: 'claude'}]))
})
