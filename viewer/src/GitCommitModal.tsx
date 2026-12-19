import {useEffect, useMemo, useRef, useState} from 'react'
import {useQuery} from '@tanstack/react-query'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {errorText, gitApi, type GitActionResult} from './api'

export function GitCommitModal({
  close,
  onPulled,
  onMessage,
  onOpenDiff,
}: {
  close: () => void
  onPulled?: () => void
  onMessage?: (msg: string) => void
  onOpenDiff?: () => void
}) {
  const {data: status, error, isFetching, refetch} = useQuery({
    queryKey: ['git-status'],
    queryFn: ({signal}) => gitApi.status(signal),
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  const [message, setMessage] = useState('')
  const [deselected, setDeselected] = useState<ReadonlySet<string>>(() => new Set())
  const [busy, setBusy] = useState<'commit' | 'commit-push' | 'pull' | 'push' | null>(null)
  const [result, setResult] = useState<GitActionResult | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  const files = status?.files || []
  const selectedFiles = useMemo(
    () => files.filter(f => !deselected.has(f.path)).map(f => f.path),
    [files, deselected],
  )
  const allSelected = files.length > 0 && selectedFiles.length === files.length

  useEffect(() => {
    if (status?.is_repo) inputRef.current?.focus()
  }, [status?.is_repo])

  const toggleFile = (path: string) => {
    setDeselected(prev => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }

  const toggleAll = () => {
    if (allSelected) setDeselected(new Set(files.map(f => f.path)))
    else setDeselected(new Set())
  }

  const runCommit = async (andPush: boolean) => {
    const trimmed = message.trim()
    if (!trimmed || busy || !selectedFiles.length) return
    setBusy(andPush ? 'commit-push' : 'commit')
    setResult(null)
    try {
      const commitFiles = allSelected ? [] : selectedFiles
      const res = await gitApi.commit(trimmed, commitFiles)
      if (!res.ok) {
        setResult(res)
        return
      }
      setMessage('')
      setDeselected(new Set())
      if (andPush) {
        const pushRes = await gitApi.push()
        if (!pushRes.ok) {
          setResult(pushRes)
          void refetch()
          return
        }
        onMessage?.(`${res.summary} · ${pushRes.summary}`)
        close()
        return
      }
      setResult(res)
      onMessage?.(res.summary)
      void refetch()
    } catch (e) {
      setResult({ok: false, action: 'commit', summary: '', error: errorText(e)})
    } finally {
      setBusy(null)
    }
  }

  const runPull = async () => {
    if (busy) return
    setBusy('pull')
    setResult(null)
    try {
      const res = await gitApi.pull()
      setResult(res)
      if (res.ok) {
        onPulled?.()
        onMessage?.(res.summary)
      }
      void refetch()
    } catch (e) {
      setResult({ok: false, action: 'pull', summary: '', error: errorText(e)})
    } finally {
      setBusy(null)
    }
  }

  const runPush = async () => {
    if (busy) return
    setBusy('push')
    setResult(null)
    try {
      const res = await gitApi.push()
      setResult(res)
      if (res.ok) onMessage?.(res.summary)
      void refetch()
    } catch (e) {
      setResult({ok: false, action: 'push', summary: '', error: errorText(e)})
    } finally {
      setBusy(null)
    }
  }

  return (
    <Modal title={tr('Git 提交与同步')} close={close} className="git-commit-modal">
      <header className="git-head">
        <div className="git-head-title">
          <h2>{tr('Git 提交与同步')}</h2>
          {status?.branch && (
            <span className="git-branch-pill" title={status.upstream || status.repo_root}>
              <code>{status.branch}</code>
              {status.ahead > 0 && <em className="git-ahead">↑{status.ahead}</em>}
              {status.behind > 0 && <em className="git-behind">↓{status.behind}</em>}
            </span>
          )}
        </div>
        <div className="git-head-actions">
          {status?.is_repo && (
            <>
              {onOpenDiff && (
                <button type="button" className="plain-button" disabled={!!busy} onClick={onOpenDiff} title={tr('查看 Git Diff（SPC g d）')}>
                  Diff
                </button>
              )}
              <button type="button" className="plain-button" disabled={!!busy} onClick={() => void runPull()} title={tr('Git Pull（SPC g p）')}>
                {busy === 'pull' ? tr('拉取中…') : 'Pull'}
              </button>
              <button type="button" className="plain-button" disabled={!!busy} onClick={() => void runPush()} title={tr('Git Push（SPC g P）')}>
                {busy === 'push' ? tr('推送中…') : 'Push'}
              </button>
            </>
          )}
          <button type="button" className="icon-button" disabled={isFetching || !!busy} aria-label={tr('刷新 Git 状态')} onClick={() => void refetch()}>
            <Icon name="refresh" />
          </button>
          <button type="button" className="icon-button" aria-label={tr('关闭 Git 面板')} onClick={close}>
            <Icon name="close" />
          </button>
        </div>
      </header>

      <div className="git-body">
        {error ? (
          <p className="inline-error git-empty" role="alert">{errorText(error)}</p>
        ) : !status && isFetching ? (
          <p className="git-empty" role="status">{tr('正在读取 Git 状态…')}</p>
        ) : !status?.is_repo ? (
          <p className="git-empty">{status?.error || tr('当前知识库目录不是 Git 仓库。')}</p>
        ) : (
          <>
            <form
              className="git-form"
              onSubmit={e => {
                e.preventDefault()
                void runCommit(false)
              }}
            >
              <input
                ref={inputRef}
                type="text"
                className="git-msg-input"
                value={message}
                disabled={!!busy}
                aria-label={tr('提交说明')}
                placeholder={tr('输入提交说明（Ctrl+Enter 提交）…')}
                onChange={e => setMessage(e.currentTarget.value)}
                onKeyDown={e => {
                  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                    e.preventDefault()
                    void runCommit(e.shiftKey)
                  }
                }}
              />
              <div className="git-form-actions">
                <button
                  type="submit"
                  className="primary-button"
                  disabled={!!busy || !message.trim() || selectedFiles.length === 0}
                >
                  {busy === 'commit' ? tr('提交中…') : tr('提交 ({0})', selectedFiles.length)}
                </button>
                <button
                  type="button"
                  className="plain-button"
                  disabled={!!busy || !message.trim() || selectedFiles.length === 0}
                  onClick={() => void runCommit(true)}
                >
                  {busy === 'commit-push' ? tr('提交并推送中…') : tr('提交并推送')}
                </button>
              </div>
            </form>

            {result && (
              <div className="git-feedback" data-ok={result.ok || undefined} role={result.ok ? 'status' : 'alert'}>
                <strong>{result.ok ? result.summary : (result.error || tr('Git 操作失败'))}</strong>
                {result.output && <pre>{result.output}</pre>}
              </div>
            )}

            <div className="git-files-head">
              <span>{tr('变更文件（{0}）', files.length)}</span>
              {files.length > 0 && (
                <button type="button" className="text-button" onClick={toggleAll}>
                  {allSelected ? tr('取消全选') : tr('全选')}
                </button>
              )}
            </div>

            {files.length === 0 ? (
              <p className="git-empty">{tr('工作区干净，没有待提交的变更。')}</p>
            ) : (
              <ul className="git-files-list">
                {files.map(f => {
                  const checked = !deselected.has(f.path)
                  return (
                    <li key={f.path}>
                      <label>
                        <input type="checkbox" checked={checked} onChange={() => toggleFile(f.path)} />
                        <code className="git-file-status" data-code={f.status}>{f.status}</code>
                        <span className="git-file-path" title={f.path}>{f.path}</span>
                      </label>
                    </li>
                  )
                })}
              </ul>
            )}
          </>
        )}
      </div>

      <footer className="git-foot">
        <span><kbd>Ctrl+↩</kbd>{tr(' 提交')}</span>
        <span><kbd>SPC g p</kbd> Pull</span>
        <span><kbd>SPC g P</kbd> Push</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
