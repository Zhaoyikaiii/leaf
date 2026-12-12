import {
  memo,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useSyncExternalStore,
  useState,
  type ReactNode,
  type CSSProperties,
} from 'react'
import {Desktop} from './mygo'
import {useDesk} from './desk'
import {native} from './api'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {CardEditor} from './CardEditor'
import {CardRelationQuery} from './CardRelationQuery'
import {projectTaskFolder} from './queryBuilder'
import {Properties} from './Properties'
import type {CanvasDraft} from './canvasDraft'
import {CanvasReading} from './CanvasReading'
import {ActiveReader} from './NoteOutline'
import './cardContent.css'

export interface Connections {
  incoming: Map<string, string[]>
  outgoing: Map<string, string[]>
}

interface NoteContentProps {
  note: GlobalNode
  cards: Map<string, GlobalNode>
  links: Connections
  revision: number
  open: (path: string) => void
}

function CopyPath({path}: {path: string}) {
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

function DraftAlerts({session}: {session: CanvasDraft}) {
  const {recover, conflict, busy, error, loadError} = session.snapshot()
  const [discard, setDiscard] = useState(false)
  useEffect(() => setDiscard(false), [error])
  return (
    <>
      {loadError && (
        <div className="draft-alert" role="alert">
          {loadError}
          <button onClick={() => void session.load()}>重新读取</button>
        </div>
      )}
      {recover && (
        <div className="draft-alert" role="alert">
          上次有未保存的草稿
          <button onClick={() => session.recover(true)}>恢复草稿</button>
          <button onClick={() => session.recover(false)}>放弃草稿</button>
        </div>
      )}
      {conflict && (
        <div className="draft-alert" role="alert">
          磁盘冲突 · 第 {conflict.difference.start_line} 行起
          <button disabled={busy} onClick={session.discard}>
            重新加载
          </button>
          <button disabled={busy} onClick={() => void session.save('overwrite')}>
            覆盖磁盘
          </button>
          <button disabled={busy} onClick={() => void session.save('copy')}>
            保留副本
          </button>
          <details>
            <summary>查看磁盘差异</summary>
            <pre>{conflict.difference.current}</pre>
          </details>
        </div>
      )}
      {error && (
        <div className="draft-alert" role="alert">
          {error}
          {!conflict && (
            <>
              <button disabled={busy} onClick={() => void session.save()}>
                重试
              </button>
              <button disabled={busy} onClick={() => void session.save('copy')}>
                另存副本
              </button>
              <button disabled={busy} onClick={() => (discard ? session.discard() : setDiscard(true))}>
                {discard ? '确认放弃' : '放弃更改'}
              </button>
            </>
          )}
        </div>
      )}
    </>
  )
}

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

const tabs = ['document', 'properties', 'connections'] as const
type Tab = (typeof tabs)[number]

// Mount on first visit. Hiding the panel preserves scrolling, open sections,
// pagination and the search input independently for every note on the board.
function Panel({
  id,
  visible,
  tab,
  children,
  source,
}: {
  id: string
  visible: boolean
  tab: Tab
  children: ReactNode
  source?: boolean
}) {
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
      className={tab === 'connections' ? 'card-links' : source ? 'card-source' : 'note-scroll card-body-scroll'}
      tabIndex={tab === 'document' ? 0 : undefined}
    >
      {(visible || visited) && children}
    </div>
  )
}

function statusText({uploads, busy, conflict, recover, dirty}: ReturnType<CanvasDraft['snapshot']>) {
  if (uploads) return '上传中…'
  if (busy) return '保存中…'
  if (conflict) return '磁盘冲突'
  if (recover) return '待恢复'
  return dirty ? '未保存 · 保存' : '已保存'
}

