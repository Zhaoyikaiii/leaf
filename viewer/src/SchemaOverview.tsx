import {tr} from './i18n.ts'
import {useEffect, useState} from 'react'
import {useMutation} from '@tanstack/react-query'
import {deleteSharedView, errorText, explainNoteSchema, inspectSchema} from './api'
import {useDesk} from './desk'
import {format, nodeTypeLabel, typeColor} from './globalTypes'
import {Icon} from './Icon'
import {Modal} from './Search'
import type {NoteSchemaExplanation, SchemaOverview as OverviewData, SchemaPropertyInfo} from './mygo'
import type {SchemaView} from './vault'

const PathRules = ({rules}: {rules?: string[]}) => rules?.length ? (
  <div className="schema-meta-line"><strong>{tr('命名与目录')}</strong>
    {rules.map(rule => <code key={rule} style={{overflowWrap: 'anywhere'}}>{rule}</code>)}
  </div>
) : null

const PropertySpec = ({prop}: {prop: SchemaPropertyInfo}) => (
  <div className="schema-prop-row">
    <div className="schema-prop-main">
      <code>{prop.name}</code><span className="schema-tag">{prop.type}</span>
      {prop.default && <span className="schema-muted">{tr('默认：{0}', prop.default)}</span>}
      {(prop.min != null || prop.max != null) && <span className="schema-muted">{tr('范围：{0} ~ {1}', prop.min ?? '−∞', prop.max ?? '+∞')}</span>}
    </div>
    {!!prop.values?.length && <div className="schema-enum-list">{prop.values.map((v) => <span className="schema-chip" key={v}>{v}</span>)}</div>}
    {prop.source && <small className="schema-source">{prop.source}</small>}
  </div>
)

