import {memo, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode} from 'react'
import {Desktop} from './mygo'
import {api, errorText, native, type Document} from './api'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {Reading} from './Reading'
import './cardContent.css'

export interface Connections {
  incoming: Map<string, string[]>
  outgoing: Map<string, string[]>
}

export interface NoteContentProps {
  note: GlobalNode
  cards: Map<string, GlobalNode>
  links: Connections
  revision: number
  open: (path: string) => void
}

export function CopyPath({path}: {path: string}) {
  const [state, setState] = useState<'idle' | 'busy' | 'done' | 'error'>('idle')
  useEffect(() => {
    if (state !== 'done' && state !== 'error') return
    const timer = window.setTimeout(() => setState('idle'), 2400)
    return () => window.clearTimeout(timer)
  }, [state])

  async function copy() {
    setState('busy')
    try {
      if (native) await Desktop.copyPath(path)
      else await navigator.clipboard.writeText(path)
      setState('done')
    } catch {
      setState('error')
    }
  }

  return (
    <button
      className="text-button copy-path"
      data-state={state}
      disabled={state === 'busy'}
      title={state === 'error' ? '无法写入剪贴板，请手动复制笔记路径' : '复制笔记路径'}
      onClick={copy}
    >
      <Icon name={state === 'done' ? 'check' : 'copy'} />
      <span aria-live="polite">{state === 'done' ? '已复制' : state === 'error' ? '复制失败' : '复制路径'}</span>
    </button>
  )
}

type BodyProps = Pick<NoteContentProps, 'revision' | 'open'> & {
  path: string
  count: number
  showLinks: () => void
}

const NoteBody = memo(function NoteBody({path, revision, open, count, showLinks}: BodyProps) {
  const [doc, setDoc] = useState<Document | null>(null)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    const ctl = new AbortController()
    setError('')
    api<Document>('/api/note?' + new URLSearchParams({path}), ctl.signal)
      .then((value) => {
        if (!ctl.signal.aborted) setDoc(value)
      })
      .catch((reason) => {
        if (!ctl.signal.aborted) {
          setDoc(null)
          setError(errorText(reason) || '无法读取笔记正文')
        }
      })
    return () => ctl.abort()
  }, [path, revision, retry])

  if (error)
    return (
      <div className="inline-error" role="alert">
        {error}
        <button className="text-button" onClick={() => setRetry((n) => n + 1)}>
          重新读取
        </button>
      </div>
    )
  if (!doc || doc.path !== path)
    return (
      <p className="empty-inline" role="status">
        正在读取正文…
      </p>
    )
  return (
    <Reading doc={doc} open={open}>
      <p className="empty-inline">这篇笔记还没有正文。</p>
      {count > 0 && (
        <button className="text-button show-note-links" onClick={showLinks}>
          <Icon name="link" />
          查看 {format(count)} 篇关联笔记
          <Icon name="right" />
        </button>
      )}
    </Reading>
  )
})

const pageSize = 35
const sections = [
  {key: 'outgoing', label: '链接到的笔记', empty: '这篇笔记尚未链接到其他笔记。'},
  {key: 'incoming', label: '反向链接', empty: '还没有其他笔记链接到这里。'},
] as const

type LinkProps = Pick<NoteContentProps, 'cards' | 'open'> & {
  paths: Record<keyof Connections, string[]>
}

const RelatedList = memo(function RelatedList({paths, cards, open, query}: LinkProps & {query: string}) {
  const [limits, setLimits] = useState({outgoing: pageSize, incoming: pageSize})
  const groups = useMemo(
    () =>
      sections.map((section) => {
        const all = paths[section.key]
        const matches = query
          ? all.filter(
              (path) => path.toLowerCase().includes(query) || cards.get(path)?.title.toLowerCase().includes(query)
            )
          : all
        return {...section, matches, total: all.length}
      }),
    [paths, cards, query]
  )

  if (query && groups.every(({matches}) => !matches.length))
    return (
      <p className="empty-inline" role="status">
        没有匹配的关联笔记。
      </p>
    )

  return groups.map(({key, label, empty, matches, total}) => {
    const remaining = matches.length - limits[key]
    return (
      <section className="edge-section" key={key}>
        <h3>
          <Icon name={key} />
          {label}
          <small>
            {format(matches.length)}
            {query && ' / ' + format(total)}
          </small>
        </h3>
        {!matches.length ? (
          <p className="empty-inline">{query ? '没有匹配的笔记。' : empty}</p>
        ) : (
          <ul>
            {matches.slice(0, limits[key]).map((path) => {
              const linked = cards.get(path)
              const title = linked?.title || path
              const type = nodeTypeLabel(linked?.node_type || 'note')
              return (
                <li key={path}>
                  <button
                    title={type + ' · ' + path}
                    aria-label={title + '，' + type + '，' + path}
                    onClick={() => open(path)}
                  >
                    {linked ? (
                      <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(linked)}} />
                    ) : (
                      <Icon name="file" />
                    )}
                    <span className="edge-title">{title}</span>
                    <Icon name="right" />
                  </button>
                </li>
              )
            })}
          </ul>
        )}
        {remaining > 0 && (
          <button className="text-button" onClick={() => setLimits((old) => ({...old, [key]: old[key] + pageSize}))}>
            显示更多（还剩 {format(remaining)} 篇）
          </button>
        )}
      </section>
    )
  })
})

