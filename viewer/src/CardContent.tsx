import {useLanguage} from './Language'
import {tr} from './i18n.ts'
import {memo, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useSyncExternalStore, useState, type ReactNode, type CSSProperties, type RefObject, type MouseEvent} from 'react'
import {useDesk} from './desk'
import {copyText} from './api'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {CardEditor, type Edit, type SourceFindTarget} from './CardEditor'
import {CardRelationQuery} from './Search'
import {projectTaskFolder} from './queryBuilder'
import {Properties} from './Properties'
import type {CanvasDraft} from './canvasDraft'
import type {BlockSpan} from './markdown'
import {Reading} from './Reading'
import {headingOffset} from './outline'
import {ActiveReader} from './NoteOutline'
import {
  clearHighlightsInElement, findTextMatches, highlightMatchesInElement,
  initialMatchIndex, stepMatchIndex, type DomHighlightMatch, type FindDirection,
} from './noteFind'
import {useView} from './store'

export interface Connections { incoming: Map<string, string[]>; outgoing: Map<string, string[]> }
interface NoteContentProps { note: GlobalNode; cards: Map<string, GlobalNode>; links: Connections; revision: number; open: (path: string) => void }

function CanvasReading({session, open, children, cursor, fresh}: {session: CanvasDraft; open: (path: string) => void; children: ReactNode; cursor: RefObject<number>; fresh: boolean}) {
  const {doc, recover} = session.snapshot(), current = doc!, blocked = !!recover
  const [edit, setEdit] = useState<Edit>(), lastText = useRef(''), bodyRef = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (!cursor.current) return
    const viewport = bodyRef.current!.closest<HTMLElement>('.card-body-scroll')
    if (!viewport) return
    const line = current.content.replace(/\r\n/g, '\n').slice(0, cursor.current).split('\n').length
    const block = Array.from(bodyRef.current!.querySelectorAll<HTMLElement>('[data-source-line]')).reverse().find((n) => Number(n.dataset.sourceLine) <= line)
    if (block) viewport.scrollTop = headingOffset(viewport, block) - 12
  }, [])
  const finish = () => setEdit(undefined), editing = edit && !blocked && lastText.current === current.content ? edit : undefined
  useEffect(() => { if (edit && !editing) finish() }, [edit, editing])
  useEffect(() => { if (fresh) begin({start: current.content.length, end: current.content.length, line: 0}) }, [fresh])

  function begin(span: BlockSpan, e?: MouseEvent<HTMLElement>) {
    if (blocked || (e && ((e.target as Element).closest('a,button,input,summary,textarea,select,.note-embed,.inline-source') || !window.getSelection()?.isCollapsed))) return
    const raw = current.content.slice(span.start, span.end).replace(/\r\n/g, '\n'), sel = window.getSelection()
    let offset = raw.length
    if (e && sel?.focusNode?.nodeType === Node.TEXT_NODE && e.currentTarget.contains(sel.focusNode)) {
      const r = document.createRange(); r.selectNodeContents(e.currentTarget); r.setEnd(sel.focusNode, sel.focusOffset)
      const prefix = r.toString(), nodeText = sel.focusNode.textContent || '', at = raw.indexOf(nodeText, Math.max(0, prefix.length - sel.focusOffset))
      offset = at >= 0 ? at + sel.focusOffset : Math.min(prefix.length, raw.length)
    }
    lastText.current = current.content; setEdit({...span, offset, initial: current, append: !e})
  }
  const field = () => <CardEditor key={editing!.start} session={session} edit={editing} open={open} cursor={cursor} finish={finish} changed={(v) => { lastText.current = v }} />
  return (
    <div ref={bodyRef}>
      <Reading doc={editing?.initial || current} open={open} change={editing || blocked ? undefined : session.replace}
        block={(node, span, index) => (
          <div key={index} className="inline-block" data-source-line={span.line} onClick={(e) => {
            if (editing) {
              if (editing.start === span.start) return
              const delta = current.content.length - editing.initial.content.length
              if (span.start > editing.start) span = {...span, start: span.start + delta, end: span.end + delta}
            }
            begin(span, e)
          }}>{editing && !editing.append && editing.start === span.start ? field() : node}</div>
        )}>{children}</Reading>
      {editing?.append ? field() : <button className="inline-append" disabled={blocked} onClick={() => begin({start: current.content.length, end: current.content.length, line: 0})}>{tr('＋ 继续写作')}</button>}
    </div>
  )
}

