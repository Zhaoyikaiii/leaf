import {useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState} from 'react'
import {useQuery} from '@tanstack/react-query'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {copyText, errorText, gitApi} from './api'
import {
  buildBreadcrumbSegments,
  buildConnectorPath,
  mapPiecewiseY,
  parseSplitDiff,
  parseUnifiedDiff,
  type DiffChangeBlock,
  type DiffPaneRow,
  type SplitDiffModel,
  type YAnchor,
} from './diffView'

const GUTTER_WIDTH = 44

interface MeasuredBlockRect {
  index: number
  kind: DiffChangeBlock['kind']
  ly0: number
  ly1: number
  ry0: number
  ry1: number
}

interface MeasuredLayout {
  blocks: MeasuredBlockRect[]
  anchors: YAnchor[]
}

function renderRowContent(row: DiffPaneRow) {
  if (!row.segments || row.segments.length === 0) return row.text || ' '
  return row.segments.map((seg, idx) =>
    seg.changed ? <mark className="diff-inline-change" key={idx}>{seg.text}</mark> : <span key={idx}>{seg.text}</span>,
  )
}

function measurePaneRowBounds(container: HTMLElement, start: number, end: number): [number, number] {
  const rows = container.querySelectorAll<HTMLElement>('[data-row-idx]')
  if (!rows.length) return [0, 0]
  if (start < end) {
    const first = rows[Math.min(start, rows.length - 1)]
    const last = rows[Math.min(end - 1, rows.length - 1)]
    return [first.offsetTop, last.offsetTop + last.offsetHeight]
  }
  // 0-line seam (insertion on right or deletion on left)
  if (start <= 0) return [rows[0].offsetTop, rows[0].offsetTop]
  const prev = rows[Math.min(start - 1, rows.length - 1)]
  const seamY = prev.offsetTop + prev.offsetHeight
  return [seamY, seamY]
}

function measureRowTop(container: HTMLElement, idx: number): number {
  const rows = container.querySelectorAll<HTMLElement>('[data-row-idx]')
  if (!rows.length) return 0
  if (idx <= 0) return rows[0].offsetTop
  if (idx >= rows.length) {
    const last = rows[rows.length - 1]
    return last.offsetTop + last.offsetHeight
  }
  return rows[idx].offsetTop
}