function RelatedNotes(props: LinkProps) {
  const [search, setSearch] = useState('')
  const query = search.trim().toLowerCase()
  return (
    <>
      <label className="card-link-search">
        <Icon name="search" />
        <input
          type="search"
          aria-label="搜索关联笔记"
          placeholder="搜索标题或路径"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && search && !e.nativeEvent.isComposing) {
              e.preventDefault()
              e.stopPropagation()
              setSearch('')
            }
          }}
        />
      </label>
      <div className="note-scroll card-links-scroll" key={query}>
        <RelatedList {...props} query={query} />
      </div>
    </>
  )
}

type Tab = 'document' | 'connections'

// Mount on first visit. Hiding the panel preserves scrolling, open sections,
// pagination and the search input independently for every note on the board.
function Panel({id, visible, tab, children}: {id: string; visible: boolean; tab: Tab; children: ReactNode}) {
  const [visited, setVisited] = useState(visible)
  useEffect(() => {
    if (visible) setVisited(true)
  }, [visible])
  return (
    <div
      role="tabpanel"
      id={id}
      aria-labelledby={id + '-tab'}
      hidden={!visible}
      className={tab === 'document' ? 'note-scroll card-body-scroll' : 'card-links'}
      tabIndex={tab === 'document' ? 0 : undefined}
    >
      {(visible || visited) && children}
    </div>
  )
}

export function NotePanels({
  note,
  cards,
  links,
  revision,
  open,
  canvas = false,
}: NoteContentProps & {canvas?: boolean}) {
  const id = useId()
  const [tab, setTab] = useState<Tab>(canvas ? 'document' : 'connections')
  const paths = useMemo(
    () => ({
      outgoing: links.outgoing.get(note.path) || [],
      incoming: links.incoming.get(note.path) || [],
    }),
    [links, note.path]
  )
  const count = useMemo(() => new Set([...paths.outgoing, ...paths.incoming]).size, [paths])

  // Pan and zoom can change the board callback every frame. Keep the Markdown
  // subtree stable while dispatching to the most recent board selection.
  const openRef = useRef(open)
  useLayoutEffect(() => {
    openRef.current = open
  }, [open])
  const openNote = useCallback((path: string) => openRef.current(path), [])
  const select = useCallback(
    (next: Tab) => {
      setTab(next)
      document.getElementById(id + next + '-tab')?.focus({preventScroll: true})
    },
    [id]
  )
  const showLinks = useCallback(() => select('connections'), [select])
  const tabs: Tab[] = canvas ? ['document', 'connections'] : ['connections', 'document']

  return (
    <>
      <div className="card-tabs">
        <div className="note-tabs" role="tablist" aria-label="笔记内容">
          {tabs.map((view) => (
            <button
              role="tab"
              id={id + view + '-tab'}
              key={view}
              aria-selected={view === tab}
              aria-controls={id + view}
              tabIndex={view === tab ? 0 : -1}
              onClick={() => setTab(view)}
              onKeyDown={(e) => {
                if (e.altKey || e.metaKey || e.ctrlKey || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key))
                  return
                e.preventDefault()
                const next = e.key === 'Home' ? 0 : e.key === 'End' ? 1 : 1 - tabs.indexOf(view)
                select(tabs[next])
              }}
            >
              {canvas && <Icon name={view === 'document' ? 'file' : 'link'} />}
              {view === 'document' ? (
                '正文'
              ) : (
                <>
                  关联笔记<small title={format(count) + ' 篇笔记（双向链接只计一次）'}>{format(count)}</small>
                </>
              )}
            </button>
          ))}
        </div>
        {canvas && <CopyPath path={note.path} />}
      </div>
      <Panel id={id + 'document'} key={'doc:' + note.path} tab="document" visible={tab === 'document'}>
        <NoteBody path={note.path} revision={revision} open={openNote} count={count} showLinks={showLinks} />
      </Panel>
      <Panel id={id + 'connections'} key={'links:' + note.path} tab="connections" visible={tab === 'connections'}>
        <RelatedNotes paths={paths} cards={cards} open={openNote} />
      </Panel>
    </>
  )
}

export function CardContent({active, ...props}: NoteContentProps & {active: boolean}) {
  return (
    <div className="card-content" data-active={active}>
      <NotePanels key={props.note.path} {...props} canvas />
    </div>
  )
}