export function SchemaOverview({explainPath = '', close, filterEntity, runView}: {
  explainPath?: string; close: () => void; filterEntity: (entity: string) => void; runView: (view: SchemaView) => void
}) {
  const {root, revision, refresh} = useDesk()
  const [tab, setTab] = useState<'entities' | 'fields' | 'views' | 'raw'>('entities')
  const [overview, setOverview] = useState<OverviewData | null>(null)
  const [explain, setExplain] = useState<NoteSchemaExplanation | null>(null)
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
      .then(([ov, ex]) => { if (!ctl.signal.aborted) { setOverview(ov); setExplain(ex) } })
      .catch((e) => { if (!ctl.signal.aborted) setError(errorText(e)) })
      .finally(() => { if (!ctl.signal.aborted) setLoading(false) })
    return () => ctl.abort()
  }, [root, revision, explainPath])

  const groups = new Map<string, number[]>()
  overview?.entities.forEach((r, i) => { const g = groups.get(r.entity); g ? g.push(i) : groups.set(r.entity, [i]) })
  const localCount = overview ? Math.max(0, overview.files.length - (overview.has_root_schema ? 1 : 0)) : 0

  return (
    <Modal title={tr('知识库结构')} close={close} className="vault-modal wide schema-modal">
      <div className="modal-head">
        <div><Icon name="layers" /><h2>{tr('知识库结构（Schema）')}</h2></div>
        <button type="button" className="icon-button" aria-label={tr('关闭')} onClick={close}><Icon name="close" /></button>
      </div>
      {loading && !overview ? <p className="schema-empty" role="status">{tr('正在解析知识库结构…')}</p>
        : error ? <p className="inline-error" role="alert">{error}</p>
        : (
          <div className="schema-body">
            {explain && (
              <section className="schema-explain-card">
                <div className="schema-explain-head">
                  <div><span className="schema-explain-kicker">{tr('当前笔记分类解释')}</span><strong>{explain.path}</strong></div>
                  <span className="schema-entity-pill"><i className="note-dot" style={{background: typeColor(explain.entity)}} />{nodeTypeLabel(explain.entity)}</span>
                </div>
                <p className="schema-explain-desc">
                  {explain.fallback ? explain.description : <>{tr('命中 ')}<code>{explain.source_file}</code>{explain.rule_index ? tr('（全库第 {0} 条规则）', explain.rule_index) : ''}{explain.description ? ` · ${explain.description}` : ''}</>}
                </p>
                {!!explain.matched_conditions?.length && <div className="schema-cond-list">{explain.matched_conditions.map((c, i) => <span className="schema-chip" key={i}>{c}</span>)}</div>}
                {!!explain.required_keys?.length && <p className="schema-meta-line"><strong>{tr('必填字段：')}</strong>{explain.required_keys.map((k) => <code key={k}>{k}</code>)}</p>}
                <PathRules rules={explain.path_rules}/>
                {!!explain.effective_properties?.length && (
                  <details className="schema-explain-details" open>
                    <summary>{tr('此笔记生效的强类型属性（{0}）', explain.effective_properties.length)}</summary>
                    <div className="schema-prop-list">{explain.effective_properties.map((p) => <PropertySpec key={p.name} prop={p} />)}</div>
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
            {overview && (
              <>
                <div className="schema-summary-grid">
                  <div className="schema-stat"><strong>{format(overview.files.length)}</strong><span>{tr('配置文件')}{localCount > 0 ? tr('（含 {0} 局部）', localCount) : overview.has_root_schema ? tr('（单根文件）') : tr('（默认）')}</span></div>
                  <div className="schema-stat"><strong>{format(groups.size)}</strong><span>{tr('实体类型（{0} 条规则）', format(overview.entities.length))}</span></div>
                  <div className="schema-stat"><strong>{format(overview.relations.length)}</strong><span>{tr('声明关系')}</span></div>
                  <div className="schema-stat"><strong>{format(overview.views.length)}</strong><span>{tr('快捷视图')}</span></div>
                  <div className="schema-stat" data-enforce={overview.enforce_lint}><strong>{overview.enforce_lint ? tr('严格护栏') : tr('宽松提示')}</strong><span>lint.enforce: {String(overview.enforce_lint)}</span></div>
                </div>
                <div className="query-kind-tabs schema-tabs" role="tablist" aria-label={tr('结构视图')}>
                  <button role="tab" aria-selected={tab === 'entities'} onClick={() => setTab('entities')}>{tr('实体规则 ({0})', overview.entities.length)}</button>
                  <button role="tab" aria-selected={tab === 'fields'} onClick={() => setTab('fields')}>{tr('属性与关系 ({0})', overview.properties.length + overview.relations.length)}</button>
                  <button role="tab" aria-selected={tab === 'views'} onClick={() => setTab('views')}>{tr('快捷视图 ({0})', overview.views.length)}</button>
                  <button role="tab" aria-selected={tab === 'raw'} onClick={() => setTab('raw')}>{tr('约定与源码')}</button>
                </div>
                {tab === 'entities' && (
                  <div className="schema-section">
                    {!overview.entities.length ? <p className="schema-empty">{tr('当前库未声明实体规则，全部 {0} 篇笔记默认归为通用笔记（note）。', format(overview.total_notes))}</p> : (
                      <>
                        <p className="schema-hint">{tr('规则按编号匹配，首条命中即生效。{0} 篇未命中规则，归为普通笔记。点击类型筛选画布，展开查看每条规则。', format(overview.fallback_note_count))}</p>
                        <div className="schema-card-list">
                          {Array.from(groups, ([entity, indices]) => (
                            <div className="schema-entity-card" key={entity}>
                              <button type="button" className="schema-entity-link" onClick={() => { filterEntity(entity); close() }} title={tr('在画布与侧栏中筛选 {0}', entity)}>
                                <i className="note-dot" style={{background: typeColor(entity)}} /><strong>{nodeTypeLabel(entity)}</strong><small>{tr('{0} 篇', format(overview.entity_counts[entity] || 0))}</small>
                              </button>
                              <details className="schema-explain-details" open={entity === explain?.entity}>
                                <summary>{tr('{0} 条分类规则', indices.length)}</summary>
                                {indices.map((idx) => {
                                  const e = overview.entities[idx]
                                  return (
                                    <div key={idx} className="schema-rule">
                                      <div className="schema-entity-head"><strong>{tr('第 {0} 条 · 命中 {1} 篇', idx + 1, format(e.note_count))}</strong><span className="schema-source">{e.source_file}</span></div>
                                      {e.description && <p className="schema-entity-desc">{e.description}</p>}
                                      <div className="schema-cond-list">{e.conditions.map((c, ci) => <span className="schema-chip" key={ci}>{c}</span>)}</div>
                                      {!!e.required_keys?.length && <p className="schema-meta-line"><span>{tr('必填字段：')}</span>{e.required_keys.map((k) => <code key={k}>{k}</code>)}</p>}
                                      <PathRules rules={e.path_rules}/>
                                      {!!e.properties?.length && <div className="schema-sub-props">{e.properties.map((p) => <PropertySpec key={p.name} prop={{...p, source: ''}} />)}</div>}
                                    </div>
                                  )
                                })}
                              </details>
                            </div>
                          ))}
                        </div>
                      </>
                    )}
                  </div>
                )}
                {tab === 'fields' && (
                  <div className="schema-section">
                    <h3>{tr('声明关系（{0}）', overview.relations.length)}</h3>
                    {!overview.relations.length ? <p className="schema-empty">{tr('未声明专用关系，所有双链默认记为 links_to。')}</p> : (
                      <div className="schema-card-list">
                        {overview.relations.map((r) => (
                          <div className="schema-entity-card" key={r.name}>
                            <div className="schema-entity-head">
                              <strong>{r.name}</strong>
                              <div className="schema-cond-list">
                                {r.is_hierarchy && <span className="schema-tag">{tr('层级')}</span>}
                                {r.acyclic && <span className="schema-tag">{tr('无环')}</span>}
                                {r.is_supersession && <span className="schema-tag accent">{tr('替代旧版')}</span>}
                                {r.tree_scope && <span className="schema-chip">scope: {r.tree_scope}</span>}
                              </div>
                            </div>
                            {r.description && <p className="schema-entity-desc">{r.description}</p>}
                            {(r.from?.length || r.to?.length) && <p className="schema-meta-line">{tr('方向：')}<code>{r.from?.length ? r.from.join(' / ') : '*'}</code> → <code>{r.to?.length ? r.to.join(' / ') : '*'}</code></p>}
                          </div>
                        ))}
                      </div>
                    )}
                    <h3>{tr('共享强类型属性（{0}）', overview.properties.length)}</h3>
                    {!overview.properties.length ? <p className="schema-empty">{tr('未声明共享属性。')}</p> : <div className="schema-prop-list">{overview.properties.map((p, i) => <PropertySpec key={`${p.source}:${p.name}:${i}`} prop={p} />)}</div>}
                    {!!overview.hierarchies.length && (
                      <>
                        <h3>{tr('层级提取规则（{0}）', overview.hierarchies.length)}</h3>
                        <div className="schema-cond-list">
                          {overview.hierarchies.map((h) => (
                            <span className="schema-chip" key={h.name}>{h.name} · {h.source === 'filesystem_path' ? tr('目录路径') : tr('缩进大纲')}{!h.enabled && tr('（已停用）')}{h.only_in_entities?.length ? ` (${h.only_in_entities.join(', ')})` : ''}</span>
                          ))}
                        </div>
                      </>
                    )}
                  </div>
                )}
                {tab === 'views' && (
                  <div className="schema-section">
                    {overview.views_error ? <p className="inline-error" role="alert">{overview.views_error}</p>
                      : !overview.views.length ? <p className="schema-empty">{tr('在搜索中设置条件，输入视图名称，然后点击「保存为共享视图」。')}</p>
                      : (
                        <div className="schema-card-list">
                          {overview.views.map((v) => (
                            <div className="schema-view-row" key={v.name}>
                              <div className="schema-entity-head">
                                <strong>{v.name}</strong>
                                <div className="flex-row">
                                  {confirmDelete === v.name ? (
                                    <>
                                      <button type="button" className="plain-button" disabled={remove.isPending} onClick={() => { remove.reset(); setConfirmDelete('') }}>{tr('取消')}</button>
                                      <button type="button" className="plain-button" disabled={remove.isPending} onClick={() => remove.mutate(v.name)}>{remove.isPending ? tr('处理中…') : tr('确认删除')}</button>
                                    </>
                                  ) : (
                                    <>
                                      <button type="button" className="plain-button" onClick={() => { close(); runView(v) }}>{tr('立即查询')}</button>
                                      <button type="button" className="icon-button" disabled={remove.isPending} aria-label={tr('删除共享视图「{0}」', v.name)} title={tr('删除共享视图「{0}」', v.name)}
                                        onClick={() => { remove.reset(); setConfirmDelete(v.name) }}><Icon name="trash" /></button>
                                    </>
                                  )}
                                </div>
                              </div>
                              {remove.isError && remove.variables === v.name && <p className="inline-error" role="alert">{errorText(remove.error)}</p>}
                              {v.description && <p className="schema-entity-desc">{v.description}</p>}
                              <div className="schema-cond-list">
                                {v.q && <span className="schema-chip">{tr('关键词「{0}」', v.q)}</span>}
                                {!!v.tags?.length && <span className="schema-chip">#{v.tags.join(' #')}</span>}
                                {v.anchor && <span className="schema-chip">{tr('起点：{0}', v.anchor)}</span>}
                                {v.direction && <span className="schema-chip">{tr('方向：{0}', v.direction)}</span>}
                                {v.relation && <span className="schema-chip">{tr('关系：{0}', v.relation)}</span>}
                                {v.entity && <span className="schema-chip">{tr('实体：{0}', v.entity)}</span>}
                                {v.folder && <span className="schema-chip">{tr('目录：{0}', v.folder)}</span>}
                                {Object.entries(v.where || {}).map(([k, val]) => <span className="schema-chip" key={k}>{k}: {typeof val === 'object' ? JSON.stringify(val) : String(val)}</span>)}
                              </div>
                            </div>
                          ))}
                        </div>
                      )}
                  </div>
                )}
                {tab === 'raw' && (
                  <div className="schema-section">
                    {!!overview.files.length && (
                      <>
                        <h3>{tr('配置文件清单（{0}）', overview.files.length)}</h3>
                        <div className="schema-file-list">{overview.files.map((f) => <div className="schema-file-row" key={f.path}><code>{f.path}</code><small>{tr('{0} 实体 · {1} 属性 · {2} 保留键', f.entity_count, f.prop_count, f.key_count)}</small></div>)}</div>
                      </>
                    )}
                    {!!overview.guidelines.length && (
                      <>
                        <h3>{tr('协作约定（Guidelines）')}</h3>
                        {overview.guidelines.map((g, i) => <div className="schema-guide-item" key={i}><small>{g.source_file}</small><p>{g.text}</p></div>)}
                      </>
                    )}
                    <h3>{tr('根目录 schema.yaml 原文')}</h3>
                    {overview.raw_root_yaml ? <pre className="schema-raw-yaml">{overview.raw_root_yaml}</pre> : <p className="schema-empty">{tr('根目录尚未创建 schema.yaml（当前使用内置默认配置）。')}</p>}
                  </div>
                )}
              </>
            )}
          </div>
        )}
    </Modal>
  )
}
