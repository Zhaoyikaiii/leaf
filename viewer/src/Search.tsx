import {useEffect, useId, useMemo, useRef, useState} from 'react'
import type {KeyboardEvent, ReactNode} from 'react'
import {post, errorText, type SearchItem, type Status} from './api'
import {quickOpen} from './quickOpen'
import {nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'

export function Modal({
  title,
  close,
  children,
  className = '',
}: {
  title: string
  close: () => void
  children: ReactNode
  className?: string
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      className={'modal ' + className}
      ref={ref}
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      onClick={(e) => {
        if (e.target !== e.currentTarget) return
        const r = e.currentTarget.getBoundingClientRect()
        if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close()
      }}
    >
      {children}
    </dialog>
  )
}

const modes = [
  {id: 'keyword', name: '全文', hint: '搜索标题、路径或正文', help: '输入关键词，查找当前知识库中的笔记。'},
  {id: 'hybrid', name: '混合', hint: '输入关键词或描述要找的内容', help: '同时查找原文匹配和含义相近的笔记。'},
  {id: 'semantic', name: '语义', hint: '用自己的话描述要找的内容', help: '输入一个问题，查找含义相近的笔记。'},
  {id: 'grep', name: '实时', hint: '逐行查找原文，区分大小写', help: '保留空格和大小写。点按 .* 启用正则表达式。'},
] as const

type Mode = (typeof modes)[number]['id']

export function Search({
  vectors,
  nodes,
  close,
  choose,
  openIndex,
  nodeTypes,
  revision,
}: {
  vectors?: Status['vectors']
  nodes: GlobalNode[]
  close: () => void
  choose: (p: string) => void
  openIndex: () => void
  nodeTypes: string[]
  revision: number
}) {
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const listId = useId()
  const [q, setQ] = useState('')
  const [mode, setMode] = useState<Mode>('keyword')
  const [regex, setRegex] = useState(false)
  const [nodeType, setNodeType] = useState('')
  const [composing, setComposing] = useState(false)
  const [active, setActive] = useState(0)
  const [response, setResponse] = useState<{items: SearchItem[]; error?: string} | null>(null)

  const term = mode === 'grep' ? q : q.trim()
  const useRegex = mode === 'grep' && regex
  const filter = nodeTypes.includes(nodeType) ? nodeType : ''
  const available = !!(vectors?.enabled && vectors.indexed > 0)
  const partial = available && vectors && vectors.indexed < vectors.total && (mode === 'hybrid' || mode === 'semantic')
  const needsIndex = mode === 'semantic' && !available
  const fallback = mode === 'hybrid' && !available
  const tooLong = Array.from(term).length > 1000
  const ready = !!term && !composing && !needsIndex && !tooLong
  const shortcuts = useMemo(
    () => (ready && (mode === 'keyword' || mode === 'hybrid') ? quickOpen(nodes, term, filter) : []),
    [ready, mode, nodes, term, filter]
  )
  const results = ready && response ? response.items : []
  const items: (GlobalNode & Partial<Pick<SearchItem, 'snippet' | 'line'>>)[] = response?.error
    ? []
    : shortcuts.length
      ? [...shortcuts, ...results.filter((hit) => !shortcuts.some((node) => node.path === hit.path))]
      : results
  const current = modes.find((m) => m.id === mode)!
  const hint = useRegex ? '输入正则表达式' : current.hint
  const help = useRegex
    ? '使用 Go 正则表达式逐行匹配原文。'
    : fallback
      ? '向量索引尚未就绪，当前使用全文搜索。'
      : current.help

  useEffect(() => {
    setActive(0)
    setResponse(null)
    if (!ready) return
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const result = await post<{items: SearchItem[]}>(
          'query',
          {
            q: term,
            mode,
            regex: useRegex || undefined,
            include_entities: filter ? [filter] : undefined,
          },
          controller.signal
        )
        if (!controller.signal.aborted) setResponse(result)
      } catch (e) {
        if (!controller.signal.aborted) {
          setResponse({items: [], error: errorText(e)})
        }
      }
    }, 140)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [term, mode, useRegex, filter, ready, fallback, revision])

  function navigate(e: KeyboardEvent<HTMLInputElement>) {
    // Safari may clear isComposing before sending the IME's final Enter.
    if (composing || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return
    if (e.key === 'Escape') {
      e.preventDefault()
      close()
    } else if (e.key === 'Enter' && items[active]) {
      e.preventDefault()
      choose(items[active].path)
    } else if (items.length && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault()
      const next = (active + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
      setActive(next)
      list.current?.children[next]?.scrollIntoView({block: 'nearest'})
    }
  }

  // Only highlight literal text. User regexes run exclusively in Leaf's Go engine.
  const literal =
    items.length && !useRegex && mode !== 'semantic'
      ? new RegExp(term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), mode === 'grep' ? 'u' : 'iu')
      : null
  function highlight(text: string) {
    const match = literal?.exec(text)
    if (!match) return text
    return (
      <>
        {text.slice(0, match.index)}
        <mark>{match[0]}</mark>
        {text.slice(match.index + match[0].length)}
      </>
    )
  }

  return (
    <Modal
      title="搜索笔记"
      close={() => {
        if (!composing) close()
      }}
      className="search-modal"
    >
      <div className="search-field">
        <Icon name="search" />
        <input
          ref={input}
          autoFocus
          aria-label="搜索笔记"
          placeholder={hint}
          value={q}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={!!items.length}
          aria-controls={items.length ? listId : undefined}
          aria-activedescendant={items[active] ? listId + '-' + active : undefined}
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          autoCapitalize="off"
          onChange={(e) => setQ(e.currentTarget.value)}
          onKeyDown={navigate}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={(e) => {
            setQ(e.currentTarget.value)
            setComposing(false)
          }}
        />
        <button className="icon-button" onClick={close} aria-label="关闭搜索">
          <Icon name="close" />
        </button>
      </div>
      <div className="search-modes" role="group" aria-label="搜索方式">
        {modes.map((m) => (
          <button
            key={m.id}
            aria-pressed={mode === m.id}
            title={m.hint}
            aria-label={m.name + '搜索'}
            onClick={() => {
              setMode(m.id)
              input.current?.focus()
            }}
          >
            {m.name}
          </button>
        ))}
        {mode === 'grep' && (
          <button
            className="search-regex"
            aria-pressed={regex}
            aria-label="正则表达式"
            title="使用正则表达式"
            onClick={() => {
              setRegex(!regex)
              input.current?.focus()
            }}
          >
            .*
          </button>
        )}
        {nodeTypes.length > 0 && (
          <select
            className="search-type"
            aria-label="笔记类型"
            value={filter}
            onChange={(e) => {
              setNodeType(e.currentTarget.value)
              input.current?.focus()
            }}
          >
            <option value="">全部类型</option>
            {nodeTypes.map((type) => (
              <option value={type} key={type}>
                {nodeTypeLabel(type)}
              </option>
            ))}
          </select>
        )}
      </div>

      {needsIndex ? (
        <div className="search-message">
          语义搜索需要向量索引。
          <button className="text-button" onClick={openIndex}>
            查看索引
          </button>
        </div>
      ) : composing ? (
        <p className="search-message">等待输入完成…</p>
      ) : tooLong ? (
        <p className="search-message" role="alert">
          搜索内容最多可输入 1,000 个字符。
        </p>
      ) : !term ? (
        <p className="search-message">{help}</p>
      ) : !response && !shortcuts.length ? (
        <p className="search-message" role="status">
          正在搜索…
        </p>
      ) : response?.error ? (
        <p className="search-message" role="alert" title={response.error}>
          {response.error.includes('invalid grep expression:')
            ? '正则表达式无效。请检查括号、转义字符和重复次数。'
            : response.error}
        </p>
      ) : !items.length ? (
        <p className="search-message" role="status">
          没有找到匹配的笔记。
        </p>
      ) : (
        <div ref={list} id={listId} className="search-results" role="listbox" aria-label="搜索结果">
          {items.map((item, i) => (
            <button
              className="search-result"
              key={item.path}
              id={listId + '-' + i}
              type="button"
              tabIndex={-1}
              role="option"
              aria-selected={i === active}
              onMouseDown={(e) => e.preventDefault()}
              onMouseMove={() => setActive(i)}
              onClick={() => choose(item.path)}
            >
              <Icon name="file" />
              <span>
                <strong>
                  {highlight(item.title || item.path)}
                  {i < shortcuts.length && <em>快速打开</em>}
                </strong>
                <small title={item.path}>
                  {highlight(item.path)}
                  {item.line ? ' · 第 ' + item.line + ' 行' : ''}
                </small>
                {item.snippet && <span className="snippet">{highlight(item.snippet)}</span>}
              </span>
              {i === active && (
                <kbd className="search-return" aria-hidden="true">
                  ↩
                </kbd>
              )}
            </button>
          ))}
        </div>
      )}
      <div className="search-footer">
        <span role="status">
          {items.length ? (response ? '显示 ' + items.length + ' 条结果' : '正在搜索正文…') : ''}
          {fallback && term ? ' 仅全文匹配' : ''}
        </span>
        {partial && (
          <button className="coverage" onClick={openIndex} title="语义检索仅覆盖已生成向量的文本块，点击查看索引">
            向量覆盖 {Math.min(99, Math.round((100 * vectors.indexed) / vectors.total))}%
          </button>
        )}
        <span>
          <kbd>↑</kbd>
          <kbd>↓</kbd> 选择
        </span>
        <span>
          <kbd>↩</kbd> 打开
        </span>
        <span>
          <kbd>esc</kbd> 关闭
        </span>
      </div>
    </Modal>
  )
}
