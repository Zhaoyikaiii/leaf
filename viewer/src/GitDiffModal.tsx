import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {useQuery} from '@tanstack/react-query'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {errorText, gitApi} from './api'

interface ParsedDiffLine {
  kind: 'meta' | 'hunk' | 'add' | 'del' | 'ctx'
  oldNum: string
  newNum: string
  text: string
}

function parseUnifiedDiff(patch: string): ParsedDiffLine[] {
  if (!patch) return []
  const lines = patch.replace(/\r\n/g, '\n').split('\n')
  const out: ParsedDiffLine[] = []
  let oldLine = 0
  let newLine = 0

  for (const line of lines) {
    if (line.startsWith('@@ ')) {
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line)
      if (m) {
        oldLine = Number(m[1])
        newLine = Number(m[2])
      }
      out.push({kind: 'hunk', oldNum: '', newNum: '', text: line})
    } else if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('new file mode ') ||
      line.startsWith('deleted file mode ') ||
      line.startsWith('rename ')
    ) {
      out.push({kind: 'meta', oldNum: '', newNum: '', text: line})
    } else if (line.startsWith('+')) {
      out.push({kind: 'add', oldNum: '', newNum: String(newLine++), text: line})
    } else if (line.startsWith('-')) {
      out.push({kind: 'del', oldNum: String(oldLine++), newNum: '', text: line})
    } else {
      const isNoNewline = line.startsWith('\\ ')
      out.push({
        kind: isNoNewline ? 'meta' : 'ctx',
        oldNum: isNoNewline || oldLine === 0 ? '' : String(oldLine++),
        newNum: isNoNewline || newLine === 0 ? '' : String(newLine++),
        text: line,
      })
    }
  }
  return out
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
  const [pendingG, setPendingG] = useState(false)
  const listRef = useRef<HTMLDivElement>(null)
  const patchRef = useRef<HTMLDivElement>(null)
  const gTimer = useRef<number | undefined>(undefined)

  const files = useMemo(() => data?.files || [], [data?.files])
  const safeIdx = files.length ? Math.min(selectedIdx, files.length - 1) : -1
  const selected = safeIdx >= 0 ? files[safeIdx] : null
  const isMarkdown = !!selected && /\.md$/i.test(selected.path)

  const totals = useMemo(
    () => files.reduce((acc, f) => ({add: acc.add + f.additions, del: acc.del + f.deletions}), {add: 0, del: 0}),
    [files],
  )

  const parsedLines = useMemo(() => (selected ? parseUnifiedDiff(selected.patch) : []), [selected])

  useEffect(() => () => window.clearTimeout(gTimer.current), [])

  useEffect(() => {
    if (safeIdx < 0) return
    listRef.current?.querySelector<HTMLElement>(`[data-diff-idx="${safeIdx}"]`)?.scrollIntoView({block: 'nearest'})
    patchRef.current?.scrollTo({top: 0})
  }, [safeIdx])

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
        const el = patchRef.current
        if (el) el.scrollBy({top: (e.key === 'd' ? 1 : -1) * Math.max(180, Math.round(el.clientHeight * 0.5)), behavior: 'smooth'})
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
          setSelectedIdx(0)
          return
        }
      }

      if (e.key === 'g') { e.preventDefault(); e.stopPropagation(); armG(); return }
      if (e.key === 'G') { e.preventDefault(); e.stopPropagation(); if (files.length) setSelectedIdx(files.length - 1); return }
      if (e.key === 'j' || e.key === 'ArrowDown') {
        e.preventDefault()
        e.stopPropagation()
        if (files.length) setSelectedIdx(i => (i + 1) % files.length)
        return
      }
      if (e.key === 'k' || e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        if (files.length) setSelectedIdx(i => (i - 1 + files.length) % files.length)
        return
      }
      if (e.key === 'J' || e.key === 'K') {
        e.preventDefault()
        e.stopPropagation()
        patchRef.current?.scrollBy({top: e.key === 'J' ? 140 : -140, behavior: 'smooth'})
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
  }, [files.length, isMarkdown, pendingG, clearPendingG, armG, openSelectedNote, onOpenCommit, refetch, close])

  return (
    <Modal title={tr('Git Diff 变更差异')} close={close} className="git-diff-modal">
      <header className="git-head">
        <div className="git-head-title">
          <h2>Git Diff</h2>
          {data?.branch && (
            <span className="git-branch-pill">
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
                    onMouseMove={() => setSelectedIdx(idx)}
                    onClick={() => setSelectedIdx(idx)}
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
                  <div className="git-diff-pane-head">
                    <code title={selected.path}>{selected.path}</code>
                    <span className="git-diff-file-stats">
                      {selected.additions > 0 && <em className="diff-add-stat">+{selected.additions}</em>}
                      {selected.deletions > 0 && <em className="diff-del-stat">-{selected.deletions}</em>}
                    </span>
                    {isMarkdown && onOpenNote && (
                      <button type="button" className="plain-button git-diff-open-btn" onClick={openSelectedNote}>
                        {tr('打开笔记')} <kbd>g SPC</kbd>
                      </button>
                    )}
                  </div>
                  <div className="git-diff-code" ref={patchRef}>
                    {parsedLines.length === 0 ? (
                      <p className="git-empty">{tr('无可显示的文本差异。')}</p>
                    ) : (
                      parsedLines.map((line, i) => (
                        <div className="diff-line" data-kind={line.kind} key={i}>
                          <span className="diff-ln">{line.oldNum}</span>
                          <span className="diff-ln">{line.newNum}</span>
                          <span className="diff-text">{line.text || ' '}</span>
                        </div>
                      ))
                    )}
                  </div>
                </>
              )}
            </div>
          </>
        )}
      </div>

      <footer className="git-foot">
        <span><kbd>j</kbd><kbd>k</kbd>{tr(' 切文件')}</span>
        <span><kbd>J</kbd><kbd>K</kbd> / <kbd>Ctrl+d/u</kbd>{tr(' 滚差异')}</span>
        <span><kbd>g SPC</kbd> / <kbd>↩</kbd>{tr(' 打开笔记')}</span>
        <span><kbd>c</kbd>{tr(' 提交')}</span>
        <span><kbd>r</kbd>{tr(' 刷新')}</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
