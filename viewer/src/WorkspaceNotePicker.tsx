import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {readNote} from './desk'
import {fuzzyScoreText} from './commands'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {extractPreviewExcerpt} from './relationTree'
import type {Card} from './walkState'

interface WorkspaceNotePickerProps {
  groupName: string
  items: readonly Card[]
  activePath: string
  nodes: ReadonlyMap<string, GlobalNode>
  onFocus: (path: string) => void
  onDelete: (path: string) => void
  onToggleMinimize: (card: Card) => void
  onInspectRelations: (path: string) => void
  close: () => void
}

interface WorkspaceTreeEntry {
  card: Card
  node: GlobalNode
  isActive: boolean
  isLastInGroup: boolean
}

interface WorkspaceTreeGroup {
  key: 'visible' | 'docked'
  label: string
  entries: WorkspaceTreeEntry[]
}

export function WorkspaceNotePicker({
  groupName, items, activePath, nodes,
  onFocus, onDelete, onToggleMinimize, onInspectRelations, close,
}: WorkspaceNotePickerProps) {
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

  const groups = useMemo<WorkspaceTreeGroup[]>(() => {
    const trimmed = query.trim()
    const matchCard = (card: Card) => {
      const node = nodes.get(card.path) || {path: card.path, title: card.path.split('/').pop() || card.path, node_type: 'note'}
      if (!trimmed) return {card, node, score: 0}
      const ts = fuzzyScoreText(node.title, trimmed)
      const ps = fuzzyScoreText(card.path, trimmed)
      const best = Math.max(ts !== null ? ts + 20 : -Infinity, ps !== null ? ps : -Infinity)
      if (!Number.isFinite(best)) return null
      return {card, node, score: best}
    }

    const toEntries = (list: Card[]) => {
      const matched = list.map(matchCard).filter((x): x is {card: Card; node: GlobalNode; score: number} => x !== null)
      if (trimmed) matched.sort((a, b) => b.score - a.score)
      return matched.map((m, idx) => ({
        card: m.card,
        node: m.node,
        isActive: m.card.path === activePath,
        isLastInGroup: idx === matched.length - 1,
      }))
    }

    const visibleCards = items.filter(c => !c.minimized).sort((a, b) => a.x - b.x || a.y - b.y)
    const dockedCards = items.filter(c => c.minimized)
    const out: WorkspaceTreeGroup[] = []
    const visEntries = toEntries(visibleCards)
    if (visEntries.length) out.push({key: 'visible', label: tr('画布已展开'), entries: visEntries})
    const dockEntries = toEntries(dockedCards)
    if (dockEntries.length) out.push({key: 'docked', label: tr('已收起到 Dock'), entries: dockEntries})
    return out
  }, [items, nodes, query, activePath])

  const visibleEntries = useMemo(
    () => groups.flatMap(g => (collapsed.has(g.key) ? [] : g.entries)),
    [groups, collapsed],
  )

  const safeIdx = visibleEntries.length ? Math.min(selectedIdx, visibleEntries.length - 1) : -1
  const selected = safeIdx >= 0 ? visibleEntries[safeIdx] : null

  useEffect(() => {
    const activeIdx = visibleEntries.findIndex(e => e.isActive)
    if (activeIdx >= 0) setSelectedIdx(activeIdx)
  }, [])

  useEffect(() => { setSelectedIdx(0) }, [query])
  useEffect(() => () => window.clearTimeout(gTimer.current), [])

  useEffect(() => {
    if (safeIdx < 0) return
    listRef.current?.querySelector<HTMLElement>(`[data-ws-idx="${safeIdx}"]`)?.scrollIntoView({block: 'nearest'})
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

  const focusSelected = useCallback(() => {
    if (!selected) return
    const path = selected.node.path
    close()
    onFocus(path)
  }, [selected, close, onFocus])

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
          focusSelected()
        }
        return
      }
      if (inInput || mod || e.altKey) return

      if (pendingG) {
        clearPendingG()
        if (e.code === 'Space' || e.key === ' ') {
          e.preventDefault()
          e.stopPropagation()
          focusSelected()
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
      if ((e.key === 'd' || e.key === 'Delete' || e.key === 'Backspace') && selected) {
        e.preventDefault()
        e.stopPropagation()
        onDelete(selected.node.path)
        return
      }
      if (e.key === 'm' && selected) {
        e.preventDefault()
        e.stopPropagation()
        onToggleMinimize(selected.card)
        return
      }
      if (e.key === 'r' && selected) {
        e.preventDefault()
        e.stopPropagation()
        onInspectRelations(selected.node.path)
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
  }, [visibleEntries.length, selected, pendingG, clearPendingG, armG, focusSelected, onDelete, onToggleMinimize, onInspectRelations, close])

  const preview = useMemo(() => (previewText ? extractPreviewExcerpt(previewText) : null), [previewText])
  let flatCursor = 0

  return (
    <Modal title={tr('工作区笔记列表')} close={close} className="rel-picker-modal">
      <header className="rel-picker-head">
        <div className="rel-picker-crumbs">
          <span className="qv-none-title">{tr('工作区：{0}', groupName)}</span>
          <span className="qv-count">{tr('{0} 篇笔记', format(items.length))}</span>
        </div>
        <div className="rel-picker-controls">
          <button type="button" className="icon-button" aria-label={tr('关闭工作区笔记列表')} onClick={close}>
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
          aria-label={tr('筛选工作区笔记')}
          placeholder={tr('按 / 筛选当前工作区的笔记…')}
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
        <div className="rel-picker-tree" ref={listRef} role="listbox" aria-label={tr('工作区笔记树')}>
          {groups.length === 0 ? (
            <p className="rel-picker-empty" role="status">
              {query.trim() ? tr('当前筛选下没有匹配的工作区笔记。') : tr('当前工作区尚未打开任何笔记。')}
            </p>
          ) : (
            groups.map(group => {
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
                            key={entry.card.path}
                            data-ws-idx={idx}
                            role="option"
                            aria-selected={active}
                            className="rel-tree-row"
                            onMouseMove={() => setSelectedIdx(idx)}
                            onClick={() => setSelectedIdx(idx)}
                            onDoubleClick={() => { close(); onFocus(entry.node.path) }}
                          >
                            <span className="rel-tree-rail" aria-hidden="true">
                              {entry.isLastInGroup ? '└─' : '├─'}
                            </span>
                            <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(entry.node)}} />
                            <span className="rel-tree-copy">
                              <strong>
                                {entry.node.title}
                                {entry.isActive && <em>{tr('当前')}</em>}
                                {entry.card.pinned && <em>{tr('已固定')}</em>}
                              </strong>
                              <small>{entry.node.path}</small>
                            </span>
                            <button
                              type="button"
                              className="icon-button rel-tree-drill"
                              title={tr('从工作区移除该卡片 (d)')}
                              aria-label={tr('从工作区移除 {0}', entry.node.title)}
                              onClick={e => { e.stopPropagation(); onDelete(entry.node.path) }}
                            >
                              <Icon name="close" />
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

        <aside className="rel-picker-preview" aria-label={tr('工作区笔记预览')}>
          {!selected ? (
            <p className="rel-picker-empty">{tr('选择左侧笔记即可预览内容，回车聚焦或按 d 移除。')}</p>
          ) : (
            <>
              <div className="rel-preview-head">
                <div className="rel-preview-edge">
                  <em className="rel-preview-type">{nodeTypeLabel(selected.node.node_type || 'note')}</em>
                  <em className="rel-preview-type">{selected.card.minimized ? tr('已收起') : tr('画布中')}</em>
                  {selected.card.pinned && <em className="rel-preview-type">{tr('已固定')}</em>}
                </div>
                <h3>{selected.node.title}</h3>
                <p className="rel-preview-path" title={selected.node.path}>{selected.node.path}</p>
                <div className="rel-preview-actions">
                  <button type="button" className="primary-button" onClick={focusSelected}>
                    {tr('聚焦笔记')} <kbd>↩</kbd>
                  </button>
                  <button type="button" className="plain-button" onClick={() => onDelete(selected.node.path)}>
                    {tr('移除')} <kbd>d</kbd>
                  </button>
                  <button type="button" className="plain-button" onClick={() => onToggleMinimize(selected.card)}>
                    {selected.card.minimized ? tr('展开') : tr('收起')} <kbd>m</kbd>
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
            </>
          )}
        </aside>
      </div>

      <footer className="rel-picker-foot">
        <span><kbd>j</kbd><kbd>k</kbd>{tr(' 移动')}</span>
        <span><kbd>↩</kbd> / <kbd>g SPC</kbd>{tr(' 聚焦')}</span>
        <span><kbd>d</kbd>{tr(' 移除')}</span>
        <span><kbd>m</kbd>{tr(' 收起/展开')}</span>
        <span><kbd>r</kbd>{tr(' 关系树')}</span>
        <span><kbd>/</kbd>{tr(' 筛选')}</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