function CopyPath({path}: {path: string}) {
  const [state, setState] = useState<'idle' | 'busy' | 'done' | 'error'>('idle')
  useEffect(() => {
    if (state !== 'done' && state !== 'error') return
    const t = window.setTimeout(() => setState('idle'), 2200)
    return () => window.clearTimeout(t)
  }, [state])
  return (
    <button className="icon-button copy-path" data-state={state} disabled={state === 'busy'}
      aria-label={state === 'done' ? tr('已复制路径') : state === 'error' ? tr('复制路径失败') : tr('复制笔记路径')}
      title={(state === 'done' ? tr('已复制 · ') : state === 'error' ? tr('复制失败 · ') : tr('复制路径 · ')) + path}
      onClick={async () => { setState('busy'); try { await copyText(path); setState('done') } catch { setState('error') } }}><Icon name={state === 'done' ? 'check' : 'copy'} /></button>
  )
}

function DraftAlerts({session}: {session: CanvasDraft}) {
  const {recover, conflict, busy, error, loadError} = session.snapshot(), [discard, setDiscard] = useState(false)
  useEffect(() => setDiscard(false), [error])
  return (
    <>
      {loadError && <div className="draft-alert" role="alert">{loadError}<button onClick={() => void session.load()}>{tr('重新读取')}</button></div>}
      {recover && <div className="draft-alert" role="alert">{tr('上次有未保存的草稿')}<button onClick={() => session.recover(true)}>{tr('恢复草稿')}</button><button onClick={() => session.recover(false)}>{tr('放弃草稿')}</button></div>}
      {conflict && (
        <div className="draft-alert" role="alert">{tr('磁盘冲突 · 第 {0} 行起', conflict.difference.start_line)}<button disabled={busy} onClick={session.discard}>{tr('重新加载')}</button>
          <button disabled={busy} onClick={() => void session.save('overwrite')}>{tr('覆盖磁盘')}</button>
          <button disabled={busy} onClick={() => void session.save('copy')}>{tr('保留副本')}</button>
          <details><summary>{tr('查看磁盘差异')}</summary><pre>{conflict.difference.current}</pre></details>
        </div>
      )}
      {error && (
        <div className="draft-alert" role="alert">
          {error}
          {!conflict && (
            <>
              <button disabled={busy} onClick={() => void session.save()}>{tr('重试')}</button>
              <button disabled={busy} onClick={() => void session.save('copy')}>{tr('另存副本')}</button>
              <button disabled={busy} onClick={() => (discard ? session.discard() : setDiscard(true))}>{discard ? tr('确认放弃') : tr('放弃更改')}</button>
            </>
          )}
        </div>
      )}
    </>
  )
}

const pageSize = 35
const sections = () => [
  {key: 'outgoing', label: tr('链接到的笔记'), empty: tr('这篇笔记尚未链接到其他笔记。')},
  {key: 'incoming', label: tr('反向链接'), empty: tr('还没有其他笔记链接到这里。')},
] as const
type LinkProps = Pick<NoteContentProps, 'cards' | 'open'> & {paths: Record<keyof Connections, string[]>}

