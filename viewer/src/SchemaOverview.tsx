import {useEffect, useState} from 'react'
import {errorText, explainNoteSchema, inspectSchema} from './api'
import {useDesk} from './desk'
import {format, nodeTypeLabel, typeColor} from './globalTypes'
import {Icon} from './Icon'
import {Modal} from './Search'
import type {NoteSchemaExplanation, SchemaOverview as OverviewData, SchemaPropertyInfo} from './mygo'
import type {SchemaView} from './vault'
import './schemaOverview.css'

type Section = 'entities' | 'fields' | 'views' | 'raw'

function PropertySpec({prop}: {prop: SchemaPropertyInfo}) {
  return (
    <div className="schema-prop-row">
      <div className="schema-prop-main">
        <code>{prop.name}</code>
        <span className="schema-tag">{prop.type}</span>
        {prop.default && <span className="schema-muted">默认：{prop.default}</span>}
        {(prop.min != null || prop.max != null) && (
          <span className="schema-muted">
            范围：{prop.min ?? '−∞'} ~ {prop.max ?? '+∞'}
          </span>
        )}
      </div>
      {!!prop.values?.length && (
        <div className="schema-enum-list">
          {prop.values.map((v) => (
            <span className="schema-chip" key={v}>
              {v}
            </span>
          ))}
        </div>
      )}
      {prop.source && <small className="schema-source">{prop.source}</small>}
    </div>
  )
}

