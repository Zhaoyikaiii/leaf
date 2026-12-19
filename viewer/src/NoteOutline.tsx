import {tr} from './i18n.ts'
import {createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject} from 'react'
import {createPortal, flushSync} from 'react-dom'
import {headingTargets, measureSections, sectionAt, type Headings, type Section} from './outline.ts'
import {Icon} from './Icon'
import type {Card} from './walkState'

interface Host {
  target: HTMLDivElement | null
  compact: boolean
  expanded: boolean
  setExpanded: (open: boolean) => void
  locate: () => void
  navSignal: number
  overview: boolean
}
const OutlineContext = createContext<Host | null>(null)
export const ActiveReader = createContext<(() => void) | null>(null)

export function OutlineHost({children, locate, card, navSignal = 0, overview = false}: {
  children: ReactNode; locate: () => void; card: Card | undefined; navSignal?: number; overview?: boolean
}) {
  const [target, setTarget] = useState<HTMLDivElement | null>(null)
  const [narrow, setNarrow] = useState(false)
  const cardWidth = card?.w ?? 0, compact = !!card?.originalSize || narrow
  const [wideOpen, setWideOpen] = useState(true)
  const [compactOpen, setCompactOpen] = useState(false)
  useLayoutEffect(() => {
    if (!target) return
    const plot = target.parentElement!
    const measure = () => setNarrow(plot.clientHeight < 400 || plot.clientWidth < cardWidth + 588)
    measure()
    const ro = new ResizeObserver(measure); ro.observe(plot)
    return () => ro.disconnect()
  }, [target, cardWidth])
  const expanded = compact ? compactOpen : wideOpen, setExpanded = compact ? setCompactOpen : setWideOpen
  const value = useMemo(
    () => ({target, compact, expanded, setExpanded, locate, navSignal, overview}),
    [target, compact, expanded, setExpanded, locate, navSignal, overview],
  )
  return <OutlineContext value={value}>{children}<div ref={setTarget} /></OutlineContext>
}

interface Props { article: RefObject<HTMLElement | null>; headings: Headings; title: string; jumpTo: (index: number) => HTMLElement | undefined }

export function NoteOutline(props: Props) {
  const showDocument = useContext(ActiveReader)
  return showDocument && <OutlinePanel {...props} showDocument={showDocument} />
}

function OutlinePanel({article, headings, title, showDocument, jumpTo}: Props & {showDocument: () => void}) {
  const host = useContext(OutlineContext), list = useRef<HTMLOListElement>(null), toggle = useRef<HTMLButtonElement>(null)
  const [current, setCurrent] = useState(0), [reading, setReading] = useState(false)
  const expanded = host?.expanded, navSignal = host?.navSignal ?? 0, overview = !!host?.overview
  const hideTimer = useRef<number | undefined>(undefined), hovered = useRef(false)

  const clearHide = () => {
    window.clearTimeout(hideTimer.current)
    hideTimer.current = undefined
  }
  const scheduleHide = () => {
    clearHide()
    if (hovered.current) return
    hideTimer.current = window.setTimeout(() => setReading(false), 2000)
  }

  // Exit reading mode when switching notes, zooming out to overview, or dragging/zooming canvas.
  useEffect(() => {
    clearHide()
    hovered.current = false
    setReading(false)
    return clearHide
  }, [article, title, navSignal, overview])

  // Enter reading mode once the user scrolls inside the focused note's scroll container,
  // and auto-hide after 2s without scrolling unless hovered/focused.
  useEffect(() => {
    const body = article.current, viewport = body?.closest<HTMLElement>('.card-body-scroll')
    if (!viewport || overview) return
    const onScroll = () => {
      setReading(true)
      scheduleHide()
    }
    viewport.addEventListener('scroll', onScroll, {passive: true})
    return () => {
      viewport.removeEventListener('scroll', onScroll)
      clearHide()
    }
  }, [article, headings, title, overview])

  useEffect(() => {
    const body = article.current, viewport = body?.closest<HTMLElement>('.card-body-scroll')
    if (!reading || !expanded || !body || !viewport) return
    const targets = headingTargets(body, headings)
    let sections: Section[] = [], jumpOffset: number | undefined, timer: number
    const update = () => {
      if (!viewport.clientHeight || jumpOffset === viewport.scrollTop) return
      jumpOffset = undefined; setCurrent(sectionAt(sections, viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight))
    }
    const measure = () => {
      if (!viewport.clientHeight) return
      sections = measureSections(viewport, targets); update()
    }
    const schedule = () => {
      clearTimeout(timer)
      timer = window.setTimeout(measure, 120)
    }
    const focus = (e: FocusEvent) => { const i = targets.indexOf(e.target as HTMLElement); if (i >= 0) { jumpOffset = viewport.scrollTop; setCurrent(i) } }
    measure()
    const ro = new ResizeObserver(schedule); ro.observe(body); ro.observe(viewport)
    viewport.addEventListener('scroll', update); body.addEventListener('focusin', focus)
    return () => {
      clearTimeout(timer); ro.disconnect()
      viewport.removeEventListener('scroll', update); body.removeEventListener('focusin', focus)
    }
  }, [article, headings, expanded, reading])

  useLayoutEffect(() => { if (reading && expanded) list.current?.querySelector('[aria-current]')?.scrollIntoView({block: 'nearest'}) }, [current, expanded, reading, host?.target])
  if (!host?.target || !reading || overview) return null
  const {target, compact, setExpanded, locate} = host
  const choose = (index: number) => {
    if (!article.current?.offsetHeight) flushSync(showDocument)
    const heading = jumpTo(index)
    if (!heading) return
    setCurrent(index); if (compact) setExpanded(false)
    const plot = target.parentElement!, rect = heading.getBoundingClientRect(), area = plot.getBoundingClientRect()
    if (plot.dataset.overview === 'true' || rect.left >= area.right || rect.right <= area.left || rect.top >= area.bottom || rect.bottom <= area.top) locate()
  }
  const base = headings.reduce((min, h) => Math.min(min, h.level), 6), action = expanded ? tr('收起本文目录') : tr('展开本文目录')
  return createPortal(
    <nav className="note-outline" aria-label={tr('本文目录 · {0}', title)}
      onMouseEnter={() => { hovered.current = true; clearHide() }}
      onMouseLeave={() => { hovered.current = false; scheduleHide() }}
      onFocusCapture={() => { hovered.current = true; clearHide() }}
      onBlurCapture={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) { hovered.current = false; scheduleHide() } }}
      onKeyDown={(e) => { if (e.key === 'Escape' && expanded) { e.preventDefault(); setExpanded(false); toggle.current?.focus() } }}>
      <button className="outline-toggle" ref={toggle} title={action + ' · ' + title} aria-label={action} aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <Icon name="list" />{expanded && <><span>{tr('本文目录')}</span><small>{headings.length}</small><Icon name="down" /></>}
      </button>
      {expanded && (
        <ol className="outline-sections" ref={list}>
          {headings.map(({line, text, level}, i) => (
            <li key={line}><button aria-current={current === i ? 'location' : undefined} title={text} style={{paddingLeft: 11 + (level - base) * 13}} onClick={() => choose(i)}>{text || tr('第 {0} 行', line)}</button></li>
          ))}
        </ol>
      )}
    </nav>,
    target
  )
}