const RelatedList = memo(function RelatedList({paths, cards, open, query}: LinkProps & {query: string}) {
  const {locale} = useLanguage()
  const [limits, setLimits] = useState({outgoing: pageSize, incoming: pageSize})
  const groups = useMemo(() => sections().map((s) => {
    const all = paths[s.key]
    return {...s, matches: query ? all.filter((p) => p.toLowerCase().includes(query) || cards.get(p)?.title.toLowerCase().includes(query)) : all, total: all.length}
  }), [paths, cards, query, locale])
  if (query && groups.every(({matches}) => !matches.length)) return <p className="empty-inline" role="status">{tr('没有匹配的关联笔记。')}</p>
  return groups.map(({key, label, empty, matches, total}) => {
    const remaining = matches.length - limits[key]
    return (
      <section className="edge-section" key={key}>
        <h3><Icon name={key} />{label}<small>{format(matches.length)}{query && ' / ' + format(total)}</small></h3>
        {!matches.length ? <p className="empty-inline">{query ? tr('没有匹配的笔记。') : empty}</p> : (
          <ul>
            {matches.slice(0, limits[key]).map((path) => {
              const linked = cards.get(path), title = linked?.title || path, type = nodeTypeLabel(linked?.node_type || 'note')
              return (
                <li key={path}>
                  <button title={type + ' · ' + path} aria-label={title + '，' + type + '，' + path} onClick={() => open(path)}>
                    {linked ? <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(linked)}} /> : <Icon name="file" />}
                    <span className="edge-title">{title}</span><Icon name="right" />
                  </button>
                </li>
              )
            })}
          </ul>
        )}
        {remaining > 0 && <button className="text-button" onClick={() => setLimits((old) => ({...old, [key]: old[key] + pageSize}))}>{tr('显示更多（还剩 {0} 篇）', format(remaining))}</button>}
      </section>
    )
  })
})

function RelatedNotes(props: LinkProps) {
  const [search, setSearch] = useState(''), query = search.trim().toLowerCase()
  return (
    <>
      <label className="card-link-search">
        <Icon name="search" />
        <input type="search" aria-label={tr('搜索关联笔记')} placeholder={tr('搜索标题或路径')} value={search} onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Escape' && search && !e.nativeEvent.isComposing) { e.preventDefault(); e.stopPropagation(); setSearch('') } }} />
      </label>
      <div className="note-scroll card-links-scroll" key={query}><RelatedList {...props} query={query} /></div>
    </>
  )
}

const tabs = ['document', 'properties', 'connections'] as const
type Tab = (typeof tabs)[number]

function Panel({id, visible, tab, children, source, panelRef}: {id: string; visible: boolean; tab: Tab; children: ReactNode; source?: boolean; panelRef?: RefObject<HTMLDivElement | null>}) {
  const [visited, setVisited] = useState(visible)
  useEffect(() => { if (visible) setVisited(true) }, [visible])
  return (
    <div ref={panelRef} role="tabpanel" id={id} aria-labelledby={id + '-tab'} hidden={!visible}
      className={tab === 'connections' ? 'card-links' : source ? 'card-source' : 'note-scroll card-body-scroll'} tabIndex={tab === 'document' ? 0 : undefined}>
      {(visible || visited) && children}
    </div>
  )
}

const statusChip = ({uploads, busy, conflict, recover, dirty}: ReturnType<CanvasDraft['snapshot']>) =>
  uploads ? {text: tr('上传中…'), tone: 'busy'} : busy ? {text: tr('保存中…'), tone: 'busy'} : conflict ? {text: tr('冲突'), tone: 'danger'} : recover ? {text: tr('待恢复'), tone: 'warn'} : dirty ? {text: tr('未保存'), tone: 'accent'} : null