export function SchemaOverview({
  explainPath = '',
  close,
  filterEntity,
  runView,
}: {
  explainPath?: string
  close: () => void
  filterEntity: (entity: string) => void
  runView: (view: SchemaView) => void
}) {
  const {root, revision} = useDesk()
  const [tab, setTab] = useState<Section>('entities')
  const [overview, setOverview] = useState<OverviewData | null>(null)
  const [explain, setExplain] = useState<NoteSchemaExplanation | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    if (!root) return
    const ctl = new AbortController()
    setLoading(true)
    setError('')
    Promise.all([
      inspectSchema(root, ctl.signal),
      explainPath ? explainNoteSchema(root, explainPath, ctl.signal) : Promise.resolve(null),
    ])
      .then(([ov, ex]) => {
        if (ctl.signal.aborted) return
        setOverview(ov)
        setExplain(ex)
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorText(e))
      })
      .finally(() => {
        if (!ctl.signal.aborted) setLoading(false)
      })
    return () => ctl.abort()
  }, [root, revision, explainPath])

  const groups = new Map<string, number[]>()
  overview?.entities.forEach((rule, index) => {
    const group = groups.get(rule.entity)
    if (group) group.push(index)
    else groups.set(rule.entity, [index])
  })

  const localCount = overview ? Math.max(0, overview.files.length - (overview.has_root_schema ? 1 : 0)) : 0

  return (
    <Modal title="知识库结构" close={close} className="vault-modal wide schema-modal">
      <div className="modal-head">
        <div>
          <Icon name="layers" />
          <h2>知识库结构（Schema）</h2>
        </div>
        <button type="button" className="icon-button" aria-label="关闭" onClick={close}>
          <Icon name="close" />
        </button>
      </div>

      {loading && !overview ? (
        <p className="schema-empty" role="status">
          正在解析知识库结构…
        </p>
      ) : error ? (
        <p className="inline-error" role="alert">
          {error}
        </p>
      ) : (
        <div className="schema-body">
          {explain && (
            <section className="schema-explain-card">
              <div className="schema-explain-head">
                <div>
                  <span className="schema-explain-kicker">当前笔记分类解释</span>
                  <strong>{explain.path}</strong>
                </div>
                <span className="schema-entity-pill">
                  <i className="note-dot" style={{background: typeColor(explain.entity)}} />
                  {nodeTypeLabel(explain.entity)}
                </span>
              </div>
              <p className="schema-explain-desc">
                {explain.fallback ? (
                  explain.description
                ) : (
                  <>
                    命中 <code>{explain.source_file}</code>
                    {explain.rule_index ? `（全库第 ${explain.rule_index} 条规则）` : ''}
                    {explain.description ? ` · ${explain.description}` : ''}
                  </>
                )}
              </p>
              {!!explain.matched_conditions?.length && (
                <div className="schema-cond-list">
                  {explain.matched_conditions.map((c, i) => (
                    <span className="schema-chip" key={i}>
                      {c}
                    </span>
                  ))}
                </div>
              )}
              {!!explain.required_keys?.length && (
                <p className="schema-meta-line">
                  <strong>必填字段：</strong>
                  {explain.required_keys.map((k) => (
                    <code key={k}>{k}</code>
                  ))}
                </p>
              )}
              {!!explain.effective_properties?.length && (
                <details className="schema-explain-details" open>
                  <summary>此笔记生效的强类型属性（{explain.effective_properties.length}）</summary>
                  <div className="schema-prop-list">
                    {explain.effective_properties.map((p) => (
                      <PropertySpec key={p.name} prop={p} />
                    ))}
                  </div>
                </details>
              )}
              {!!explain.guidelines?.length && (
                <details className="schema-explain-details">
                  <summary>适用的协作约定（{explain.guidelines.length}）</summary>
                  {explain.guidelines.map((g, idx) => (
                    <div className="schema-guide-item" key={idx}>
                      <small>{g.source_file}</small>
                      <p>{g.text}</p>
                    </div>
                  ))}
                </details>
              )}
            </section>
          )}

          {overview && (
            <>
              <div className="schema-summary-grid">
                <div className="schema-stat">
                  <strong>{format(overview.files.length)}</strong>
                  <span>
                    配置文件{localCount > 0 ? `（含 ${localCount} 局部）` : overview.has_root_schema ? '（单根文件）' : '（默认）'}
                  </span>
                </div>
                <div className="schema-stat">
                  <strong>{format(groups.size)}</strong>
                  <span>实体类型（{format(overview.entities.length)} 条规则）</span>
                </div>
                <div className="schema-stat">
                  <strong>{format(overview.relations.length)}</strong>
                  <span>声明关系</span>
                </div>
                <div className="schema-stat">
                  <strong>{format(overview.views.length)}</strong>
                  <span>快捷视图</span>
                </div>
                <div className="schema-stat" data-enforce={overview.enforce_lint}>
                  <strong>{overview.enforce_lint ? '严格护栏' : '宽松提示'}</strong>
                  <span>lint.enforce: {overview.enforce_lint ? 'true' : 'false'}</span>
                </div>
              </div>

              <div className="query-kind-tabs schema-tabs" role="tablist" aria-label="结构视图">
                <button role="tab" aria-selected={tab === 'entities'} onClick={() => setTab('entities')}>
                  实体规则 ({overview.entities.length})
                </button>
                <button role="tab" aria-selected={tab === 'fields'} onClick={() => setTab('fields')}>
                  属性与关系 ({overview.properties.length + overview.relations.length})
                </button>
                <button role="tab" aria-selected={tab === 'views'} onClick={() => setTab('views')}>
                  快捷视图 ({overview.views.length})
                </button>
                <button role="tab" aria-selected={tab === 'raw'} onClick={() => setTab('raw')}>
                  约定与源码
                </button>
              </div>

              {tab === 'entities' && (
                <div className="schema-section">
                  {overview.entities.length === 0 ? (
                    <p className="schema-empty">
                      当前库未声明实体规则，全部 {format(overview.total_notes)} 篇笔记默认归为通用笔记（note）。
                    </p>
                  ) : (
                    <>
                      <p className="schema-hint">
                        规则按编号匹配，首条命中即生效。{format(overview.fallback_note_count)} 篇未命中规则，归为普通笔记。点击类型筛选画布，展开查看每条规则。
                      </p>
                      <div className="schema-card-list">
                        {Array.from(groups, ([entity, indices]) => (
                          <div className="schema-entity-card" key={entity}>
                            <button
                              type="button"
                              className="schema-entity-link"
                              onClick={() => {
                                filterEntity(entity)
                                close()
                              }}
                              title={'在画布与侧栏中筛选 ' + entity}
                            >
                              <i className="note-dot" style={{background: typeColor(entity)}} />
                              <strong>{nodeTypeLabel(entity)}</strong>
                              <small>{format(overview.entity_counts[entity] || 0)} 篇</small>
                            </button>
                            <details className="schema-explain-details" open={entity === explain?.entity}>
                              <summary>{indices.length} 条分类规则</summary>
                              {indices.map((idx) => {
                                const e = overview.entities[idx]
                                return (
                                  <div key={idx} className="schema-rule">
                                    <div className="schema-entity-head">
                                      <strong>第 {idx + 1} 条 · 命中 {format(e.note_count)} 篇</strong>
                                      <span className="schema-source">{e.source_file}</span>
                                    </div>
                                    {e.description && <p className="schema-entity-desc">{e.description}</p>}
                                    <div className="schema-cond-list">
                                      {e.conditions.map((c, ci) => (
                                        <span className="schema-chip" key={ci}>
                                          {c}
                                        </span>
                                      ))}
                                    </div>
                                    {!!e.required_keys?.length && (
                                      <p className="schema-meta-line">
                                        <span>必填字段：</span>
                                        {e.required_keys.map((k) => (
                                          <code key={k}>{k}</code>
                                        ))}
                                      </p>
                                    )}
                                    {!!e.properties?.length && (
                                      <div className="schema-sub-props">
                                        {e.properties.map((p) => (
                                          <PropertySpec key={p.name} prop={{...p, source: ''}} />
                                        ))}
                                      </div>
                                    )}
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
                  <h3>声明关系（{overview.relations.length}）</h3>
                  {overview.relations.length === 0 ? (
                    <p className="schema-empty">未声明专用关系，所有双链默认记为 links_to。</p>
                  ) : (
                    <div className="schema-card-list">
                      {overview.relations.map((r) => (
                        <div className="schema-entity-card" key={r.name}>
                          <div className="schema-entity-head">
                            <strong>{r.name}</strong>
                            <div className="schema-cond-list">
                              {r.is_hierarchy && <span className="schema-tag">层级</span>}
                              {r.acyclic && <span className="schema-tag">无环</span>}
                              {r.is_supersession && <span className="schema-tag accent">替代旧版</span>}
                              {r.tree_scope && <span className="schema-chip">scope: {r.tree_scope}</span>}
                            </div>
                          </div>
                          {r.description && <p className="schema-entity-desc">{r.description}</p>}
                          {(r.from?.length || r.to?.length) && (
                            <p className="schema-meta-line">
                              方向：<code>{r.from?.length ? r.from.join(' / ') : '*'}</code> →{' '}
                              <code>{r.to?.length ? r.to.join(' / ') : '*'}</code>
                            </p>
                          )}
                        </div>
                      ))}
                    </div>
                  )}

                  <h3>共享强类型属性（{overview.properties.length}）</h3>
                  {overview.properties.length === 0 ? (
                    <p className="schema-empty">未声明共享属性。</p>
                  ) : (
                    <div className="schema-prop-list">
                      {overview.properties.map((p, i) => (
                        <PropertySpec key={`${p.source}:${p.name}:${i}`} prop={p} />
                      ))}
                    </div>
                  )}

                  {overview.hierarchies.length > 0 && (
                    <>
                      <h3>层级提取规则（{overview.hierarchies.length}）</h3>
                      <div className="schema-cond-list">
                        {overview.hierarchies.map((h) => (
                          <span className="schema-chip" key={h.name}>
                            {h.name} · {h.source === 'filesystem_path' ? '目录路径' : '缩进大纲'}{!h.enabled && '（已停用）'}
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
                  {overview.views_error ? (
                    <p className="inline-error" role="alert">{overview.views_error}</p>
                  ) : overview.views.length === 0 ? (
                    <p className="schema-empty">
                      在搜索中设置条件，点「复制共享视图」，将内容保存到 <code>.leaf/views.yaml</code> 即可共享。
                    </p>
                  ) : (
                    <div className="schema-card-list">
                      {overview.views.map((v) => (
                        <div className="schema-entity-card" key={v.name}>
                          <div className="schema-entity-head">
                            <strong>{v.name}</strong>
                            <button
                              type="button"
                              className="plain-button"
                              onClick={() => {
                                close()
                                runView(v)
                              }}
                            >
                              立即查询
                            </button>
                          </div>
                          {v.description && <p className="schema-entity-desc">{v.description}</p>}
                          <div className="schema-cond-list">
                            {v.anchor && <span className="schema-chip">起点：{v.anchor}</span>}
                            {v.direction && <span className="schema-chip">方向：{v.direction}</span>}
                            {v.relation && <span className="schema-chip">关系：{v.relation}</span>}
                            {v.entity && <span className="schema-chip">实体：{v.entity}</span>}
                            {v.folder && <span className="schema-chip">目录：{v.folder}</span>}
                            {Object.entries(v.where || {}).map(([k, val]) => (
                              <span className="schema-chip" key={k}>
                                {k}: {typeof val === 'object' ? JSON.stringify(val) : String(val)}
                              </span>
                            ))}
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {tab === 'raw' && (
                <div className="schema-section">
                  {overview.files.length > 0 && (
                    <>
                      <h3>配置文件清单（{overview.files.length}）</h3>
                      <div className="schema-file-list">
                        {overview.files.map((f) => (
                          <div className="schema-file-row" key={f.path}>
                            <code>{f.path}</code>
                            <small>
                              {f.entity_count} 实体 · {f.prop_count} 属性 · {f.key_count} 保留键
                            </small>
                          </div>
                        ))}
                      </div>
                    </>
                  )}
                  {overview.guidelines.length > 0 && (
                    <>
                      <h3>协作约定（Guidelines）</h3>
                      {overview.guidelines.map((g, idx) => (
                        <div className="schema-guide-item" key={idx}>
                          <small>{g.source_file}</small>
                          <p>{g.text}</p>
                        </div>
                      ))}
                    </>
                  )}
                  <h3>根目录 schema.yaml 原文</h3>
                  {overview.raw_root_yaml ? (
                    <pre className="schema-raw-yaml">{overview.raw_root_yaml}</pre>
                  ) : (
                    <p className="schema-empty">根目录尚未创建 schema.yaml（当前使用内置默认配置）。</p>
                  )}
                </div>
              )}
            </>
          )}
        </div>
      )}
    </Modal>
  )
}
