import type {CapabilityRule, Config} from './mygo.ts'

export type Scope = Pick<CapabilityRule, 'root' | 'group' | 'agent' | 'workflow' | 'node'>
export const scopeKey = (s: Scope) => JSON.stringify([s.root || '', s.group || '', s.agent || '', s.workflow || '', s.node || ''])

export type Kind = 'mcp' | 'skill'

export function updateRule(config: Config, kind: Kind, draft: CapabilityRule): Config {
  const {root, group, agent, workflow, node, skills, skill_names, workspace, mcp, servers, tools} = draft
  const scope = {root, group, agent, workflow, node}
  const current = config.capabilities?.find(r => scopeKey(r) === scopeKey(scope))
  const patch = kind === 'mcp' ? {workspace, mcp, servers, tools} : {skills, skill_names}
  const rule = {...current, ...scope, ...patch}
  const capabilities = (config.capabilities || []).filter(r => scopeKey(r) !== scopeKey(rule))
  if (rule.workspace || rule.mcp || rule.skills) capabilities.push(rule)
  return {...config, capabilities}
}

export const hasOverride = (kind: Kind, rule?: CapabilityRule) =>
  !!(kind === 'mcp' ? rule?.workspace || rule?.mcp : rule?.skills)

export function canDistribute(kind: Kind, source: CapabilityRule, target: Scope) {
  if (!hasOverride(kind, source) || scopeKey(source) === scopeKey(target) || target.workflow || target.node) return false
  if (target.group && !target.root || target.root && !target.group) return false
  if (kind === 'skill') return !target.agent || ['codex', 'claude'].includes(target.agent)
  if (target.agent && (!source.mcp || !['codex', 'claude', 'agy'].includes(target.agent))) return false
  return !Object.keys(source.tools || {}).length || target.agent === 'codex'
}

// Copy only fields expressly configured at the source. An agent never changes
// a workspace grant, which is shared by all clients in a shell.
export function distributeRules(config: Config, kind: Kind, source: CapabilityRule, targets: Scope[]) {
  let next = config
  for (const target of targets) {
    if (!canDistribute(kind, source, target)) throw new Error('Incompatible configuration target')
    const current = next.capabilities?.find(r => scopeKey(r) === scopeKey(target))
    const copy = kind === 'skill'
      ? {skills: source.skills, skill_names: source.skill_names}
      : {
          workspace: target.agent ? undefined : source.workspace || current?.workspace,
          ...(source.mcp ? {mcp: source.mcp, servers: source.servers, tools: source.tools}
            : {mcp: current?.mcp, servers: current?.servers, tools: current?.tools}),
        }
    next = updateRule(next, kind, {...target, ...copy})
  }
  return next
}

export function inheritedRule(rules: CapabilityRule[], scope: Scope) {
  const {root, group, agent} = scope
  const parents: Scope[] = [{}, {agent}, ...(group ? [{root, group}] : [])]
  const result: CapabilityRule = {}
  for (const parent of parents) {
    if (scopeKey(scope) === scopeKey(parent)) continue
    const found = rules.find(r => scopeKey(r) === scopeKey(parent))
    if (found?.workspace) result.workspace = found.workspace
    if (found?.mcp) Object.assign(result, {mcp: found.mcp, servers: found.servers, tools: found.tools})
    if (found?.skills) Object.assign(result, {skills: found.skills, skill_names: found.skill_names})
  }
  return result
}

