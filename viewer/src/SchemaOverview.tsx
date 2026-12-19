import {tr} from './i18n.ts'
import {useEffect, useMemo, useState} from 'react'
import {useMutation} from '@tanstack/react-query'
import {deleteSharedView, errorText, explainNoteSchema, inspectSchema} from './api'
import {useDesk} from './desk'
import {format, nodeTypeLabel, typeColor} from './globalTypes'
import {Icon} from './Icon'
import {SchemaGraph, type SchemaSelection} from './SchemaGraph'
import {WILDCARD_ID} from './schemaGraphLayout'
import type {
  NoteSchemaExplanation,
  SchemaConstraintInfo,
  SchemaEntityInfo,
  SchemaLayoutInfo,
  SchemaNamingInfo,
  SchemaOverview as OverviewData,
  SchemaPropertyInfo,
} from './mygo'
import type {SchemaView} from './vault'

function NamingSpec({naming, pathsSince}: {naming?: SchemaNamingInfo; pathsSince?: string}) {
  if (!naming && !pathsSince) return null
  const rows = [
    naming?.filename && [tr('入口文件名'), naming.filename],
    naming?.filename_regex && [tr('文件名正则'), naming.filename_regex],
    naming?.parent_dir_regex && [tr('父目录正则'), naming.parent_dir_regex],
    naming?.unique_parent_prefix_regex && [tr('同级唯一前缀'), naming.unique_parent_prefix_regex],
    pathsSince && [tr('历史基线提交'), pathsSince.slice(0, 10)],
  ].filter(Boolean) as [string, string][]
  if (!rows.length) return null
  return (
    <div className="schema-rule-block">
      <div className="schema-block-title">{tr('命名规则')}</div>
      <dl className="schema-kv-grid">
        {rows.map(([label, value]) => (
          <div className="schema-kv-row" key={label}>
            <dt>{label}</dt>
            <dd><code>{value}</code></dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

function LayoutSpec({layout, entryFilename}: {layout?: SchemaLayoutInfo; entryFilename?: string}) {
  if (!layout) return null
  const items: {name: string; badge: string; accent?: boolean; muted?: boolean}[] = []
  if (entryFilename) items.push({name: entryFilename, badge: tr('必填入口'), accent: true})
  for (const f of layout.optional_files ?? []) items.push({name: f, badge: tr('可选笔记')})
  for (const d of layout.allowed_directories ?? []) items.push({name: d + '/', badge: tr('允许子目录')})
  items.push({
    name: tr('其他同级笔记'),
    badge: layout.allow_extra_files ? tr('允许') : tr('禁止'),
    muted: !layout.allow_extra_files,
  })
  return (
    <div className="schema-rule-block">
      <div className="schema-block-title">{tr('目录结构规则')}</div>
      <div className="schema-tree">
        <div className="schema-tree-root">
          <code>{layout.directories || tr('入口所在目录')}</code>
        </div>
        <ul>
          {items.map((item, i) => (
            <li key={`${item.name}-${i}`} data-muted={item.muted || undefined}>
              <span className="schema-tree-branch" aria-hidden="true">{i === items.length - 1 ? '└─' : '├─'}</span>
              <code>{item.name}</code>
              <span className={`schema-tag${item.accent ? ' accent' : ''}`}>{item.badge}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}

function ConstraintList({constraints, title}: {constraints?: SchemaConstraintInfo[]; title?: string}) {
  if (!constraints?.length) return null
  return (
    <div className="schema-rule-block">
      {title && <div className="schema-block-title">{title}</div>}
      <div className="schema-constraint-list">
        {constraints.map((c, idx) => (
          <div className="schema-constraint-row" key={idx}>
            <div className="schema-constraint-line">
              <span className="schema-tag">{tr('条件')}</span>
              {Object.entries(c.when).map(([k, v]) => (
                <code key={k}>{k} = {v}</code>
              ))}
            </div>
            {!!c.require?.length && (
              <div className="schema-constraint-line">
                <span className="schema-tag accent">{tr('必填')}</span>
                {c.require.map(k => <code key={k}>{k}</code>)}
              </div>
            )}
            {!!c.forbid?.length && (
              <div className="schema-constraint-line">
                <span className="schema-tag danger">{tr('禁止')}</span>
                {c.forbid.map(k => <code key={k}>{k}</code>)}
              </div>
            )}
            {c.message && <p className="schema-constraint-msg">{c.message}</p>}
            {c.source && <small className="schema-source">{c.source}</small>}
          </div>
        ))}
      </div>
    </div>
  )
}

function TransitionFlow({transitions}: {transitions?: Record<string, string[]>}) {
  if (!transitions) return null
  const entries = Object.entries(transitions)
  if (!entries.length) return null
  return (
    <div className="schema-transitions">
      {entries.map(([from, nexts]) => (
        <div className="schema-transition-row" key={from}>
          <span className="schema-chip">{from}</span>
          <span className="schema-transition-arrow" aria-hidden="true">→</span>
          {nexts.length ? nexts.map(to => <span className="schema-chip" key={to}>{to}</span>)
            : <span className="schema-muted">{tr('终态（不可再切换）')}</span>}
        </div>
      ))}
    </div>
  )
}

function PropertySpec({prop}: {prop: SchemaPropertyInfo}) {
  return (
    <div className="schema-prop-row">
      <div className="schema-prop-main">
        <code>{prop.name}</code>
        <span className="schema-tag">{prop.type}</span>
        {prop.unique && <span className="schema-tag accent">{tr('唯一')}</span>}
        {prop.default && <span className="schema-muted">{tr('默认：{0}', prop.default)}</span>}
        {(prop.min != null || prop.max != null) && (
          <span className="schema-muted">{tr('范围：{0} ~ {1}', prop.min ?? '−∞', prop.max ?? '+∞')}</span>
        )}
      </div>
      {!!prop.values?.length && (
        <div className="schema-enum-list">
          {prop.values.map((v) => <span className="schema-chip" key={v}>{v}</span>)}
        </div>
      )}
      <TransitionFlow transitions={prop.transitions} />
      {prop.source && <small className="schema-source">{prop.source}</small>}
    </div>
  )
}

function EntityRuleDetails({rule, index}: {rule: SchemaEntityInfo; index: number}) {
  return (
    <div className="schema-rule">
      <div className="schema-entity-head">
        <strong>{tr('第 {0} 条 · 命中 {1} 篇', index + 1, format(rule.note_count))}</strong>
        <span className="schema-source">{rule.source_file}</span>
      </div>
      {rule.description && <p className="schema-entity-desc">{rule.description}</p>}
      {!!rule.conditions.length && (
        <div className="schema-cond-list">
          {rule.conditions.map((c, ci) => <span className="schema-chip" key={ci}>{c}</span>)}
        </div>
      )}
      {!!rule.required_keys?.length && (
        <p className="schema-meta-line">
          <strong>{tr('必填字段：')}</strong>
          {rule.required_keys.map(k => <code key={k}>{k}</code>)}
        </p>
      )}
      {!!rule.required_headings?.length && (
        <p className="schema-meta-line">
          <strong>{tr('必填标题：')}</strong>
          {rule.required_headings.map(h => <code key={h}>## {h}</code>)}
        </p>
      )}
      {!!rule.protected_blocks?.length && (
        <p className="schema-meta-line">
          <strong>{tr('受保护区块：')}</strong>
          {rule.protected_blocks.map(b => <code key={b}>{b}</code>)}
        </p>
      )}
      <NamingSpec naming={rule.naming} pathsSince={rule.paths_since} />
      <LayoutSpec layout={rule.layout} entryFilename={rule.naming?.filename} />
      <ConstraintList constraints={rule.constraints} title={tr('实体条件约束')} />
      {!!rule.properties?.length && (
        <div className="schema-rule-block">
          <div className="schema-block-title">{tr('实体专属属性')}</div>
          <div className="schema-sub-props">
            {rule.properties.map(p => <PropertySpec key={p.name} prop={{...p, source: ''}} />)}
          </div>
        </div>
      )}
    </div>
  )
}

export function SchemaOverview({explainPath = '', close, filterEntity, filterFolder, runView}: {
  explainPath?: string; close: () => void; filterEntity: (entity: string) => void; filterFolder?: (folder: string) => void; runView: (view: SchemaView) => void
}) {
  const {root, revision, refresh} = useDesk()
  const [tab, setTab] = useState<'graph' | 'entities' | 'fields' | 'views' | 'raw'>('graph')
  const [overview, setOverview] = useState<OverviewData | null>(null)
  const [explain, setExplain] = useState<NoteSchemaExplanation | null>(null)
  const [selection, setSelection] = useState<SchemaSelection>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [confirmDelete, setConfirmDelete] = useState('')
  const remove = useMutation({
    networkMode: 'always',
    mutationFn: (name: string) => deleteSharedView(root, name),
    onSuccess: (views) => {
      setOverview(current => current && {...current, views})
      setConfirmDelete('')
      refresh()
    },
  })

  useEffect(() => {
    if (!root) return
    const ctl = new AbortController()
    setLoading(true); setError('')
    Promise.all([inspectSchema(root, ctl.signal), explainPath ? explainNoteSchema(root, explainPath, ctl.signal) : Promise.resolve(null)])
      .then(([ov, ex]) => {
        if (ctl.signal.aborted) return
        setOverview(ov)
        setExplain(ex)
        if (ex) setSelection({kind: 'entity', id: ex.entity})
        else setSelection(prev => {
          const declared = ov.entities.length > 0 || ov.relations.length > 0
          if (!declared) {
            const folders = Object.entries(ov.folder_counts || {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
            if (prev?.kind === 'entity' && prev.isFolder && prev.id in (ov.folder_counts || {})) return prev
            return folders[0] ? {kind: 'entity', id: folders[0][0], isFolder: true} : null
          }
          if (prev?.kind === 'entity' && !prev.isFolder && (ov.entities.some(e => e.entity === prev.id) || prev.id in ov.entity_counts)) return prev
          const first = ov.entities[0]?.entity ?? Object.keys(ov.entity_counts)[0]
          return first ? {kind: 'entity', id: first} : null
        })
      })
      .catch((e) => { if (!ctl.signal.aborted) setError(errorText(e)) })
      .finally(() => { if (!ctl.signal.aborted) setLoading(false) })
    return () => ctl.abort()
  }, [root, revision, explainPath])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (document.querySelector('dialog[open]')) return
      e.preventDefault()
      close()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [close])

  const groups = useMemo(() => {
    const map = new Map<string, number[]>()
    overview?.entities.forEach((r, i) => {
      const g = map.get(r.entity)
      if (g) g.push(i)
      else map.set(r.entity, [i])
    })
    return map
  }, [overview])

  const localCount = overview ? Math.max(0, overview.files.length - (overview.has_root_schema ? 1 : 0)) : 0
  const hasSchemaStructure = !!overview && (overview.entities.length > 0 || overview.relations.length > 0)
  const selectedEntity = selection?.kind === 'entity' ? selection.id : null
  const selectedIsFolder = selection?.kind === 'entity' && !!selection.isFolder
  const selectedEntityRules = useMemo(
    () => (selectedEntity && !selectedIsFolder && overview ? (groups.get(selectedEntity) ?? []).map(i => ({rule: overview.entities[i], index: i})) : []),
    [selectedEntity, selectedIsFolder, overview, groups],
  )
  const selectedEntityRelations = useMemo(() => {
    if (!selectedEntity || selectedIsFolder || !overview || selectedEntity === WILDCARD_ID) return {out: [], in: []}
    const out = overview.relations.filter(r => !r.from?.length || r.from.includes(selectedEntity))
    const incoming = overview.relations.filter(r => !r.to?.length || r.to.includes(selectedEntity))
    return {out, in: incoming}
  }, [selectedEntity, selectedIsFolder, overview])
  const selectedFolderRelations = useMemo(() => {
    if (!selectedEntity || !selectedIsFolder || !overview) return {out: [], in: []}
    const edges = overview.folder_edges ?? []
    return {
      out: edges.filter(e => e.from === selectedEntity && e.to !== selectedEntity),
      in: edges.filter(e => e.to === selectedEntity && e.from !== selectedEntity),
    }
  }, [selectedEntity, selectedIsFolder, overview])
  const formatEndpoint = (id: string, isFolder = !hasSchemaStructure) => {
    if (id === WILDCARD_ID) return tr('任意实体 (*)')
    if (isFolder) return id === '.' ? tr('根目录') : id + '/'
    return nodeTypeLabel(id)
  }

  return (
    <section className="schema-workspace" aria-label={tr('知识库结构')}>
      <header className="schema-workspace-head">
        <div className="schema-workspace-title">
          <Icon name="layers" />
          <h2>{tr('知识库结构（Schema）')}</h2>
          {overview && (
            <div className="schema-head-stats">
              <span>{tr('{0} 实体', format(groups.size || Object.keys(overview.entity_counts).length))}</span>
              <span>{tr('{0} 声明关系', format(overview.relations.length))}</span>
              <span>{tr('{0} 快捷视图', format(overview.views.length))}</span>
              <span className="schema-enforce-pill" data-enforce={overview.enforce_lint}>
                {overview.enforce_lint ? tr('严格护栏') : tr('宽松提示')}
              </span>
            </div>
          )}
        </div>
        <div className="schema-workspace-actions">
          {overview && (
            <div className="query-kind-tabs schema-tabs" role="tablist" aria-label={tr('结构视图')}>
              <button role="tab" aria-selected={tab === 'graph'} onClick={() => setTab('graph')}>{tr('关系图')}</button>
              <button role="tab" aria-selected={tab === 'entities'} onClick={() => setTab('entities')}>{tr('实体与规则 ({0})', overview.entities.length)}</button>
              <button role="tab" aria-selected={tab === 'fields'} onClick={() => setTab('fields')}>{tr('属性与关系 ({0})', overview.properties.length + overview.relations.length)}</button>
              <button role="tab" aria-selected={tab === 'views'} onClick={() => setTab('views')}>{tr('快捷视图 ({0})', overview.views.length)}</button>
              <button role="tab" aria-selected={tab === 'raw'} onClick={() => setTab('raw')}>{tr('约定与源码')}</button>
            </div>
          )}
          <button type="button" className="plain-button schema-close-btn" onClick={close}>
            <span>{tr('返回画布')}</span>
            <kbd>Esc</kbd>
          </button>
        </div>
      </header>

      {loading && !overview ? (
        <p className="schema-empty schema-workspace-empty" role="status">{tr('正在解析知识库结构…')}</p>
      ) : error ? (
        <p className="inline-error schema-workspace-empty" role="alert">{error}</p>
      ) : overview && (
        <div className="schema-workspace-body" data-tab={tab}>
          {tab === 'graph' && (
            <div className="schema-graph-split">
              <SchemaGraph overview={overview} selection={selection} onSelect={setSelection} />
              <aside className="schema-inspector" aria-label={tr('规则检查器')}>
                {explain && (!selectedEntity || selectedEntity === explain.entity) && (
                  <section className="schema-explain-card">
                    <div className="schema-explain-head">
                      <div>
                        <span className="schema-explain-kicker">{tr('当前笔记分类解释')}</span>
                        <strong>{explain.path}</strong>
                      </div>
                      <span className="schema-entity-pill">
                        <i className="note-dot" style={{background: typeColor(explain.entity)}} />
                        {nodeTypeLabel(explain.entity)}
                      </span>
                    </div>
                    <p className="schema-explain-desc">
                      {explain.fallback ? explain.description : (
                        <>
                          {tr('命中 ')}<code>{explain.source_file}</code>
                          {explain.rule_index ? tr('（全库第 {0} 条规则）', explain.rule_index) : ''}
                          {explain.description ? ` · ${explain.description}` : ''}
                        </>
                      )}
                    </p>
                    {!!explain.matched_conditions?.length && (
                      <div className="schema-cond-list">{explain.matched_conditions.map((c, i) => <span className="schema-chip" key={i}>{c}</span>)}</div>
                    )}
                    <NamingSpec naming={explain.naming} pathsSince={explain.paths_since} />
                    <LayoutSpec layout={explain.layout} entryFilename={explain.naming?.filename} />
                    <ConstraintList constraints={explain.constraints} title={tr('生效条件约束')} />
                    {!!explain.effective_properties?.length && (
                      <details className="schema-explain-details">
                        <summary>{tr('此笔记生效的强类型属性（{0}）', explain.effective_properties.length)}</summary>
                        <div className="schema-prop-list">{explain.effective_properties.map(p => <PropertySpec key={p.name} prop={p} />)}</div>
                      </details>
                    )}
                    {!!explain.guidelines?.length && (
                      <details className="schema-explain-details">
                        <summary>{tr('适用的协作约定（{0}）', explain.guidelines.length)}</summary>
                        {explain.guidelines.map((g, i) => <div className="schema-guide-item" key={i}><small>{g.source_file}</small><p>{g.text}</p></div>)}
                      </details>
                    )}
                  </section>
                )}

                {selection?.kind === 'entity' ? (
                  <div className="schema-inspector-content">
                    <div className="schema-inspector-head">
                      <div className="schema-inspector-title">
                        {selection.isFolder ? <Icon name="folder" /> : <i className="note-dot" style={{background: selection.id === WILDCARD_ID ? 'var(--muted)' : typeColor(selection.id)}} />}
                        <h3>{formatEndpoint(selection.id, !!selection.isFolder)}</h3>
                        {selection.id !== WILDCARD_ID && (
                          <small>{tr('{0} 篇', format(selection.isFolder ? (overview.folder_counts?.[selection.id] || 0) : (overview.entity_counts[selection.id] || 0)))}</small>
                        )}
                      </div>
                      {selection.id !== WILDCARD_ID && (
                        selection.isFolder ? (
                          filterFolder && (
                            <button type="button" className="plain-button" onClick={() => { filterFolder(selection.id === '.' ? '' : selection.id + '/'); close() }}>
                              {tr('在画布筛选')}
                            </button>
                          )
                        ) : (
                          <button type="button" className="plain-button" onClick={() => { filterEntity(selection.id); close() }}>
                            {tr('在画布筛选')}
                          </button>
                        )
                      )}
                    </div>

                    {selection.isFolder ? (
                      <>
                        <p className="schema-hint">
                          {tr('当前库尚未创建 schema.yaml，全部 {0} 篇笔记使用内置默认规则。', format(overview.total_notes))}
                        </p>
                        {!!overview.folder_subdirs?.[selection.id]?.length && (
                          <div className="schema-rule-block">
                            <div className="schema-block-title">{tr('子目录')}</div>
                            <div className="schema-cond-list">
                              {overview.folder_subdirs[selection.id].map(sub => <code key={sub}>{sub}</code>)}
                            </div>
                          </div>
                        )}
                        {(!!selectedFolderRelations.out.length || !!selectedFolderRelations.in.length) && (
                          <div className="schema-rule-block">
                            <div className="schema-block-title">{tr('关联关系')}</div>
                            <div className="schema-rel-chips">
                              {selectedFolderRelations.out.map(e => (
                                <button type="button" className="schema-rel-item schema-rel-btn" key={`out:${e.to}:${e.relation}`} onClick={() => setSelection({kind: 'entity', id: e.to, isFolder: true})}>
                                  <span className="schema-tag">{tr('出向')}</span>
                                  <code>{e.relation}</code>
                                  <span className="schema-muted">→ {formatEndpoint(e.to, true)}</span>
                                  <small>{format(e.count)}</small>
                                </button>
                              ))}
                              {selectedFolderRelations.in.map(e => (
                                <button type="button" className="schema-rel-item schema-rel-btn" key={`in:${e.from}:${e.relation}`} onClick={() => setSelection({kind: 'entity', id: e.from, isFolder: true})}>
                                  <span className="schema-tag">{tr('入向')}</span>
                                  <code>{e.relation}</code>
                                  <span className="schema-muted">← {formatEndpoint(e.from, true)}</span>
                                  <small>{format(e.count)}</small>
                                </button>
                              ))}
                            </div>
                          </div>
                        )}
                      </>
                    ) : selection.id === WILDCARD_ID ? (
                      <p className="schema-hint">{tr('表示未限定来源或目标类型的通用关系端点，可连接库内任意实体笔记。')}</p>
                    ) : !selectedEntityRules.length ? (
                      <p className="schema-hint">
                        {overview.has_root_schema
                          ? tr('此类型暂无显式分类规则，归为默认通用笔记（note）。')
                          : tr('当前库尚未创建 schema.yaml，全部 {0} 篇笔记使用内置默认规则。', format(overview.total_notes))}
                      </p>
                    ) : (
                      selectedEntityRules.map(({rule, index}) => <EntityRuleDetails key={index} rule={rule} index={index} />)
                    )}

                    {(!!selectedEntityRelations.out.length || !!selectedEntityRelations.in.length) && (
                      <div className="schema-rule-block">
                        <div className="schema-block-title">{tr('关联关系')}</div>
                        <div className="schema-rel-chips">
                          {selectedEntityRelations.out.map(r => (
                            <div className="schema-rel-item" key={'out:' + r.name}>
                              <span className="schema-tag">{tr('出向')}</span>
                              <code>{r.name}</code>
                              <span className="schema-muted">→ {r.to?.length ? r.to.join(' / ') : '*'}</span>
                              {!!overview.relation_counts?.[r.name] && <small>{format(overview.relation_counts[r.name])}</small>}
                            </div>
                          ))}
                          {selectedEntityRelations.in.map(r => (
                            <div className="schema-rel-item" key={'in:' + r.name}>
                              <span className="schema-tag">{tr('入向')}</span>
                              <code>{r.name}</code>
                              <span className="schema-muted">← {r.from?.length ? r.from.join(' / ') : '*'}</span>
                              {!!overview.relation_counts?.[r.name] && <small>{format(overview.relation_counts[r.name])}</small>}
                            </div>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                ) : selection?.kind === 'edge' ? (
                  <div className="schema-inspector-content">
                    <div className="schema-inspector-head">
                      <div className="schema-inspector-title">
                        <h3><code>{selection.edge.relation}</code></h3>
                        <span className={`schema-tag${selection.edge.declared ? ' accent' : ''}`}>
                          {selection.edge.declared ? tr('声明关系') : tr('实际链接')}
                        </span>
                      </div>
                    </div>
                    <p className="schema-meta-line">
                      <strong>{tr('方向：')}</strong>
                      <button type="button" className="text-button" onClick={() => setSelection({kind: 'entity', id: selection.edge.from, isFolder: !hasSchemaStructure})}>
                        {formatEndpoint(selection.edge.from)}
                      </button>
                      <span>→</span>
                      <button type="button" className="text-button" onClick={() => setSelection({kind: 'entity', id: selection.edge.to, isFolder: !hasSchemaStructure})}>
                        {formatEndpoint(selection.edge.to)}
                      </button>
                    </p>
                    <p className="schema-meta-line">
                      <strong>{tr('当前库内连线数：')}</strong>
                      <code>{format(selection.edge.count)}</code>
                    </p>
                    {selection.edge.description && <p className="schema-entity-desc">{selection.edge.description}</p>}
                    <div className="schema-cond-list">
                      {selection.edge.isHierarchy && <span className="schema-tag accent">{tr('层级关系')}</span>}
                      {selection.edge.acyclic && <span className="schema-tag">{tr('无环约束')}</span>}
                      {selection.edge.isSupersession && <span className="schema-tag accent">{tr('替代旧版')}</span>}
                      {selection.edge.exclusiveGroup && <span className="schema-chip">{tr('互斥组：{0}', selection.edge.exclusiveGroup)}</span>}
                      {selection.edge.treeScope && <span className="schema-chip">scope: {selection.edge.treeScope}</span>}
                    </div>
                  </div>
                ) : (
                  <div className="schema-inspector-content">
                    <div className="schema-summary-grid">
                      <div className="schema-stat"><strong>{format(overview.files.length)}</strong><span>{tr('配置文件')}{localCount > 0 ? tr('（含 {0} 局部）', localCount) : overview.has_root_schema ? tr('（单根文件）') : tr('（默认）')}</span></div>
                      <div className="schema-stat"><strong>{format(overview.total_notes)}</strong><span>{tr('索引笔记')}</span></div>
                      <div className="schema-stat"><strong>{format(overview.relations.length)}</strong><span>{tr('声明关系')}</span></div>
                      <div className="schema-stat"><strong>{format(overview.properties.length)}</strong><span>{tr('共享属性')}</span></div>
                    </div>
                    <p className="schema-hint">{tr('点击左侧图谱中的任意实体节点或关系连线，即可查看其命名规则、目录结构、必填字段与约束。')}</p>
                    <ConstraintList constraints={overview.constraints} title={tr('全局与目录约束')} />
                  </div>
                )}
              </aside>
            </div>
          )}

          {tab !== 'graph' && (
            <div className="schema-body schema-tab-scroll">
              <div className="schema-summary-grid">
                <div className="schema-stat"><strong>{format(overview.files.length)}</strong><span>{tr('配置文件')}{localCount > 0 ? tr('（含 {0} 局部）', localCount) : overview.has_root_schema ? tr('（单根文件）') : tr('（默认）')}</span></div>
                <div className="schema-stat"><strong>{format(groups.size)}</strong><span>{tr('实体类型（{0} 条规则）', format(overview.entities.length))}</span></div>
                <div className="schema-stat"><strong>{format(overview.relations.length)}</strong><span>{tr('声明关系')}</span></div>
                <div className="schema-stat"><strong>{format(overview.views.length)}</strong><span>{tr('快捷视图')}</span></div>
                <div className="schema-stat" data-enforce={overview.enforce_lint}><strong>{overview.enforce_lint ? tr('严格护栏') : tr('宽松提示')}</strong><span>lint.enforce: {String(overview.enforce_lint)}</span></div>
              </div>

              {tab === 'entities' && (
                <div className="schema-section">
                  {!overview.entities.length ? (
                    <p className="schema-empty">{tr('当前库未声明实体规则，全部 {0} 篇笔记默认归为通用笔记（note）。', format(overview.total_notes))}</p>
                  ) : (
                    <>
                      <p className="schema-hint">{tr('规则按编号匹配，首条命中即生效。{0} 篇未命中规则，归为普通笔记。点击类型筛选画布，展开查看每条规则。', format(overview.fallback_note_count))}</p>
                      <div className="schema-card-list">
                        {Array.from(groups, ([entity, indices]) => (
                          <div className="schema-entity-card" key={entity}>
                            <button type="button" className="schema-entity-link" onClick={() => { filterEntity(entity); close() }} title={tr('在画布与侧栏中筛选 {0}', entity)}>
                              <i className="note-dot" style={{background: typeColor(entity)}} />
                              <strong>{nodeTypeLabel(entity)}</strong>
                              <small>{tr('{0} 篇', format(overview.entity_counts[entity] || 0))}</small>
                            </button>
                            <details className="schema-explain-details" open>
                              <summary>{tr('{0} 条分类规则', indices.length)}</summary>
                              {indices.map(idx => <EntityRuleDetails key={idx} rule={overview.entities[idx]} index={idx} />)}
                            </details>
                          </div>
                        ))}
                      </div>
                    </>
                  )}
                  <ConstraintList constraints={overview.constraints} title={tr('全局与目录约束')} />
                </div>
              )}

              {tab === 'fields' && (
                <div className="schema-section">
                  <h3>{tr('声明关系（{0}）', overview.relations.length)}</h3>
                  {!overview.relations.length ? (
                    <p className="schema-empty">{tr('未声明专用关系，所有双链默认记为 links_to。')}</p>
                  ) : (
                    <div className="schema-card-list">
                      {overview.relations.map((r) => (
                        <div className="schema-entity-card" key={r.name}>
                          <div className="schema-entity-head">
                            <strong><code>{r.name}</code></strong>
                            <div className="schema-cond-list">
                              {!!overview.relation_counts?.[r.name] && <span className="schema-chip">{tr('{0} 条', format(overview.relation_counts[r.name]))}</span>}
                              {r.is_hierarchy && <span className="schema-tag">{tr('层级')}</span>}
                              {r.acyclic && <span className="schema-tag">{tr('无环')}</span>}
                              {r.is_supersession && <span className="schema-tag accent">{tr('替代旧版')}</span>}
                              {r.exclusive_group && <span className="schema-chip">{tr('互斥组：{0}', r.exclusive_group)}</span>}
                              {r.tree_scope && <span className="schema-chip">scope: {r.tree_scope}</span>}
                            </div>
                          </div>
                          {r.description && <p className="schema-entity-desc">{r.description}</p>}
                          {(r.from?.length || r.to?.length) && (
                            <p className="schema-meta-line">
                              {tr('方向：')}
                              <code>{r.from?.length ? r.from.join(' / ') : '*'}</code> → <code>{r.to?.length ? r.to.join(' / ') : '*'}</code>
                            </p>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                  <h3>{tr('共享强类型属性（{0}）', overview.properties.length)}</h3>
                  {!overview.properties.length ? (
                    <p className="schema-empty">{tr('未声明共享属性。')}</p>
                  ) : (
                    <div className="schema-prop-list">
                      {overview.properties.map((p, i) => <PropertySpec key={`${p.source}:${p.name}:${i}`} prop={p} />)}
                    </div>
                  )}
                  {!!overview.constraints?.length && <ConstraintList constraints={overview.constraints} title={tr('全局与目录约束')} />}
                  {!!overview.hierarchies.length && (
                    <>
                      <h3>{tr('层级提取规则（{0}）', overview.hierarchies.length)}</h3>
                      <div className="schema-cond-list">
                        {overview.hierarchies.map((h) => (
                          <span className="schema-chip" key={h.name}>
                            {h.name} · {h.source === 'filesystem_path' ? tr('目录路径') : tr('缩进大纲')}
                            {!h.enabled && tr('（已停用）')}
                            {h.only_in_entities?.length ? ` (${h.only_in_entities.join(', ')})` : ''}
                          </span>
                        ))}
                      </div>
                    </>
                  )}
                </div>
              )}

              {tab === 'views' && (
                <div className="schema-section">
                  {remove.isError && <p className="inline-error" role="alert">{errorText(remove.error)}</p>}
                  {overview.views_error ? (
                    <p className="inline-error" role="alert">{overview.views_error}</p>
                  ) : !overview.views.length ? (
                    <p className="schema-empty">{tr('在搜索中设置条件，输入视图名称，然后点击「保存为共享视图」。')}</p>
                  ) : (
                    <div className="schema-card-list">
                      {overview.views.map((v) => {
                        const confirming = confirmDelete === v.name, deleting = remove.isPending && remove.variables === v.name
                        return (
                          <div className="schema-view-row" key={v.name}>
                            <div className="schema-entity-head">
                              <strong>{v.name}</strong>
                              <div className="flex-row">
                                <button type="button" className="plain-button" disabled={remove.isPending} onClick={() => { close(); runView(v) }}>{tr('立即查询')}</button>
                                {confirming ? (
                                  <>
                                    <button type="button" className="plain-button" disabled={remove.isPending} onClick={() => { remove.reset(); setConfirmDelete('') }}>{tr('取消')}</button>
                                    <button type="button" className="primary-button" disabled={remove.isPending} onClick={() => remove.mutate(v.name)}>{deleting ? tr('处理中…') : tr('确认删除')}</button>
                                  </>
                                ) : (
                                  <button type="button" className="text-button" aria-label={tr('删除共享视图「{0}」', v.name)} disabled={remove.isPending} onClick={() => { remove.reset(); setConfirmDelete(v.name) }}>{tr('移除')}</button>
                                )}
                              </div>
                            </div>
                            {v.description && <p className="schema-entity-desc">{v.description}</p>}
                            <div className="schema-cond-list">
                              {v.q && <span className="schema-chip">{tr('关键词「{0}」', v.q)}</span>}
                              {v.anchor && <span className="schema-chip">{tr('起点：{0}', v.anchor)}</span>}
                              {v.direction && <span className="schema-chip">{tr('方向：{0}', v.direction)}</span>}
                              {v.relation && <span className="schema-chip">{tr('关系：{0}', v.relation)}</span>}
                              {v.entity && <span className="schema-chip">{tr('实体：{0}', v.entity)}</span>}
                              {v.folder && <span className="schema-chip">{tr('目录：{0}', v.folder)}</span>}
                              {Object.entries(v.where || {}).map(([k, val]) => (
                                <span className="schema-chip" key={k}>{k}: {typeof val === 'object' ? JSON.stringify(val) : String(val)}</span>
                              ))}
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  )}
                </div>
              )}

              {tab === 'raw' && (
                <div className="schema-section">
                  {!!overview.files.length && (
                    <>
                      <h3>{tr('配置文件清单（{0}）', overview.files.length)}</h3>
                      <div className="schema-file-list">
                        {overview.files.map((f) => (
                          <div className="schema-file-row" key={f.path}>
                            <code>{f.path}</code>
                            <small>{tr('{0} 实体 · {1} 属性 · {2} 保留键', f.entity_count, f.prop_count, f.key_count)}</small>
                          </div>
                        ))}
                      </div>
                    </>
                  )}
                  {!!overview.ignore_paths?.length && (
                    <div className="schema-rule-block">
                      <div className="schema-block-title">{tr('忽略路径（ignore.paths）')}</div>
                      <div className="schema-cond-list">
                        {overview.ignore_paths.map(p => <code key={p}>{p}</code>)}
                      </div>
                    </div>
                  )}
                  {!!overview.guidelines.length && (
                    <>
                      <h3>{tr('协作约定（Guidelines）')}</h3>
                      {overview.guidelines.map((g, i) => (
                        <div className="schema-guide-item" key={i}>
                          <small>{g.source_file}</small>
                          <p>{g.text}</p>
                        </div>
                      ))}
                    </>
                  )}
                  <h3>{tr('根目录 schema.yaml 原文')}</h3>
                  {overview.raw_root_yaml
                    ? <pre className="schema-raw-yaml">{overview.raw_root_yaml}</pre>
                    : <p className="schema-empty">{tr('根目录尚未创建 schema.yaml（当前使用内置默认配置）。')}</p>}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  )
}
