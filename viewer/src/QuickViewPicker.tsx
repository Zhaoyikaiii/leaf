import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {errorText, post, type SearchItem} from './api'
import {readNote, useDesk} from './desk'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {buildQueryRequest, defaultRootAnchor, stateFromSchemaView} from './queryBuilder'
import {extractPreviewExcerpt} from './relationTree'
import {buildQuickViewTree} from './quickViewTree'
import type {SchemaView} from './vault'

interface QueryResponse {
  items: SearchItem[]
  error?: string
}

interface QuickViewPickerProps {
  views: readonly SchemaView[]
  nodes: ReadonlyMap<string, GlobalNode>
  nodeList: readonly GlobalNode[]
  activeNote: string
  openPaths: ReadonlySet<string>
  revision: number
  onOpen: (path: string, keepOpen?: boolean) => void
  onInspectRelations: (path: string) => void
  onEditView: (view: SchemaView) => void
  onCreateView: () => void
  close: () => void
}

export function QuickViewPicker({
  views, nodes, nodeList, activeNote, openPaths, revision,
  onOpen, onInspectRelations, onEditView, onCreateView, close,
}: QuickViewPickerProps) {
  const desk = useDesk()
  const [viewIdx, setViewIdx] = useState(0)
  const [query, setQuery] = useState('')
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(() => new Set())
  const [selectedIdx, setSelectedIdx] = useState(0)
  const [items, setItems] = useState<SearchItem[]>([])
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [previewText, setPreviewText] = useState<string | null>(null)
  const [previewLoading, setPreviewLoading] = useState(false)
  const [pendingG, setPendingG] = useState(false)

  const filterRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const gTimer = useRef<number | undefined>(undefined)
  const previewCache = useRef(new Map<string, string>())

  const safeViewIdx = views.length ? Math.min(viewIdx, views.length - 1) : -1
  const currentView = safeViewIdx >= 0 ? views[safeViewIdx] : null
  const rootAnchor = useMemo(() => defaultRootAnchor([...nodeList]), [nodeList])

  const requestBody = useMemo(() => {
    if (!currentView) return null
    const st = stateFromSchemaView(currentView, activeNote)
    return buildQueryRequest(st, desk.schema, rootAnchor)
  }, [currentView, activeNote, desk.schema, rootAnchor])

  useEffect(() => {
    if (!requestBody) {
      setItems([])
      setLoading(false)
      setLoadError('')
      return
    }
    const ctl = new AbortController()
    setLoading(true)
    setLoadError('')
    post<QueryResponse>('query', requestBody, ctl.signal)
      .then(res => {
        if (ctl.signal.aborted) return
        if (res.error) setLoadError(res.error)
        setItems(res.items || [])
      })
      .catch(e => {
        if (!ctl.signal.aborted) setLoadError(errorText(e))
      })
      .finally(() => {
        if (!ctl.signal.aborted) setLoading(false)
      })
    return () => ctl.abort()
  }, [requestBody, revision])

  const tree = useMemo(
    () => buildQuickViewTree(items, nodes, query, openPaths),
    [items, nodes, query, openPaths],
  )

  const visibleEntries = useMemo(
    () => tree.groups.flatMap(g => (collapsed.has(g.key) ? [] : g.entries)),
    [tree.groups, collapsed],
  )

  const safeIdx = visibleEntries.length ? Math.min(selectedIdx, visibleEntries.length - 1) : -1
  const selected = safeIdx >= 0 ? visibleEntries[safeIdx] : null

  useEffect(() => { setSelectedIdx(0) }, [safeViewIdx, query])
  useEffect(() => { setCollapsed(new Set()) }, [safeViewIdx])
  useEffect(() => () => window.clearTimeout(gTimer.current), [])

  useEffect(() => {
    if (safeIdx < 0) return
    const el = listRef.current?.querySelector<HTMLElement>(`[data-qv-idx="${safeIdx}"]`)
    el?.scrollIntoView({block: 'nearest'})
  }, [safeIdx])

  useEffect(() => {
    const path = selected?.node.path
    if (!path) {
      setPreviewText(null)
      setPreviewLoading(false)
      return
    }
    const cached = previewCache.current.get(path)
    if (cached !== undefined) {
      setPreviewText(cached)
      setPreviewLoading(false)
      return
    }
    const ctl = new AbortController()
    setPreviewLoading(true)
    readNote(path, ctl.signal)
      .then(doc => {
        if (ctl.signal.aborted) return
        previewCache.current.set(path, doc.content)
        setPreviewText(doc.content)
      })
      .catch(() => {
        if (!ctl.signal.aborted) setPreviewText('')
      })
      .finally(() => {
        if (!ctl.signal.aborted) setPreviewLoading(false)
      })
    return () => ctl.abort()
  }, [selected?.node.path])

  const clearPendingG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(false)
  }, [])

  const armG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(true)
    gTimer.current = window.setTimeout(() => setPendingG(false), 1200)
  }, [])

  const openSelected = useCallback((keepOpen = false) => {
    if (!selected) return
    const target = selected.node.path
    if (!keepOpen) close()
    onOpen(target, keepOpen)
  }, [selected, close, onOpen])

  const toggleGroup = (key: string) => {
    setCollapsed(prev => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return
      const inInput = document.activeElement === filterRef.current
      const mod = e.ctrlKey || e.metaKey

      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        clearPendingG()
        if (inInput) filterRef.current?.blur()
        else close()
        return
      }

      if (e.key === 'ArrowDown' || (mod && (e.key === 'j' || e.key === 'n'))) {
        e.preventDefault()
        e.stopPropagation()
        clearPendingG()
        if (visibleEntries.length) setSelectedIdx(i => (i + 1) % visibleEntries.length)
        return
      }
      if (e.key === 'ArrowUp' || (mod && (e.key === 'k' || e.key === 'p'))) {
        e.preventDefault()
        e.stopPropagation()
        clearPendingG()
        if (visibleEntries.length) setSelectedIdx(i => (i - 1 + visibleEntries.length) % visibleEntries.length)
        return
      }
      if (e.key === 'Enter') {
        if (selected) {
          e.preventDefault()
          e.stopPropagation()
          clearPendingG()
          openSelected(false)
        }
        return
      }

      if (inInput || mod || e.altKey) return

      if (pendingG) {
        clearPendingG()
        if (e.code === 'Space' || e.key === ' ') {
          e.preventDefault()
          e.stopPropagation()
          openSelected(false)
          return
        }
        if (e.key === 'g') {
          e.preventDefault()
          e.stopPropagation()
          setSelectedIdx(0)
          return
        }
      }

      if (e.key === 'g') { e.preventDefault(); e.stopPropagation(); armG(); return }
      if (e.key === 'G') { e.preventDefault(); e.stopPropagation(); if (visibleEntries.length) setSelectedIdx(visibleEntries.length - 1); return }
      if (e.key === 'j') { e.preventDefault(); e.stopPropagation(); if (visibleEntries.length) setSelectedIdx(i => (i + 1) % visibleEntries.length); return }
      if (e.key === 'k') { e.preventDefault(); e.stopPropagation(); if (visibleEntries.length) setSelectedIdx(i => (i - 1 + visibleEntries.length) % visibleEntries.length); return }
      if (e.key === 'h' || e.key === 'ArrowLeft') {
        e.preventDefault()
        e.stopPropagation()
        if (views.length > 1) setViewIdx(i => (i - 1 + views.length) % views.length)
        return
      }
      if (e.key === 'l' || e.key === 'ArrowRight' || e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        if (views.length > 1) setViewIdx(i => (i + (e.shiftKey ? -1 : 1) + views.length) % views.length)
        return
      }
      if (/^[1-9]$/.test(e.key)) {
        const idx = Number(e.key) - 1
        if (idx < views.length) {
          e.preventDefault()
          e.stopPropagation()
          setViewIdx(idx)
        }
        return
      }
      if (e.key === 'o' && selected) {
        e.preventDefault()
        e.stopPropagation()
        openSelected(true)
        return
      }
      if (e.key === 'r' && selected) {
        e.preventDefault()
        e.stopPropagation()
        onInspectRelations(selected.node.path)
        return
      }
      if (e.key === 'e' && currentView) {
        e.preventDefault()
        e.stopPropagation()
        close()
        onEditView(currentView)
        return
      }
      if (e.key === 'n') {
        e.preventDefault()
        e.stopPropagation()
        close()
        onCreateView()
        return
      }
      if (e.key === '/') {
        e.preventDefault()
        e.stopPropagation()
        filterRef.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [views.length, currentView, visibleEntries.length, selected, pendingG, clearPendingG, armG, openSelected, onInspectRelations, onEditView, onCreateView, close])

  const preview = useMemo(() => (previewText ? extractPreviewExcerpt(previewText) : null), [previewText])
  let flatCursor = 0

  return (
    <Modal title={tr('快捷视图树（Quick Views）')} close={close} className="rel-picker-modal">
      <header className="rel-picker-head">
        <div className="qv-tabs-wrap" role="tablist" aria-label={tr('快捷视图列表')}>
          {views.length === 0 ? (
            <span className="qv-none-title">{tr('快捷视图')}</span>
          ) : (
            views.map((v, idx) => (
              <button
                key={v.name}
                type="button"
                role="tab"
                className="qv-tab"
                aria-selected={idx === safeViewIdx}
                title={v.description || v.name}
                onClick={() => setViewIdx(idx)}
              >
                {idx < 9 && <kbd>{idx + 1}</kbd>}
                <span>{v.name}</span>
              </button>
            ))
          )}
        </div>
        <div className="rel-picker-controls">
          {currentView && (
            <button type="button" className="plain-button qv-head-btn" title={tr('在检索器中编辑该视图 (e)')} onClick={() => { close(); onEditView(currentView) }}>
              {tr('编辑视图')}
            </button>
          )}
          <button type="button" className="plain-button qv-head-btn" title={tr('新建快捷视图 (n)')} onClick={() => { close(); onCreateView() }}>
            <Icon name="plus" />{tr('新建')}
          </button>
          <button type="button" className="icon-button" aria-label={tr('关闭快捷视图')} onClick={close}>
            <Icon name="close" />
          </button>
        </div>
      </header>

      <div className="rel-picker-filter">
        <Icon name="search" />
        <input
          ref={filterRef}
          type="text"
          value={query}
          aria-label={tr('筛选视图内的笔记')}
          placeholder={currentView ? tr('按 / 在「{0}」中筛选笔记…', currentView.name) : tr('按 n 新建快捷视图…')}
          autoComplete="off"
          spellCheck={false}
          onChange={e => setQuery(e.currentTarget.value)}
        />
        {currentView && <span className="qv-count">{format(visibleEntries.length)} / {format(tree.total)}</span>}
        {query && (
          <button type="button" className="icon-button" aria-label={tr('清空筛选')} onClick={() => setQuery('')}>
            <Icon name="close" />
          </button>
        )}
        {pendingG && <kbd className="rel-picker-pending">g …</kbd>}
      </div>

      <div className="rel-picker-body">
        <div className="rel-picker-tree" ref={listRef} role="listbox" aria-label={tr('视图笔记树')}>
          {views.length === 0 ? (
            <div className="rel-picker-empty">
              <p>{tr('当前知识库还没有保存的快捷视图。')}</p>
              <button type="button" className="primary-button qv-empty-btn" onClick={() => { close(); onCreateView() }}>
                <Icon name="plus" />{tr('创建第一个快捷视图')}
              </button>
            </div>
          ) : loadError ? (
            <p className="inline-error rel-picker-empty" role="alert">{loadError}</p>
          ) : loading && tree.groups.length === 0 ? (
            <p className="rel-picker-empty" role="status">{tr('正在加载视图结果…')}</p>
          ) : tree.groups.length === 0 ? (
            <p className="rel-picker-empty" role="status">
              {query.trim() ? tr('当前筛选下没有匹配的笔记。') : tr('该快捷视图下暂无匹配笔记。')}
            </p>
          ) : (
            tree.groups.map(group => {
              const isCollapsed = collapsed.has(group.key)
              return (
                <section className="rel-tree-group" key={group.key}>
                  <button
                    type="button"
                    className="rel-tree-group-head"
                    aria-expanded={!isCollapsed}
                    onClick={() => toggleGroup(group.key)}
                  >
                    <span className="rel-tree-caret" aria-hidden="true">{isCollapsed ? '▸' : '▾'}</span>
                    <code>{group.label}</code>
                    <small>{format(group.entries.length)}</small>
                  </button>
                  {!isCollapsed && (
                    <div className="rel-tree-items">
                      {group.entries.map(entry => {
                        const idx = flatCursor++
                        const active = idx === safeIdx
                        return (
                          <div
                            key={entry.key}
                            data-qv-idx={idx}
                            role="option"
                            aria-selected={active}
                            className="rel-tree-row"
                            onMouseMove={() => setSelectedIdx(idx)}
                            onClick={() => setSelectedIdx(idx)}
                            onDoubleClick={() => { close(); onOpen(entry.node.path, false) }}
                          >
                            <span className="rel-tree-rail" aria-hidden="true">
                              {entry.isLastInGroup ? '└─' : '├─'}
                            </span>
                            <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(entry.node)}} />
                            <span className="rel-tree-copy">
                              <strong>
                                {entry.node.title}
                                {entry.isOpen && <em>{tr('已打开')}</em>}
                              </strong>
                              <small>{entry.node.path}</small>
                            </span>
                            <button
                              type="button"
                              className="icon-button rel-tree-drill"
                              title={tr('查看该笔记的关系树 (r)')}
                              aria-label={tr('查看 {0} 的关系树', entry.node.title)}
                              onClick={e => { e.stopPropagation(); onInspectRelations(entry.node.path) }}
                            >
                              <Icon name="link" />
                            </button>
                          </div>
                        )
                      })}
                    </div>
                  )}
                </section>
              )
            })
          )}
        </div>

        <aside className="rel-picker-preview" aria-label={tr('视图笔记预览')}>
          {!selected ? (
            <p className="rel-picker-empty">{tr('选择左侧笔记即可实时预览内容并快捷操作。')}</p>
          ) : (
            <>
              <div className="rel-preview-head">
                <div className="rel-preview-edge">
                  <em className="rel-preview-type">{nodeTypeLabel(selected.node.node_type || 'note')}</em>
                  {selected.node.status && <em className="rel-preview-type">{selected.node.status}</em>}
                  {currentView && <code>{currentView.name}</code>}
                </div>
                <h3>{selected.node.title}</h3>
                <p className="rel-preview-path" title={selected.node.path}>{selected.node.path}</p>
                <div className="rel-preview-actions">
                  <button type="button" className="primary-button" onClick={() => openSelected(false)}>
                    {tr('打开笔记')} <kbd>g SPC</kbd>
                  </button>
                  <button type="button" className="plain-button" onClick={() => openSelected(true)}>
                    {tr('连续打开')} <kbd>o</kbd>
                  </button>
                  <button type="button" className="plain-button" onClick={() => onInspectRelations(selected.node.path)}>
                    {tr('关系树')} <kbd>r</kbd>
                  </button>
                </div>
              </div>

              <div className="rel-preview-body">
                {previewLoading ? (
                  <p className="rel-picker-empty">{tr('正在读取预览…')}</p>
                ) : (
                  <>
                    {preview && preview.frontmatter.length > 0 && (
                      <dl className="rel-preview-props">
                        {preview.frontmatter.map(([k, v]) => (
                          <div key={k}><dt>{k}</dt><dd>{v}</dd></div>
                        ))}
                      </dl>
                    )}
                    <pre className="rel-preview-excerpt">
                      {preview?.body || tr('（空笔记）')}
                    </pre>
                  </>
                )}
              </div>
              {currentView?.description && (
                <div className="rel-preview-edge-note">{currentView.description}</div>
              )}
            </>
          )}
        </aside>
      </div>

      <footer className="rel-picker-foot">
        <span><kbd>h</kbd><kbd>l</kbd>{tr(' 切视图')}</span>
        <span><kbd>j</kbd><kbd>k</kbd>{tr(' 移动')}</span>
        <span><kbd>g SPC</kbd> / <kbd>↩</kbd>{tr(' 打开')}</span>
        <span><kbd>o</kbd>{tr(' 连续打开')}</span>
        <span><kbd>r</kbd>{tr(' 关系树')}</span>
        <span><kbd>/</kbd>{tr(' 筛选')}</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
