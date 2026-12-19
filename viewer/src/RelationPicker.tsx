import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {readNote} from './desk'
import {format, nodeColor, nodeTypeLabel, type GlobalEdge, type GlobalNode} from './globalTypes'
import {buildRelationTree, extractPreviewExcerpt, type RelationDirection} from './relationTree'

interface RelationPickerProps {
  initialPath: string
  nodes: ReadonlyMap<string, GlobalNode>
  edges: readonly GlobalEdge[]
  openPaths: ReadonlySet<string>
  onOpen: (path: string, from?: string) => void
  close: () => void
}

const DIRECTIONS: readonly RelationDirection[] = ['all', 'outgoing', 'incoming']

export function RelationPicker({initialPath, nodes, edges, openPaths, onOpen, close}: RelationPickerProps) {
  const [trail, setTrail] = useState<string[]>([initialPath])
  const [direction, setDirection] = useState<RelationDirection>('all')
  const [query, setQuery] = useState('')
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(() => new Set())
  const [selectedIdx, setSelectedIdx] = useState(0)
  const [previewText, setPreviewText] = useState<string | null>(null)
  const [previewLoading, setPreviewLoading] = useState(false)
  const [pendingG, setPendingG] = useState(false)

  const filterRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const gTimer = useRef<number | undefined>(undefined)
  const previewCache = useRef(new Map<string, string>())

  const anchorPath = trail[trail.length - 1] || initialPath
  const anchorNode = nodes.get(anchorPath) || {path: anchorPath, title: anchorPath.split('/').pop() || anchorPath, node_type: 'note'}

  const tree = useMemo(
    () => buildRelationTree(anchorPath, edges, nodes, direction, query, openPaths),
    [anchorPath, edges, nodes, direction, query, openPaths],
  )

  const visibleEntries = useMemo(
    () => tree.groups.flatMap(g => (collapsed.has(g.key) ? [] : g.entries)),
    [tree.groups, collapsed],
  )

  const safeIdx = visibleEntries.length ? Math.min(selectedIdx, visibleEntries.length - 1) : -1
  const selected = safeIdx >= 0 ? visibleEntries[safeIdx] : null

  useEffect(() => { setSelectedIdx(0) }, [anchorPath, direction, query])
  useEffect(() => () => window.clearTimeout(gTimer.current), [])

  useEffect(() => {
    if (safeIdx < 0) return
    const el = listRef.current?.querySelector<HTMLElement>(`[data-rel-idx="${safeIdx}"]`)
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

  const openSelected = useCallback(() => {
    if (!selected) return
    const target = selected.node.path
    close()
    onOpen(target, anchorPath)
  }, [selected, close, onOpen, anchorPath])

  const drillInto = useCallback((path: string) => {
    setQuery('')
    setCollapsed(new Set())
    setTrail(prev => (prev[prev.length - 1] === path ? prev : [...prev, path]))
  }, [])

  const stepBack = useCallback(() => {
    setTrail(prev => (prev.length > 1 ? prev.slice(0, -1) : prev))
  }, [])

  const clearPendingG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(false)
  }, [])

  const armG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(true)
    gTimer.current = window.setTimeout(() => setPendingG(false), 1200)
  }, [])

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

      if ((e.key === 'ArrowDown') || (mod && (e.key === 'j' || e.key === 'n'))) {
        e.preventDefault()
        e.stopPropagation()
        clearPendingG()
        if (visibleEntries.length) setSelectedIdx(i => (i + 1) % visibleEntries.length)
        return
      }
      if ((e.key === 'ArrowUp') || (mod && (e.key === 'k' || e.key === 'p'))) {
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
          openSelected()
        }
        return
      }

      if (inInput) return
      if (mod || e.altKey) return

      if (pendingG) {
        clearPendingG()
        if (e.code === 'Space' || e.key === ' ') {
          e.preventDefault()
          e.stopPropagation()
          openSelected()
          return
        }
        if (e.key === 'g') {
          e.preventDefault()
          e.stopPropagation()
          setSelectedIdx(0)
          return
        }
      }

      if (e.key === 'g') {
        e.preventDefault()
        e.stopPropagation()
        armG()
        return
      }
      if (e.key === 'G') {
        e.preventDefault()
        e.stopPropagation()
        if (visibleEntries.length) setSelectedIdx(visibleEntries.length - 1)
        return
      }
      if (e.key === 'j') {
        e.preventDefault()
        e.stopPropagation()
        if (visibleEntries.length) setSelectedIdx(i => (i + 1) % visibleEntries.length)
        return
      }
      if (e.key === 'k') {
        e.preventDefault()
        e.stopPropagation()
        if (visibleEntries.length) setSelectedIdx(i => (i - 1 + visibleEntries.length) % visibleEntries.length)
        return
      }
      if (e.key === 'l' || e.key === 'ArrowRight') {
        e.preventDefault()
        e.stopPropagation()
        if (selected) drillInto(selected.node.path)
        return
      }
      if (e.key === 'h' || e.key === 'ArrowLeft' || e.key === 'Backspace') {
        e.preventDefault()
        e.stopPropagation()
        if (trail.length > 1) {
          stepBack()
        } else {
          const curIdx = DIRECTIONS.indexOf(direction)
          setDirection(DIRECTIONS[(curIdx - 1 + DIRECTIONS.length) % DIRECTIONS.length])
        }
        return
      }
      if (e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        const curIdx = DIRECTIONS.indexOf(direction)
        setDirection(DIRECTIONS[(curIdx + (e.shiftKey ? -1 : 1) + DIRECTIONS.length) % DIRECTIONS.length])
        return
      }
      if (e.key === '1') { e.preventDefault(); e.stopPropagation(); setDirection('all'); return }
      if (e.key === '2') { e.preventDefault(); e.stopPropagation(); setDirection('outgoing'); return }
      if (e.key === '3') { e.preventDefault(); e.stopPropagation(); setDirection('incoming'); return }
      if (e.key === '/') {
        e.preventDefault()
        e.stopPropagation()
        filterRef.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [visibleEntries.length, selected, pendingG, clearPendingG, armG, openSelected, drillInto, stepBack, trail.length, direction, close])

  const preview = useMemo(() => (previewText ? extractPreviewExcerpt(previewText) : null), [previewText])

  let flatCursor = 0

  return (
    <Modal title={tr('关系树（Relation）')} close={close} className="rel-picker-modal">
      <header className="rel-picker-head">
        <div className="rel-picker-crumbs" aria-label={tr('关系路径')}>
          {trail.map((p, idx) => {
            const n = nodes.get(p)
            const label = n?.title || p.split('/').pop() || p
            const isLast = idx === trail.length - 1
            return (
              <span className="rel-picker-crumb" key={`${p}-${idx}`}>
                {idx > 0 && <i aria-hidden="true">›</i>}
                <button
                  type="button"
                  data-current={isLast || undefined}
                  title={p}
                  onClick={() => !isLast && setTrail(prev => prev.slice(0, idx + 1))}
                >
                  <span className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(n || {path: p, title: label})}} />
                  <span>{label}</span>
                </button>
              </span>
            )
          })}
        </div>
        <div className="rel-picker-controls">
          <div className="query-kind-tabs" role="tablist" aria-label={tr('关系方向')}>
            <button type="button" role="tab" aria-selected={direction === 'all'} onClick={() => setDirection('all')}>
              {tr('全部')} <small>{format(tree.counts.all)}</small>
            </button>
            <button type="button" role="tab" aria-selected={direction === 'outgoing'} onClick={() => setDirection('outgoing')}>
              {tr('出向')} <small>{format(tree.counts.outgoing)}</small>
            </button>
            <button type="button" role="tab" aria-selected={direction === 'incoming'} onClick={() => setDirection('incoming')}>
              {tr('入向')} <small>{format(tree.counts.incoming)}</small>
            </button>
          </div>
          <button type="button" className="icon-button" aria-label={tr('关闭关系树')} onClick={close}>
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
          aria-label={tr('筛选关联笔记或关系名')}
          placeholder={tr('按 / 筛选笔记名、路径或关系类型…')}
          autoComplete="off"
          spellCheck={false}
          onChange={e => setQuery(e.currentTarget.value)}
        />
        {query && (
          <button type="button" className="icon-button" aria-label={tr('清空筛选')} onClick={() => setQuery('')}>
            <Icon name="close" />
          </button>
        )}
        {pendingG && <kbd className="rel-picker-pending">g …</kbd>}
      </div>

      <div className="rel-picker-body">
        <div className="rel-picker-tree" ref={listRef} role="listbox" aria-label={tr('关系树列表')}>
          {tree.groups.length === 0 ? (
            <p className="rel-picker-empty" role="status">
              {query.trim() ? tr('没有匹配的关联笔记。') : tr('这篇笔记当前没有关联记录。')}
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
                    <span className="rel-tree-dir" data-dir={group.direction} aria-hidden="true">
                      {group.direction === 'outgoing' ? '→' : '←'}
                    </span>
                    <code>{group.relation}</code>
                    {group.isHierarchy && <em className="rel-tree-tag">{tr('层级')}</em>}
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
                            data-rel-idx={idx}
                            role="option"
                            aria-selected={active}
                            className="rel-tree-row"
                            onMouseMove={() => setSelectedIdx(idx)}
                            onClick={() => setSelectedIdx(idx)}
                            onDoubleClick={() => { close(); onOpen(entry.node.path, anchorPath) }}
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
                              title={tr('下钻查看该笔记的关系 (l)')}
                              aria-label={tr('下钻查看 {0} 的关系', entry.node.title)}
                              onClick={e => { e.stopPropagation(); drillInto(entry.node.path) }}
                            >
                              <Icon name="right" />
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

        <aside className="rel-picker-preview" aria-label={tr('关联笔记预览')}>
          {!selected ? (
            <p className="rel-picker-empty">{tr('选择左侧关联笔记即可实时预览内容。')}</p>
          ) : (
            <>
              <div className="rel-preview-head">
                <div className="rel-preview-edge">
                  <span data-dir={selected.direction}>{selected.direction === 'outgoing' ? '→' : '←'}</span>
                  <code>{selected.relation}</code>
                  <em className="rel-preview-type">{nodeTypeLabel(selected.node.node_type || 'note')}</em>
                  {selected.node.status && <em className="rel-preview-type">{selected.node.status}</em>}
                </div>
                <h3>{selected.node.title}</h3>
                <p className="rel-preview-path" title={selected.node.path}>{selected.node.path}</p>
                <div className="rel-preview-actions">
                  <button type="button" className="primary-button" onClick={openSelected}>
                    {tr('打开笔记')} <kbd>g SPC</kbd>
                  </button>
                  <button type="button" className="plain-button" onClick={() => drillInto(selected.node.path)}>
                    {tr('查看其关系')} <kbd>l</kbd>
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
              <div className="rel-preview-edge-note">
                {selected.direction === 'outgoing'
                  ? `${anchorNode.title} --[${selected.relation}]--> ${selected.node.title}`
                  : `${selected.node.title} --[${selected.relation}]--> ${anchorNode.title}`}
              </div>
            </>
          )}
        </aside>
      </div>

      <footer className="rel-picker-foot">
        <span><kbd>j</kbd><kbd>k</kbd>{tr(' 移动')}</span>
        <span><kbd>l</kbd>{tr(' 下钻')}</span>
        <span><kbd>h</kbd>{trail.length > 1 ? tr(' 返回上级') : tr(' 切方向')}</span>
        <span><kbd>g SPC</kbd> / <kbd>↩</kbd>{tr(' 打开')}</span>
        <span><kbd>/</kbd>{tr(' 筛选')}</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