function SplitDiffCanvas({
  model,
  activeBlock,
  onSelectBlock,
  leftScrollRef,
  rightScrollRef,
}: {
  model: SplitDiffModel
  activeBlock: number
  onSelectBlock: (idx: number) => void
  leftScrollRef: React.RefObject<HTMLDivElement | null>
  rightScrollRef: React.RefObject<HTMLDivElement | null>
}) {
  const bodyRef = useRef<HTMLDivElement>(null)
  const layoutRef = useRef<MeasuredLayout>({blocks: [], anchors: []})
  const syncingRef = useRef<'left' | 'right' | null>(null)
  const rafRef = useRef<number>(0)
  const [viewport, setViewport] = useState({height: 360, scrollL: 0, scrollR: 0})
  const [measuredVersion, setMeasuredVersion] = useState(0)

  // Map seam hairlines for 0-height insertions/deletions so the opposite pane shows the crisp line.
  const leftSeams = useMemo(() => {
    const after = new Map<number, DiffChangeBlock['kind']>()
    let beforeFirst: DiffChangeBlock['kind'] | null = null
    for (const b of model.blocks) {
      if (b.leftStart === b.leftEnd) {
        if (b.leftStart === 0) beforeFirst = b.kind
        else after.set(b.leftStart - 1, b.kind)
      }
    }
    return {after, beforeFirst}
  }, [model.blocks])

  const rightSeams = useMemo(() => {
    const after = new Map<number, DiffChangeBlock['kind']>()
    let beforeFirst: DiffChangeBlock['kind'] | null = null
    for (const b of model.blocks) {
      if (b.rightStart === b.rightEnd) {
        if (b.rightStart === 0) beforeFirst = b.kind
        else after.set(b.rightStart - 1, b.kind)
      }
    }
    return {after, beforeFirst}
  }, [model.blocks])

  const measure = useCallback(() => {
    const leftEl = leftScrollRef.current
    const rightEl = rightScrollRef.current
    if (!leftEl || !rightEl) return
    const blocks: MeasuredBlockRect[] = model.blocks.map(b => {
      const [ly0, ly1] = measurePaneRowBounds(leftEl, b.leftStart, b.leftEnd)
      const [ry0, ry1] = measurePaneRowBounds(rightEl, b.rightStart, b.rightEnd)
      return {index: b.index, kind: b.kind, ly0, ly1, ry0, ry1}
    })
    const anchors: YAnchor[] = model.anchors.map(a => ({
      leftY: measureRowTop(leftEl, a.leftIndex),
      rightY: measureRowTop(rightEl, a.rightIndex),
    }))
    layoutRef.current = {blocks, anchors}
    setViewport({
      height: Math.max(120, bodyRef.current?.clientHeight || leftEl.clientHeight || 360),
      scrollL: leftEl.scrollTop,
      scrollR: rightEl.scrollTop,
    })
    setMeasuredVersion(v => v + 1)
  }, [model, leftScrollRef, rightScrollRef])

  useLayoutEffect(() => {
    measure()
    const body = bodyRef.current
    if (!body || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(() => measure())
    ro.observe(body)
    return () => ro.disconnect()
  }, [measure])

  useEffect(() => () => cancelAnimationFrame(rafRef.current), [])

  const scheduleViewportUpdate = useCallback(() => {
    if (rafRef.current) return
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = 0
      const leftEl = leftScrollRef.current
      const rightEl = rightScrollRef.current
      if (!leftEl || !rightEl) return
      setViewport({
        height: Math.max(120, bodyRef.current?.clientHeight || leftEl.clientHeight || 360),
        scrollL: leftEl.scrollTop,
        scrollR: rightEl.scrollTop,
      })
    })
  }, [leftScrollRef, rightScrollRef])

  const handleScroll = useCallback((side: 'left' | 'right') => {
    if (syncingRef.current && syncingRef.current !== side) return
    const leftEl = leftScrollRef.current
    const rightEl = rightScrollRef.current
    if (!leftEl || !rightEl) return
    const anchors = layoutRef.current.anchors
    const focusOffset = Math.min(96, Math.round(leftEl.clientHeight * 0.25))

    syncingRef.current = side
    if (side === 'left') {
      const targetY = mapPiecewiseY(leftEl.scrollTop + focusOffset, anchors, 'leftToRight') - focusOffset
      const maxScroll = Math.max(0, rightEl.scrollHeight - rightEl.clientHeight)
      rightEl.scrollTop = Math.max(0, Math.min(maxScroll, targetY))
    } else {
      const targetY = mapPiecewiseY(rightEl.scrollTop + focusOffset, anchors, 'rightToLeft') - focusOffset
      const maxScroll = Math.max(0, leftEl.scrollHeight - leftEl.clientHeight)
      leftEl.scrollTop = Math.max(0, Math.min(maxScroll, targetY))
    }
    scheduleViewportUpdate()
    requestAnimationFrame(() => {
      if (syncingRef.current === side) syncingRef.current = null
    })
  }, [leftScrollRef, rightScrollRef, scheduleViewportUpdate])

  const jumpToBlock = useCallback((idx: number) => {
    const leftEl = leftScrollRef.current
    const rightEl = rightScrollRef.current
    const rect = layoutRef.current.blocks[idx]
    if (!leftEl || !rightEl || !rect) return
    const pad = Math.min(72, Math.round(leftEl.clientHeight * 0.2))
    syncingRef.current = 'left'
    leftEl.scrollTo({top: Math.max(0, rect.ly0 - pad), behavior: 'smooth'})
    rightEl.scrollTo({top: Math.max(0, rect.ry0 - pad), behavior: 'smooth'})
    setTimeout(() => {
      if (syncingRef.current === 'left') syncingRef.current = null
      scheduleViewportUpdate()
    }, 260)
  }, [leftScrollRef, rightScrollRef, scheduleViewportUpdate])

  const prevBlockRef = useRef(-1)
  useEffect(() => {
    if (activeBlock >= 0 && activeBlock !== prevBlockRef.current) {
      prevBlockRef.current = activeBlock
      jumpToBlock(activeBlock)
    }
  }, [activeBlock, jumpToBlock])

  // Reset scroll tracking when model switches to a new file.
  useEffect(() => {
    prevBlockRef.current = -1
  }, [model])

  // Recompute visible connector paths using measured block bounds + current scroll offsets.
  const connectors = useMemo(() => {
    void measuredVersion
    const {height, scrollL, scrollR} = viewport
    const margin = 48
    return layoutRef.current.blocks
      .map(b => {
        const ly0 = b.ly0 - scrollL
        const ly1 = b.ly1 - scrollL
        const ry0 = b.ry0 - scrollR
        const ry1 = b.ry1 - scrollR
        if (Math.max(ly1, ry1) < -margin || Math.min(ly0, ry0) > height + margin) return null
        return {
          index: b.index,
          kind: b.kind,
          geom: buildConnectorPath(ly0, ly1, ry0, ry1, GUTTER_WIDTH),
        }
      })
      .filter((c): c is NonNullable<typeof c> => c !== null)
  }, [viewport, measuredVersion])

  return (
    <div className="split-diff-body" ref={bodyRef}>
      <div
        className="split-diff-pane split-diff-left"
        ref={leftScrollRef}
        onScroll={() => handleScroll('left')}
      >
        <div className="split-diff-rows">
          {model.leftRows.length === 0 ? (
            <div className="split-diff-empty-side">{tr('（无旧版本内容）')}</div>
          ) : (
            model.leftRows.map((row, i) => (
              <div
                key={i}
                data-row-idx={i}
                className="split-row"
                data-kind={row.kind}
                data-active={row.blockIndex !== undefined && row.blockIndex === activeBlock ? 'true' : undefined}
                data-seam-after={leftSeams.after.get(i)}
                data-seam-before={i === 0 ? leftSeams.beforeFirst || undefined : undefined}
                onClick={row.blockIndex !== undefined ? () => onSelectBlock(row.blockIndex!) : undefined}
              >
                <span className="split-text">{renderRowContent(row)}</span>
                <span className="split-ln">{row.lineNum ?? ''}</span>
              </div>
            ))
          )}
        </div>
      </div>

      <div className="split-diff-gutter" aria-hidden="true">
        <svg
          className="split-diff-svg"
          width={GUTTER_WIDTH}
          height={viewport.height}
          viewBox={`0 0 ${GUTTER_WIDTH} ${viewport.height}`}
          preserveAspectRatio="none"
        >
          {connectors.map(c => (
            <g
              key={c.index}
              className="split-connector"
              data-kind={c.kind}
              data-active={c.index === activeBlock ? 'true' : undefined}
              onClick={() => onSelectBlock(c.index)}
            >
              <path className="split-connector-fill" d={c.geom.fill} />
              <path className="split-connector-edge" d={c.geom.topStroke} />
              <path className="split-connector-edge" d={c.geom.bottomStroke} />
            </g>
          ))}
        </svg>
      </div>

      <div
        className="split-diff-pane split-diff-right"
        ref={rightScrollRef}
        onScroll={() => handleScroll('right')}
      >
        <div className="split-diff-rows">
          {model.rightRows.length === 0 ? (
            <div className="split-diff-empty-side">{tr('（文件已删除）')}</div>
          ) : (
            model.rightRows.map((row, i) => (
              <div
                key={i}
                data-row-idx={i}
                className="split-row"
                data-kind={row.kind}
                data-active={row.blockIndex !== undefined && row.blockIndex === activeBlock ? 'true' : undefined}
                data-seam-after={rightSeams.after.get(i)}
                data-seam-before={i === 0 ? rightSeams.beforeFirst || undefined : undefined}
                onClick={row.blockIndex !== undefined ? () => onSelectBlock(row.blockIndex!) : undefined}
              >
                <span className="split-ln">{row.lineNum ?? ''}</span>
                <span className="split-text">{renderRowContent(row)}</span>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  )
}

export function GitDiffModal({
  close,
  onOpenNote,
  onOpenCommit,
}: {
  close: () => void
  onOpenNote?: (path: string) => void
  onOpenCommit?: () => void
}) {
  const {data, error, isFetching, refetch} = useQuery({
    queryKey: ['git-diff'],
    queryFn: ({signal}) => gitApi.diff(signal),
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })

  const [selectedIdx, setSelectedIdx] = useState(0)
  const [viewMode, setViewMode] = useState<'split' | 'unified'>('split')
  const [activeBlock, setActiveBlock] = useState(0)
  const [pendingG, setPendingG] = useState(false)
  const [copiedPath, setCopiedPath] = useState(false)
  const listRef = useRef<HTMLDivElement>(null)
  const patchRef = useRef<HTMLDivElement>(null)
  const leftScrollRef = useRef<HTMLDivElement>(null)
  const rightScrollRef = useRef<HTMLDivElement>(null)
  const gTimer = useRef<number | undefined>(undefined)
  const copyTimer = useRef<number | undefined>(undefined)

  const files = useMemo(() => data?.files || [], [data?.files])
  const safeIdx = files.length ? Math.min(selectedIdx, files.length - 1) : -1
  const selected = safeIdx >= 0 ? files[safeIdx] : null
  const isMarkdown = !!selected && /\.md$/i.test(selected.path)

  const totals = useMemo(
    () => files.reduce((acc, f) => ({add: acc.add + f.additions, del: acc.del + f.deletions}), {add: 0, del: 0}),
    [files],
  )

  const splitModel = useMemo(() => (selected ? parseSplitDiff(selected.patch) : null), [selected])
  const unifiedLines = useMemo(
    () => (selected && viewMode === 'unified' ? parseUnifiedDiff(selected.patch) : []),
    [selected, viewMode],
  )

  const blockCount = splitModel?.blocks.length || 0
  const safeBlock = blockCount > 0 ? Math.min(activeBlock, blockCount - 1) : -1

  const breadcrumbs = useMemo(() => {
    if (!selected) return []
    return buildBreadcrumbSegments(data?.repo_name || data?.branch || 'Repo', selected.path)
  }, [data?.repo_name, data?.branch, selected])

  useEffect(() => () => {
    window.clearTimeout(gTimer.current)
    window.clearTimeout(copyTimer.current)
  }, [])

  useEffect(() => {
    if (safeIdx < 0) return
    listRef.current?.querySelector<HTMLElement>(`[data-diff-idx="${safeIdx}"]`)?.scrollIntoView({block: 'nearest'})
    patchRef.current?.scrollTo({top: 0})
    leftScrollRef.current?.scrollTo({top: 0})
    rightScrollRef.current?.scrollTo({top: 0})
  }, [safeIdx])

  const selectFile = useCallback((nextIdx: number) => {
    setSelectedIdx(nextIdx)
    setActiveBlock(0)
  }, [])

  const stepBlock = useCallback((delta: number) => {
    if (!blockCount) return
    setActiveBlock(i => (i + delta + blockCount) % blockCount)
  }, [blockCount])

  const clearPendingG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(false)
  }, [])

  const armG = useCallback(() => {
    window.clearTimeout(gTimer.current)
    setPendingG(true)
    gTimer.current = window.setTimeout(() => setPendingG(false), 1200)
  }, [])

  const openSelectedNote = useCallback(() => {
    if (!selected || !isMarkdown || !onOpenNote) return
    const p = selected.path
    close()
    onOpenNote(p)
  }, [selected, isMarkdown, onOpenNote, close])

  const copyBreadcrumbPath = useCallback((path: string) => {
    if (!path) return
    void copyText(path).then(() => {
      setCopiedPath(true)
      window.clearTimeout(copyTimer.current)
      copyTimer.current = window.setTimeout(() => setCopiedPath(false), 1200)
    })
  }, [])

  const scrollActiveDiff = useCallback((delta: number) => {
    if (viewMode === 'unified') {
      patchRef.current?.scrollBy({top: delta, behavior: 'smooth'})
    } else {
      leftScrollRef.current?.scrollBy({top: delta, behavior: 'smooth'})
    }
  }, [viewMode])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return
      const mod = e.ctrlKey || e.metaKey
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        clearPendingG()
        close()
        return
      }
      if (mod && (e.key === 'd' || e.key === 'u')) {
        e.preventDefault()
        e.stopPropagation()
        const el = viewMode === 'unified' ? patchRef.current : leftScrollRef.current
        if (el) scrollActiveDiff((e.key === 'd' ? 1 : -1) * Math.max(180, Math.round(el.clientHeight * 0.5)))
        return
      }
      if (mod || e.altKey) return

      if (pendingG) {
        clearPendingG()
        if (e.code === 'Space' || e.key === ' ') {
          e.preventDefault()
          e.stopPropagation()
          openSelectedNote()
          return
        }
        if (e.key === 'g') {
          e.preventDefault()
          e.stopPropagation()
          selectFile(0)
          return
        }
      }

      if (e.key === 'g') { e.preventDefault(); e.stopPropagation(); armG(); return }
      if (e.key === 'G') { e.preventDefault(); e.stopPropagation(); if (files.length) selectFile(files.length - 1); return }
      if (e.key === 'j' || e.key === 'ArrowDown') {
        e.preventDefault()
        e.stopPropagation()
        if (files.length) selectFile((safeIdx + 1) % files.length)
        return
      }
      if (e.key === 'k' || e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        if (files.length) selectFile((safeIdx - 1 + files.length) % files.length)
        return
      }
      if (e.key === 'n' || e.key === ']') {
        e.preventDefault()
        e.stopPropagation()
        stepBlock(1)
        return
      }
      if (e.key === 'p' || e.key === '[') {
        e.preventDefault()
        e.stopPropagation()
        stepBlock(-1)
        return
      }
      if (e.key === 'J' || e.key === 'K') {
        e.preventDefault()
        e.stopPropagation()
        scrollActiveDiff(e.key === 'J' ? 160 : -160)
        return
      }
      if (e.key === 'v') {
        e.preventDefault()
        e.stopPropagation()
        setViewMode(m => (m === 'split' ? 'unified' : 'split'))
        return
      }
      if (e.key === 'Enter') {
        if (isMarkdown) {
          e.preventDefault()
          e.stopPropagation()
          openSelectedNote()
        }
        return
      }
      if (e.key === 'c' && onOpenCommit) {
        e.preventDefault()
        e.stopPropagation()
        onOpenCommit()
        return
      }
      if (e.key === 'r') {
        e.preventDefault()
        e.stopPropagation()
        void refetch()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [files.length, safeIdx, isMarkdown, viewMode, pendingG, clearPendingG, armG, openSelectedNote, onOpenCommit, refetch, close, selectFile, stepBlock, scrollActiveDiff])

  return (
    <Modal title={tr('Git Diff 变更差异')} close={close} className="git-diff-modal">
      <header className="git-head">
        <div className="git-head-title">
          <h2>Git Diff</h2>
          {data?.branch && (
            <span className="git-branch-pill">
              <Icon name="gitBranch" />
              <code>{data.branch}</code>
            </span>
          )}
          {files.length > 0 && (
            <span className="git-diff-totals">
              <span>{tr('{0} 个文件', files.length)}</span>
              <em className="diff-add-stat">+{totals.add}</em>
              <em className="diff-del-stat">-{totals.del}</em>
            </span>
          )}
        </div>
        <div className="git-head-actions">
          {pendingG && <kbd className="rel-picker-pending">g …</kbd>}
          {onOpenCommit && (
            <button type="button" className="plain-button" onClick={onOpenCommit} title={tr('打开提交面板 (c)')}>
              {tr('去提交')} <kbd>c</kbd>
            </button>
          )}
          <button type="button" className="icon-button" disabled={isFetching} aria-label={tr('刷新 Git Diff')} onClick={() => void refetch()}>
            <Icon name="refresh" />
          </button>
          <button type="button" className="icon-button" aria-label={tr('关闭 Git Diff')} onClick={close}>
            <Icon name="close" />
          </button>
        </div>
      </header>

      <div className="git-diff-body">
        {error ? (
          <p className="inline-error git-empty" role="alert">{errorText(error)}</p>
        ) : !data && isFetching ? (
          <p className="git-empty" role="status">{tr('正在读取 Git Diff…')}</p>
        ) : !data?.is_repo ? (
          <p className="git-empty">{data?.error || tr('当前知识库目录不是 Git 仓库。')}</p>
        ) : files.length === 0 ? (
          <p className="git-empty">{tr('工作区干净，没有差异变更。')}</p>
        ) : (
          <>
            <div className="git-diff-files" ref={listRef} role="listbox" aria-label={tr('变更文件列表')}>
              {files.map((f, idx) => {
                const active = idx === safeIdx
                const slash = f.path.lastIndexOf('/')
                const name = slash >= 0 ? f.path.slice(slash + 1) : f.path
                const dir = slash >= 0 ? f.path.slice(0, slash) : ''
                return (
                  <button
                    key={f.path}
                    type="button"
                    data-diff-idx={idx}
                    role="option"
                    aria-selected={active}
                    className="git-diff-file-row"
                    onClick={() => selectFile(idx)}
                    onDoubleClick={() => { if (/\.md$/i.test(f.path) && onOpenNote) { close(); onOpenNote(f.path) } }}
                  >
                    <code className="git-file-status" data-code={f.status}>{f.status}</code>
                    <span className="git-diff-file-copy">
                      <strong>{name}</strong>
                      {dir && <small>{dir}</small>}
                    </span>
                    <span className="git-diff-file-stats">
                      {f.additions > 0 && <em className="diff-add-stat">+{f.additions}</em>}
                      {f.deletions > 0 && <em className="diff-del-stat">-{f.deletions}</em>}
                    </span>
                  </button>
                )
              })}
            </div>

            <div className="git-diff-pane">
              {selected && (
                <>
                  <div className="git-diff-split-head" data-mode={viewMode}>
                    <div className="git-diff-side-label git-diff-side-left">
                      <span className="git-diff-ref-tag">
                        <Icon name="lock" />
                        <span>{selected.status === '??' ? tr('未跟踪') : 'HEAD'}</span>
                        {selected.status !== '??' && data?.head_commit && <code>{data.head_commit}</code>}
                      </span>
                      <code className="git-diff-head-path" title={selected.path}>{selected.path}</code>
                    </div>
                    <div className="git-diff-side-label git-diff-side-right">
                      <span className="git-diff-worktree-label">
                        {selected.status === 'D' ? tr('已删除') : tr('工作区')}
                      </span>
                      <div className="git-diff-pane-tools">
                        {blockCount > 0 && (
                          <span className="git-diff-hunk-counter" title={tr('当前差异块')}>
                            {safeBlock + 1}/{blockCount}
                          </span>
                        )}
                        <span className="git-diff-file-stats">
                          {selected.additions > 0 && <em className="diff-add-stat">+{selected.additions}</em>}
                          {selected.deletions > 0 && <em className="diff-del-stat">-{selected.deletions}</em>}
                        </span>
                        {viewMode === 'split' && blockCount > 0 && (
                          <span className="git-diff-nav-group">
                            <button type="button" className="icon-button" aria-label={tr('上一处差异')} title={tr('上一处差异 (p / [)')} onClick={() => stepBlock(-1)}>
                              <Icon name="up" />
                            </button>
                            <button type="button" className="icon-button" aria-label={tr('下一处差异')} title={tr('下一处差异 (n / ])')} onClick={() => stepBlock(1)}>
                              <Icon name="down" />
                            </button>
                          </span>
                        )}
                        {files.length > 1 && (
                          <span className="git-diff-nav-group">
                            <button type="button" className="icon-button" aria-label={tr('上一个文件')} title={tr('上一个文件 (k)')} onClick={() => selectFile((safeIdx - 1 + files.length) % files.length)}>
                              <Icon name="left" />
                            </button>
                            <button type="button" className="icon-button" aria-label={tr('下一个文件')} title={tr('下一个文件 (j)')} onClick={() => selectFile((safeIdx + 1) % files.length)}>
                              <Icon name="right" />
                            </button>
                          </span>
                        )}
                        <button
                          type="button"
                          className="icon-button"
                          aria-pressed={viewMode === 'split'}
                          aria-label={viewMode === 'split' ? tr('切换单栏差异') : tr('切换双栏对比')}
                          title={viewMode === 'split' ? tr('切换单栏差异 (v)') : tr('切换双栏对比 (v)')}
                          onClick={() => setViewMode(m => (m === 'split' ? 'unified' : 'split'))}
                        >
                          <Icon name="splitView" />
                        </button>
                        {isMarkdown && onOpenNote && (
                          <button type="button" className="plain-button git-diff-open-btn" onClick={openSelectedNote} title={tr('打开笔记 (g SPC)')}>
                            {tr('打开')} <kbd>g SPC</kbd>
                          </button>
                        )}
                      </div>
                    </div>
                  </div>

                  {viewMode === 'split' ? (
                    splitModel?.binaryNote ? (
                      <p className="git-empty">{splitModel.binaryNote}</p>
                    ) : !splitModel || (!splitModel.leftRows.length && !splitModel.rightRows.length) ? (
                      <p className="git-empty">{tr('无可显示的文本差异。')}</p>
                    ) : (
                      <SplitDiffCanvas
                        key={selected.path}
                        model={splitModel}
                        activeBlock={safeBlock}
                        onSelectBlock={setActiveBlock}
                        leftScrollRef={leftScrollRef}
                        rightScrollRef={rightScrollRef}
                      />
                    )
                  ) : (
                    <div className="git-diff-code" ref={patchRef}>
                      {unifiedLines.length === 0 ? (
                        <p className="git-empty">{tr('无可显示的文本差异。')}</p>
                      ) : (
                        unifiedLines.map((line, i) => (
                          <div className="diff-line" data-kind={line.kind} key={i}>
                            <span className="diff-ln">{line.oldNum}</span>
                            <span className="diff-ln">{line.newNum}</span>
                            <span className="diff-text">{line.text || ' '}</span>
                          </div>
                        ))
                      )}
                    </div>
                  )}
                </>
              )}
            </div>
          </>
        )}
      </div>

      <footer className="git-foot git-diff-foot">
        <nav className="path-breadcrumb" aria-label={tr('文件路径面包屑')}>
          {breadcrumbs.map((seg, idx) => (
            <span className="breadcrumb-part" key={`${seg.path}-${idx}`}>
              {idx > 0 && <span className="breadcrumb-sep" aria-hidden="true">›</span>}
              <button
                type="button"
                className="breadcrumb-btn"
                data-current={seg.isFile || undefined}
                title={seg.isFile ? tr('复制路径：{0}', seg.path) : seg.path || seg.label}
                onClick={() => copyBreadcrumbPath(seg.path || selected?.path || '')}
              >
                {seg.label}
              </button>
            </span>
          ))}
          {copiedPath && <span className="breadcrumb-copied">{tr('已复制')}</span>}
        </nav>
        <div className="git-diff-hints">
          <span><kbd>j</kbd><kbd>k</kbd>{tr(' 文件')}</span>
          <span><kbd>n</kbd><kbd>p</kbd>{tr(' 差异块')}</span>
          <span><kbd>v</kbd>{tr(' 分栏')}</span>
          <span><kbd>c</kbd>{tr(' 提交')}</span>
          <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
        </div>
      </footer>
    </Modal>
  )
}
