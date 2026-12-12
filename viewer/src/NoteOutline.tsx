import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react'
import {createPortal, flushSync} from 'react-dom'
import {headingOffset, headingTargets, sectionAt, type Headings, type Section} from './outline'
import {Icon} from './Icon'

interface Host {
  target: HTMLDivElement | null
  compact: boolean
  expanded: boolean
  setExpanded: (open: boolean) => void
  locate: () => void
}

const OutlineContext = createContext<Host | null>(null)
// Only the outline needs focus changes. Keep the Markdown reader memoized.
export const ActiveReader = createContext<(() => void) | null>(null)

// Keep the panel outside the zoomed plane, while its contents belong to the
// active reader. Changing cards never requests or parses a second document.
export function OutlineHost({
  children,
  locate,
  cardWidth,
}: {
  children: ReactNode
  locate: () => void
  cardWidth: number
}) {
  const [target, setTarget] = useState<HTMLDivElement | null>(null)
  const [available, setAvailable] = useState(0)
  const [wideOpen, setWideOpen] = useState(true)
  const [compactOpen, setCompactOpen] = useState(false)
  useLayoutEffect(() => {
    if (!target) return
    const plot = target.parentElement!
    function measure() {
      // Leave room on the right of a centered card for the panel and its margins.
      setAvailable(plot.clientHeight < 400 ? 0 : plot.clientWidth - 2 * 294)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(plot)
    return () => observer.disconnect()
  }, [target])
  const compact = available < cardWidth
  const expanded = compact ? compactOpen : wideOpen
  const setExpanded = compact ? setCompactOpen : setWideOpen
  const value = useMemo(
    () => ({target, compact, expanded, setExpanded, locate}),
    [target, compact, expanded, setExpanded, locate]
  )
  return (
    <OutlineContext value={value}>
      {children}
      <div ref={setTarget} />
    </OutlineContext>
  )
}

interface Props {
  article: RefObject<HTMLElement | null>
  headings: Headings
  title: string
  jumpTo: (index: number) => HTMLElement | undefined
}

export function NoteOutline(props: Props) {
  const showDocument = useContext(ActiveReader)
  return showDocument && <OutlinePanel {...props} showDocument={showDocument} />
}

function OutlinePanel({article, headings, title, showDocument, jumpTo}: Props & {showDocument: () => void}) {
  const host = useContext(OutlineContext)
  const list = useRef<HTMLOListElement>(null)
  const toggle = useRef<HTMLButtonElement>(null)
  const [current, setCurrent] = useState(0)
  const expanded = host?.expanded
  useEffect(() => {
    const body = article.current
    const viewport = body?.closest<HTMLElement>('.card-body-scroll')
    if (!expanded || !body || !viewport) return
    const targets = headingTargets(body, headings)
    let sections: Section[] = []
    let jumpOffset: number | undefined
    const update = () => {
      if (!viewport.clientHeight || jumpOffset === viewport.scrollTop) return
      jumpOffset = undefined
      setCurrent(sectionAt(sections, viewport.scrollTop, viewport.scrollHeight - viewport.clientHeight))
    }
    // Cache positions in note coordinates. Panning or zooming the canvas does
    // not change them, and scrolling requires no per-heading layout reads.
    const measure = () => {
      if (!viewport.clientHeight) return
      sections = targets.flatMap((node, index) => (node ? [{index, top: headingOffset(viewport, node)}] : []))
      update()
    }
    const focus = (e: FocusEvent) => {
      const index = targets.indexOf(e.target as HTMLElement)
      if (index < 0) return
      // Several headings at the end of a short note may share one scroll offset.
      jumpOffset = viewport.scrollTop
      setCurrent(index)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(body)
    observer.observe(viewport)
    viewport.addEventListener('scroll', update)
    body.addEventListener('focusin', focus)
    return () => {
      observer.disconnect()
      viewport.removeEventListener('scroll', update)
      body.removeEventListener('focusin', focus)
    }
  }, [article, headings, expanded])

  useLayoutEffect(() => {
    if (expanded) list.current?.querySelector('[aria-current]')?.scrollIntoView({block: 'nearest'})
  }, [current, expanded, host?.target])

  if (!host?.target) return null
  const {target, compact, setExpanded, locate} = host
  const choose = (index: number) => {
    // A reader on its links tab must be visible before measuring the heading.
    if (!article.current?.offsetHeight) flushSync(showDocument)
    const heading = jumpTo(index)
    if (!heading) return
    setCurrent(index)
    if (compact) setExpanded(false)
    const plot = target.parentElement!
    const rect = heading.getBoundingClientRect()
    const area = plot.getBoundingClientRect()
    if (
      plot.dataset.overview === 'true' ||
      rect.left >= area.right ||
      rect.right <= area.left ||
      rect.top >= area.bottom ||
      rect.bottom <= area.top
    )
      locate()
  }
  const base = headings.reduce((min, h) => Math.min(min, h.level), 6)
  const action = expanded ? '收起本文目录' : '展开本文目录'
  return createPortal(
    <nav
      className="note-outline"
      aria-label={'本文目录 · ' + title}
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || !expanded) return
        e.preventDefault()
        setExpanded(false)
        toggle.current?.focus()
      }}
    >
      <button
        className="outline-toggle"
        ref={toggle}
        title={action + ' · ' + title}
        aria-label={action}
        aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}
      >
        <Icon name="list" />
        {expanded && (
          <>
            <span>本文目录</span>
            <small>{headings.length}</small>
            <Icon name="down" />
          </>
        )}
      </button>
      {expanded && (
        <ol className="outline-sections" ref={list}>
          {headings.map(({line, text, level}, i) => (
            <li key={line}>
              <button
                aria-current={current === i ? 'location' : undefined}
                title={text}
                style={{paddingLeft: 11 + (level - base) * 13}}
                onClick={() => choose(i)}
              >
                {text || '第 ' + line + ' 行'}
              </button>
            </li>
          ))}
        </ol>
      )}
    </nav>,
    target
  )
}