function NotePanels({note, cards, links, revision, open, active}: NoteContentProps & {active: boolean}) {
  const desk = useDesk()
  const id = useId()
  const session = useMemo(() => desk.drafts.get(note.path), [desk.drafts, note.path])
  const snapshot = useSyncExternalStore(session.subscribe, session.snapshot)
  const {doc, busy, dirty, recover, conflict, issues, loadError} = snapshot
  useEffect(() => {
    void session.load(revision)
  }, [session, revision])
  const cursor = useRef(0)
  const [source, setSource] = useState(false)
  const [lintPanel, setLintPanel] = useState(0)
  const [tab, setTab] = useState<Tab>('document')
  const [linkMode, setLinkMode] = useState<'direct' | 'query'>('direct')
  useEffect(() => {
    // Lint reads the whole vault. Only refresh visible diagnostics on focus
    // or index changes, while edits trigger their own debounced checks.
    if (active && session.snapshot().issues) session.check()
  }, [active, session, revision])
  const fresh = active && desk.created === note.path && !!doc
  useEffect(() => {
    if (fresh) {
      setSource(false)
      setTab('document')
      desk.setCreated('')
    }
  }, [fresh])
  const paths = useMemo(
    () => ({
      outgoing: links.outgoing.get(note.path) || [],
      incoming: links.incoming.get(note.path) || [],
    }),
    [links, note.path]
  )
  const count = useMemo(() => new Set([...paths.outgoing, ...paths.incoming]).size, [paths])

  const select = useCallback(
    (next: Tab) => {
      setTab(next)
      document.getElementById(id + next + '-tab')?.focus({preventScroll: true})
    },
    [id]
  )
  const showLinks = useCallback(() => select('connections'), [select])
  const showDocument = useCallback(() => setTab('document'), [])
  function toggleSource() {
    setSource(!source || tab !== 'document')
    setTab('document')
    setLintPanel(0)
  }
  function inspect() {
    setTab('document')
    setSource(true)
    setLintPanel((v) => v + 1)
  }

  const taskFolder = projectTaskFolder(desk.schema, note.path, note.node_type)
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
                const next =
                  e.key === 'Home'
                    ? 0
                    : e.key === 'End'
                      ? tabs.length - 1
                      : (tabs.indexOf(view) + (e.key === 'ArrowLeft' ? -1 : 1) + tabs.length) % tabs.length
                select(tabs[next])
              }}
            >
              {view !== 'properties' && <Icon name={view === 'document' ? 'file' : 'link'} />}
              {view === 'document' ? (
                '正文'
              ) : view === 'properties' ? (
                '属性'
              ) : (
                <>
                  关联笔记<small title={format(count) + ' 篇笔记（双向链接只计一次）'}>{format(count)}</small>
                </>
              )}
            </button>
          ))}
        </div>
        <button
          className="text-button edit-card"
          disabled={!doc || !!recover}
          aria-pressed={source && tab === 'document'}
          onClick={toggleSource}
        >
          {source && tab === 'document' ? '阅读' : '源码'}
        </button>
        <CopyPath path={note.path} />
      </div>
      {doc && (
        <div className="card-status" role="status">
          <button
            disabled={busy || !dirty || !!conflict || !!recover}
            onClick={() => void session.save()}
            title="立即保存"
          >
            {statusText(snapshot)}
          </button>
          <button
            disabled={!!recover}
            data-issues={!!issues?.length}
            onClick={inspect}
            title={issues?.map((i) => '第 ' + i.line + ' 行 · ' + i.message).join('\n') || '在源码中查看校验结果'}
          >
            {issues ? 'Lint · ' + issues.length : '校验'}
          </button>
          <button
            type="button"
            className="card-entity-badge"
            title="查看此笔记的分类规则与生效属性"
            onClick={() => desk.openSchema(note.path)}
          >
            <i className="note-dot" aria-hidden="true" style={{background: nodeColor(note)}} />
            <span>{nodeTypeLabel(note.node_type || 'note')}</span>
          </button>
          <span>{doc.content.replace(/\s/g, '').length} 字</span>
        </div>
      )}
      <DraftAlerts session={session} />
      <Panel id={id + 'document'} tab="document" visible={tab === 'document'} source={source}>
        {!doc ? (
          !loadError && (
            <p className="empty-inline" role="status">
              正在读取正文…
            </p>
          )
        ) : source ? (
          <CardEditor session={session} open={open} cursor={cursor} lintPanel={lintPanel} />
        ) : (
          <ActiveReader value={active ? showDocument : null}>
            <CanvasReading session={session} open={open} cursor={cursor} fresh={fresh}>
              <p className="empty-inline">这篇笔记还没有正文。</p>
              {count > 0 && (
                <button className="text-button show-note-links" onClick={showLinks}>
                  <Icon name="link" />
                  查看 {format(count)} 篇关联笔记
                  <Icon name="right" />
                </button>
              )}
            </CanvasReading>
          </ActiveReader>
        )}
      </Panel>
      <Panel id={id + 'properties'} tab="properties" visible={tab === 'properties'}>
        {doc && (
          <div
            onKeyDown={(e) => {
              if (!e.nativeEvent.isComposing && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                e.preventDefault()
                void session.save()
              }
            }}
          >
            <Properties
              content={doc.content}
              entity={note.node_type}
              notePath={note.path}
              change={recover ? undefined : session.replace}
            />
          </div>
        )}
      </Panel>
      <Panel id={id + 'connections'} tab="connections" visible={tab === 'connections'}>
        <div className="card-links-bar">
          <div className="query-kind-tabs" role="tablist" aria-label="关联视图">
            <button role="tab" aria-selected={linkMode === 'direct'} onClick={() => setLinkMode('direct')}>
              直连
            </button>
            <button role="tab" aria-selected={linkMode === 'query'} onClick={() => setLinkMode('query')}>
              关联查询
            </button>
          </div>
          <div className="card-links-actions">
            {taskFolder && (
              <button
                className="text-button related-new"
                disabled={!doc || !!recover || !!conflict}
                onClick={() => desk.newNote('', {from: note.path}, {
                  title: '新建任务', entity: 'task', relation: 'belongs_to', reverse: true, taskFolder,
                })}
              >
                ＋ 新建任务
              </button>
            )}
            {desk.schema.supersession_relation && (
              <button
                className="text-button"
                disabled={!doc || !!recover || !!conflict}
                title={`新建替代版本并自动写入 ${desk.schema.supersession_relation}`}
                onClick={() => desk.supersedeNote(note.path, note.node_type)}
              >
                写新版替代
              </button>
            )}
            <button
              className="text-button related-new"
              disabled={!doc || !!recover || !!conflict}
              onClick={() => desk.newNote(note.path.slice(0, note.path.lastIndexOf('/') + 1), {from: note.path})}
            >
              ＋ 关联新笔记
            </button>
          </div>
        </div>
        {linkMode === 'direct' ? (
          <RelatedNotes paths={paths} cards={cards} open={open} />
        ) : (
          <CardRelationQuery note={note} cards={cards} revision={revision} open={open} />
        )}
      </Panel>
    </>
  )
}

export function CardContent({active, ...props}: NoteContentProps & {active: boolean}) {
  const {prefs} = useDesk()
  return (
    <div
      className="card-content"
      data-active={active}
      style={{'--writing-font': prefs.font + 'px', '--writing-width': prefs.width + 'px'} as CSSProperties}
    >
      <NotePanels key={props.note.path} {...props} active={active} />
    </div>
  )
}