function NotePanels({note, cards, links, revision, open, active}: NoteContentProps & {active: boolean}) {
  const desk = useDesk(), id = useId(), session = useMemo(() => desk.drafts.get(note.path), [desk.drafts, note.path])
  const snapshot = useSyncExternalStore(session.subscribe, session.snapshot), {doc, busy, dirty, recover, conflict, issues, loadError} = snapshot
  useEffect(() => { void session.load(revision) }, [session, revision])
  const cursor = useRef(0), [source, setSource] = useState(false), [lintPanel, setLintPanel] = useState(0)
  const [tab, setTab] = useState<Tab>('document'), [linkMode, setLinkMode] = useState<'direct' | 'query'>('direct')
  const docPanelRef = useRef<HTMLDivElement>(null)
  const findInputRef = useRef<HTMLInputElement>(null)
  const noteFind = useView(s => s.noteFind)
  const closeNoteFind = useView(s => s.closeNoteFind)
  const noteMotion = useView(s => s.noteMotion)
  const lastMotionSeqRef = useRef(0)

  useEffect(() => {
    if (!noteMotion || noteMotion.path !== note.path || noteMotion.seq === lastMotionSeqRef.current) return
    lastMotionSeqRef.current = noteMotion.seq
    if (noteMotion.kind === 'toggleSource') {
      if (doc && !recover) {
        setTab('document')
        setSource(s => !s)
        setLintPanel(0)
      }
      return
    }
    const viewport = docPanelRef.current
    if (!viewport) return
    if (tab !== 'document') setTab('document')
    const scroller = source ? viewport.querySelector<HTMLElement>('.cm-scroller') || viewport : viewport
    switch (noteMotion.kind) {
      case 'scrollDown':
        scroller.scrollBy({top: 96, behavior: 'smooth'})
        break
      case 'scrollUp':
        scroller.scrollBy({top: -96, behavior: 'smooth'})
        break
      case 'halfPageDown':
        scroller.scrollBy({top: Math.max(160, Math.round(scroller.clientHeight * 0.5)), behavior: 'smooth'})
        break
      case 'halfPageUp':
        scroller.scrollBy({top: -Math.max(160, Math.round(scroller.clientHeight * 0.5)), behavior: 'smooth'})
        break
      case 'scrollTop':
        scroller.scrollTo({top: 0, behavior: 'smooth'})
        break
      case 'scrollBottom':
        scroller.scrollTo({top: scroller.scrollHeight, behavior: 'smooth'})
        break
      case 'prevHeading':
      case 'nextHeading': {
        const headings = Array.from(viewport.querySelectorAll<HTMLElement>('.reading h1, .reading h2, .reading h3, .reading h4, .reading h5, .reading h6'))
        if (!headings.length) break
        const offsets = headings.map(h => headingOffset(viewport, h))
        const curTop = viewport.scrollTop
        const target = noteMotion.kind === 'nextHeading'
          ? offsets.find(y => y > curTop + 20)
          : [...offsets].reverse().find(y => y < curTop - 20)
        if (target !== undefined) viewport.scrollTo({top: Math.max(0, target - 12), behavior: 'smooth'})
        break
      }
    }
  }, [noteMotion, note.path, doc, recover, tab, source])
  const findOpen = !!noteFind && noteFind.path === note.path
  const [findDir, setFindDir] = useState<FindDirection>('forward')
  const [findQuery, setFindQuery] = useState('')
  const [findIndex, setFindIndex] = useState(-1)
  const [findTotal, setFindTotal] = useState(0)
  const [findLine, setFindLine] = useState<number | null>(null)
  const [sourceFindTarget, setSourceFindTarget] = useState<SourceFindTarget | null>(null)
  const domHitsRef = useRef<DomHighlightMatch[]>([])
  const lastStepSeqRef = useRef(0)

  useEffect(() => {
    if (!findOpen || !noteFind) return
    setTab('document')
    setFindDir(noteFind.direction)
    window.requestAnimationFrame(() => {
      findInputRef.current?.focus()
      findInputRef.current?.select()
    })
  }, [findOpen, noteFind?.seq])

  const normalizedContent = useMemo(() => (doc ? doc.content.replace(/\r\n/g, '\n') : ''), [doc])
  const sourceMatches = useMemo(
    () => (findOpen && source && findQuery ? findTextMatches(normalizedContent, findQuery) : []),
    [findOpen, source, findQuery, normalizedContent],
  )

  const focusDomMatch = useCallback((idx: number) => {
    const hits = domHitsRef.current
    const viewport = docPanelRef.current
    for (let i = 0; i < hits.length; i++) {
      if (i === idx) hits[i].mark.dataset.current = 'true'
      else delete hits[i].mark.dataset.current
    }
    if (idx < 0 || idx >= hits.length) {
      setFindLine(null)
      return
    }
    const target = hits[idx]
    setFindLine(target.line)
    if (viewport) {
      const top = headingOffset(viewport, target.mark)
      viewport.scrollTop = Math.max(0, top - Math.round(viewport.clientHeight * 0.34))
    }
  }, [])

  // Highlight and jump to the first (or last, for reverse ?) match whenever query, direction, or mode changes.
  useLayoutEffect(() => {
    const viewport = docPanelRef.current
    if (!findOpen || !findQuery) {
      clearHighlightsInElement(viewport)
      domHitsRef.current = []
      setFindIndex(-1)
      setFindTotal(0)
      setFindLine(null)
      setSourceFindTarget(null)
      return
    }
    if (source) {
      clearHighlightsInElement(viewport)
      domHitsRef.current = []
      const total = sourceMatches.length
      setFindTotal(total)
      if (!total) {
        setFindIndex(-1)
        setFindLine(null)
        setSourceFindTarget({query: findQuery, start: -1, end: -1, seq: Date.now()})
        return
      }
      const nextIdx = initialMatchIndex(sourceMatches.map(m => m.start), findDir, cursor.current || undefined)
      setFindIndex(nextIdx)
      const hit = sourceMatches[nextIdx]
      setFindLine(hit.line)
      setSourceFindTarget({query: findQuery, start: hit.start, end: hit.end, seq: Date.now()})
      return
    }
    setSourceFindTarget(null)
    const hits = highlightMatchesInElement(viewport, findQuery)
    domHitsRef.current = hits
    setFindTotal(hits.length)
    if (!hits.length) {
      setFindIndex(-1)
      setFindLine(null)
      return
    }
    const anchor = viewport && viewport.scrollTop > 0
      ? (findDir === 'forward' ? viewport.scrollTop : viewport.scrollTop + viewport.clientHeight)
      : undefined
    const offsets = viewport ? hits.map(h => headingOffset(viewport, h.mark)) : hits.map((_, i) => i)
    const nextIdx = initialMatchIndex(offsets, findDir, anchor)
    setFindIndex(nextIdx)
    focusDomMatch(nextIdx)
    return () => { clearHighlightsInElement(viewport) }
  }, [findOpen, findQuery, findDir, source, sourceMatches, doc?.content, focusDomMatch])

  const stepMatch = useCallback((delta: 1 | -1) => {
    if (!findOpen || !findQuery) return
    if (source) {
      const total = sourceMatches.length
      if (!total) return
      const nextIdx = stepMatchIndex(findIndex, total, findDir, delta)
      setFindIndex(nextIdx)
      const hit = sourceMatches[nextIdx]
      setFindLine(hit.line)
      setSourceFindTarget({query: findQuery, start: hit.start, end: hit.end, seq: Date.now()})
      return
    }
    const total = domHitsRef.current.length
    if (!total) return
    const nextIdx = stepMatchIndex(findIndex, total, findDir, delta)
    setFindIndex(nextIdx)
    focusDomMatch(nextIdx)
  }, [findOpen, findQuery, source, sourceMatches, findIndex, findDir, focusDomMatch])

  useEffect(() => {
    if (!findOpen || !noteFind?.step || noteFind.step.seq === lastStepSeqRef.current) return
    lastStepSeqRef.current = noteFind.step.seq
    stepMatch(noteFind.step.delta)
  }, [findOpen, noteFind?.step, stepMatch])

  useEffect(() => { if (active && session.snapshot().issues) session.check() }, [active, session, revision])
  const fresh = active && desk.created === note.path && !!doc
  useEffect(() => { if (fresh) { setSource(false); setTab('document'); desk.setCreated('') } }, [fresh])

  const paths = useMemo(() => ({outgoing: links.outgoing.get(note.path) || [], incoming: links.incoming.get(note.path) || []}), [links, note.path])
  const count = useMemo(() => new Set([...paths.outgoing, ...paths.incoming]).size, [paths])
  const select = useCallback((next: Tab) => { setTab(next); document.getElementById(id + next + '-tab')?.focus({preventScroll: true}) }, [id])
  const showLinks = useCallback(() => select('connections'), [select]), showDocument = useCallback(() => setTab('document'), [])
  const chip = doc ? statusChip(snapshot) : null, taskFolder = projectTaskFolder(desk.schema, note.path, note.node_type)

  return (
    <>
      <div className="card-tabs">
        <div className="note-tabs" role="tablist" aria-label={tr('笔记内容')}>
          {tabs.map((view) => (
            <button role="tab" id={id + view + '-tab'} key={view} aria-selected={view === tab} aria-controls={id + view} tabIndex={view === tab ? 0 : -1} onClick={() => setTab(view)}
              onKeyDown={(e) => {
                if (e.altKey || e.metaKey || e.ctrlKey || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
                e.preventDefault()
                select(tabs[e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : (tabs.indexOf(view) + (e.key === 'ArrowLeft' ? -1 : 1) + tabs.length) % tabs.length])
              }}>
              {view === 'document' ? tr('正文') : view === 'properties' ? tr('属性') : <>{tr('关联')}<small title={tr('{0} 篇关联笔记', format(count))}>{format(count)}</small></>}
            </button>
          ))}
        </div>
        <div className="card-meta" role="status">
          {chip && <button className="status-chip" data-tone={chip.tone} disabled={busy || !dirty || !!conflict || !!recover} onClick={() => void session.save()} title={tr('点击立即保存')}>{chip.text}</button>}
          {!!issues?.length && <button className="status-chip" data-tone="danger" disabled={!!recover} onClick={() => { setTab('document'); setSource(true); setLintPanel((v) => v + 1) }} title={issues.map((i) => tr('第 {0} 行 · {1}', i.line, i.message)).join('\n')}>Lint · {issues.length}</button>}
          <button type="button" className="card-entity-badge" aria-label={nodeTypeLabel(note.node_type || 'note')} title={tr('查看分类规则与生效属性')} onClick={() => desk.openSchema(note.path)}>
            <i className="note-dot" aria-hidden="true" style={{background: nodeColor(note)}} /><span>{nodeTypeLabel(note.node_type || 'note')}</span>
          </button>
          {doc && <span className="card-chars">{tr('{0} 字', format(doc.content.replace(/\s/g, '').length))}</span>}
          <button className="text-button edit-card" disabled={!doc || !!recover} aria-pressed={source && tab === 'document'} onClick={() => { setSource(!source || tab !== 'document'); setTab('document'); setLintPanel(0) }}>{source && tab === 'document' ? tr('阅读') : tr('源码')}</button>
          <CopyPath path={note.path} />
        </div>
      </div>
      <DraftAlerts session={session} />
      {findOpen && (
        <div className="note-find-bar" role="search" aria-label={tr('笔记内查找')}>
          <button
            type="button"
            className="note-find-dir"
            title={findDir === 'forward' ? tr('正向查找（点击切换为倒序 ?）') : tr('倒序查找（点击切换为正向 /）')}
            onClick={() => setFindDir(d => (d === 'forward' ? 'backward' : 'forward'))}
          >
            {findDir === 'forward' ? '/' : '?'}
          </button>
          <input
            ref={findInputRef}
            type="text"
            className="note-find-input"
            aria-label={findDir === 'forward' ? tr('当前笔记正向查找') : tr('当前笔记倒序查找')}
            placeholder={findDir === 'forward' ? tr('笔记内正向查找…') : tr('笔记内倒序查找…')}
            value={findQuery}
            autoComplete="off"
            spellCheck={false}
            onChange={e => setFindQuery(e.target.value)}
            onKeyDown={e => {
              if (e.nativeEvent.isComposing) return
              if (e.key === 'Escape') {
                e.preventDefault(); e.stopPropagation(); closeNoteFind()
              } else if (e.key === 'Enter') {
                e.preventDefault(); e.stopPropagation()
                stepMatch(e.shiftKey ? -1 : 1)
              }
            }}
          />
          {findQuery && (
            <span className="note-find-count" data-empty={findTotal === 0 || undefined} role="status">
              {findTotal > 0 ? `${findIndex + 1}/${findTotal}` : '0/0'}
              {findLine != null && <small>L{findLine}</small>}
            </span>
          )}
          <button type="button" className="icon-button note-find-btn" disabled={!findTotal} title={tr('上一个匹配 (N)')} aria-label={tr('上一个匹配')} onClick={() => stepMatch(-1)}>
            <Icon name="arrowUp" />
          </button>
          <button type="button" className="icon-button note-find-btn" disabled={!findTotal} title={tr('下一个匹配 (n)')} aria-label={tr('下一个匹配')} onClick={() => stepMatch(1)}>
            <Icon name="down" />
          </button>
          <button type="button" className="icon-button note-find-btn" title={tr('关闭查找 (Esc)')} aria-label={tr('关闭查找')} onClick={closeNoteFind}>
            <Icon name="close" />
          </button>
        </div>
      )}
      <Panel id={id + 'document'} tab="document" visible={tab === 'document'} source={source} panelRef={docPanelRef}>
        {!doc ? (!loadError && <p className="empty-inline" role="status">{tr('正在读取正文…')}</p>)
          : source ? <CardEditor session={session} open={open} cursor={cursor} lintPanel={lintPanel} find={sourceFindTarget} />
          : (
            <ActiveReader value={active ? showDocument : null}>
              <CanvasReading session={session} open={open} cursor={cursor} fresh={fresh}>
                <p className="empty-inline">{tr('这篇笔记还没有正文。')}</p>
                {count > 0 && <button className="text-button show-note-links" onClick={showLinks}><Icon name="link" />{tr('查看 {0} 篇关联笔记', format(count))}<Icon name="right" /></button>}
              </CanvasReading>
            </ActiveReader>
          )}
      </Panel>
      <Panel id={id + 'properties'} tab="properties" visible={tab === 'properties'}>
        {doc && (
          <div onKeyDown={(e) => { if (!e.nativeEvent.isComposing && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') { e.preventDefault(); void session.save() } }}>
            <Properties content={doc.content} entity={note.node_type} notePath={note.path} change={recover ? undefined : session.replace} />
          </div>
        )}
      </Panel>
      <Panel id={id + 'connections'} tab="connections" visible={tab === 'connections'}>
        <div className="card-links-bar">
          <div className="query-kind-tabs" role="tablist" aria-label={tr('关联视图')}>
            <button role="tab" aria-selected={linkMode === 'direct'} onClick={() => setLinkMode('direct')}>{tr('直连')}</button>
            <button role="tab" aria-selected={linkMode === 'query'} onClick={() => setLinkMode('query')}>{tr('关联查询')}</button>
          </div>
          <div className="card-links-actions">
            {taskFolder && <button className="text-button related-new" disabled={!doc || !!recover || !!conflict} onClick={() => desk.newNote('', {from: note.path}, {title: tr('新建任务'), entity: 'task', relation: 'belongs_to', reverse: true, taskFolder})}>{tr('＋ 新建任务')}</button>}
            {desk.schema.supersession_relation && <button className="text-button" disabled={!doc || !!recover || !!conflict} title={tr('新建替代版本并自动写入 {0}', desk.schema.supersession_relation)} onClick={() => desk.supersedeNote(note.path, note.node_type)}>{tr('写新版替代')}</button>}
            <button className="text-button related-new" disabled={!doc || !!recover || !!conflict} onClick={() => desk.newNote(note.path.slice(0, note.path.lastIndexOf('/') + 1), {from: note.path})}>{tr('＋ 关联新笔记')}</button>
          </div>
        </div>
        {linkMode === 'direct' ? <RelatedNotes paths={paths} cards={cards} open={open} /> : <CardRelationQuery note={note} cards={cards} revision={revision} open={open} />}
      </Panel>
    </>
  )
}

export function CardContent({active, ...props}: NoteContentProps & {active: boolean}) {
  useLanguage()
  const {prefs} = useDesk()
  return (
    <div className="card-content" data-active={active} style={{'--writing-font': prefs.font + 'px', '--writing-width': prefs.width + 'px'} as CSSProperties}>
      <NotePanels key={props.note.path} {...props} active={active} />
    </div>
  )
}
