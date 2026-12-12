import {useMemo, useRef, useEffect, useState, type ReactNode} from 'react'
import type {Token} from 'marked'
import {lex, taskOffsets, blockSpans, type BlockSpan} from './markdown'
import {Asset, isMedia, CodeBlock, Formula} from './Rich'
import {useDesk, readNote} from './desk'
import {frontmatter, resolveWiki, section} from './vault'
import {errorText, native, type Document} from './api'
import {Icon} from './Icon'
import {NoteOutline} from './NoteOutline'
import {headingOffset, headingTargets} from './outline'

interface Props {
  doc: Document
  children?: ReactNode
  change?: (content: string) => void
  ancestors?: string[]
  block?: (node: ReactNode, span: BlockSpan, index: number) => ReactNode
  open: (path: string) => void
}
const headingTags = ['h2', 'h2', 'h3', 'h4', 'h5', 'h6', 'h6'] as const
const unresolved = new Map([
  ['ambiguous', '有多篇同名笔记，无法确定链接目标'],
  ['missing', '找不到这篇笔记'],
  ['outside', '链接指向当前笔记库以外的位置'],
  ['invalid', '链接格式有误'],
])

function webURL(target: string) {
  if (!/^https?:\/\//i.test(target)) return
  try {
    return new URL(target)
  } catch {
    // Leave malformed links as text without interrupting the rest of the note.
  }
}

function Embed({path, line, ancestors, open}: {path: string; line?: number; ancestors: string[]; open: Props['open']}) {
  const {revision} = useDesk()
  const [note, setNote] = useState<Document>()
  const [error, setError] = useState('')
  useEffect(() => {
    const ctl = new AbortController()
    readNote(path, ctl.signal)
      .then((n) => {
        if (ctl.signal.aborted) return
        const content = line ? section(n.content, n.headings || [], line) : frontmatter(n.content).body
        setNote({...n, content, headings: []})
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorText(e))
      })
    return () => ctl.abort()
  }, [path, line, revision])
  return (
    <span className="note-embed">
      <button className="reading-link" onClick={() => open(path)}>
        {note?.title || path}
      </button>
      {error || (note && <Reading doc={note} open={open} ancestors={ancestors} />)}
    </span>
  )
}

export function Reading({doc, open, children, change, block, ancestors = []}: Props) {
  const desk = useDesk()
  const nested = ancestors.length > 0
  const article = useRef<HTMLElement>(null)
  const outline = useRef<HTMLDetailsElement>(null)
  const headings = doc.headings || []
  const body = useMemo(() => {
    const {body: source} = frontmatter(doc.content)
    const tokens = source.trim() ? lex(source) : []
    return {
      spans: blockSpans(doc.content, source, tokens),
      tokens,
      tasks: taskOffsets(source, tokens).map((i) => (i < 0 ? -1 : i + doc.content.length - source.length)),
    }
  }, [doc.content])
  const byRaw = useMemo(() => new Map((doc.links || []).map((l) => [l.kind + '\0' + l.raw.trim(), l])), [doc.links])

  let taskIndex = 0
  function jumpTo(index: number) {
    if (!article.current) return
    const target = headingTargets(article.current, headings)[index]
    if (!target) return
    if (outline.current) outline.current.open = false
    // Only move the note's own scroll area, even on a transformed canvas.
    const viewport = target.closest<HTMLElement>('.note-scroll')
    if (viewport) viewport.scrollTop = headingOffset(viewport, target) - 12
    else target.scrollIntoView({block: 'start'})
    target.focus({preventScroll: true})
    return target
  }

  function link(target: string, label: ReactNode, key: number, kind: string) {
    // The index classifies wikilinks in inline properties separately.
    let ref =
      byRaw.get(kind + '\0' + target.trim()) ??
      (kind === 'wikilink' ? byRaw.get('property\0' + target.trim()) : undefined)
    if (isMedia(target) && (kind === 'image' || kind === 'embed' || kind === 'markdown') && !/^https?:/i.test(target))
      return (
        <Asset
          key={key}
          origin={doc.path}
          target={target}
          wiki={kind === 'embed'}
          label={typeof label === 'string' ? label : ''}
        />
      )
    if (!ref && desk && (kind === 'wikilink' || kind === 'embed')) {
      const found = resolveWiki(target, doc.path, desk.nodes, desk.info.aliases)
      ref = {
        kind,
        raw: target,
        status: found ? 'resolved' : found === null ? 'ambiguous' : 'missing',
        target: found || undefined,
      }
    }
    if (ref?.target && ref.status === 'resolved') {
      if (
        kind === 'embed' &&
        !ancestors.includes(ref.target) &&
        ref.target !== doc.path &&
        ancestors.length < 3 &&
        (!target.includes('#') || ref.targetLine)
      ) {
        return (
          <Embed
            key={ref.target + '#' + key}
            path={ref.target}
            line={ref.targetLine}
            open={open}
            ancestors={[...ancestors, doc.path]}
          />
        )
      }
      const path = ref.target
      const index = path === doc.path && ref.targetLine ? headings.findIndex((h) => h.line === ref.targetLine) : -1
      return (
        <button
          className="reading-link"
          key={key}
          title={path + (ref.fragment ? '#' + ref.fragment : '')}
          aria-description={
            index >= 0 ? '跳至本文 · ' + headings[index].text : '在画布中打开 · ' + path.split('/').pop()
          }
          onClick={() => (index >= 0 ? jumpTo(index) : open(path))}
        >
          {label}
        </button>
      )
    }
    if (ref) {
      if (desk && ref.status === 'missing' && (kind === 'wikilink' || kind === 'embed'))
        return (
          <button
            className="unresolved-link"
            key={key}
            title={'新建 ' + target}
            onClick={() => desk.missing(target, doc.path, ancestors[0])}
          >
            {label}
          </button>
        )
      const reason = unresolved.get(ref.status) || '当前索引未解析此链接'
      return (
        <span className="unresolved-link" key={key} title={reason + ' · ' + target}>
          {label}
        </span>
      )
    }
    const url = webURL(target)
    if (url) {
      // MyGo sends target="_blank" web links to the system browser once.
      return (
        <a
          key={key}
          href={url.href}
          target="_blank"
          rel="noopener noreferrer"
          title={url.href}
          aria-description={(native ? '在默认浏览器中打开' : '在新标签页中打开') + ' · ' + url.host}
        >
          {label}
          <Icon name="outgoing" />
        </a>
      )
    }
    return <span key={key}>{label}</span>
  }

  function text(value: string) {
    return value.split(/((?<![\p{L}\p{N}_/])#[\p{L}\p{N}_/-]+)/gu).map((part, i) =>
      i % 2 && !/^#\p{N}+$/u.test(part) ? (
        <button className="reading-tag" key={i} onClick={() => desk.searchTag(part.slice(1))}>
          {part}
        </button>
      ) : (
        part
      )
    )
  }

  function nodes(parts: Token[] | undefined, insideLink = false): ReactNode {
    return parts?.map((t, i): ReactNode => {
      switch (t.type) {
        case 'wiki': {
          if (insideLink) return t.raw
          const embed = t.raw.startsWith('!')
          const [target, ...alias] = t.raw.slice(embed ? 3 : 2, -2).split('|')
          return link(target, alias.join('|').trim() || target, i, embed ? 'embed' : 'wikilink')
        }
        case 'formula': {
          const block = t.raw.startsWith('$$')
          return <Formula key={i} value={t.raw.trim().slice(block ? 2 : 1, block ? -2 : -1)} block={block} />
        }
        case 'def':
        case 'checkbox':
        case 'space':
          return null
        case 'heading': {
          const Tag = headingTags[t.depth as number] || 'h3'
          return (
            <Tag key={i} tabIndex={-1}>
              {nodes(t.tokens)}
            </Tag>
          )
        }
        case 'paragraph':
          return <p key={i}>{nodes(t.tokens)}</p>
        case 'strong':
          return <strong key={i}>{nodes(t.tokens, insideLink)}</strong>
        case 'em':
          return <em key={i}>{nodes(t.tokens, insideLink)}</em>
        case 'del':
          return <del key={i}>{nodes(t.tokens, insideLink)}</del>
        case 'blockquote': {
          const callout = t.text.match(/^\[!([\w-]+)\]([+-]?)[ \t]*([^\n]*)\n?/)
          if (!callout) return <blockquote key={i}>{nodes(t.tokens)}</blockquote>
          const [, kind, fold, title] = callout
          const inner = nodes(lex(t.text.slice(callout[0].length)))
          return (
            <aside key={i} className="callout" data-kind={kind.toLowerCase()}>
              {fold ? (
                <details open={fold === '+'}>
                  <summary>{title || kind}</summary>
                  {inner}
                </details>
              ) : (
                <>
                  <strong>{title || kind}</strong>
                  {inner}
                </>
              )}
            </aside>
          )
        }
        case 'code':
          return <CodeBlock key={i} code={t.text} language={t.lang || ''} />
        case 'codespan':
          return <code key={i}>{t.text}</code>
        case 'link':
          return link(t.href, nodes(t.tokens, true), i, 'markdown')
        case 'image':
          return insideLink ? t.text : link(t.href, t.text || t.href, i, 'image')
        case 'br':
          return <br key={i} />
        case 'hr':
          return <hr key={i} />
        case 'list': {
          const list = t.items.map((item: {tokens: Token[]; task?: boolean; checked?: boolean}, j: number) => {
            const at = item.task ? body.tasks[taskIndex++] : -1
            return (
              <li key={j}>
                {item.task && (
                  <input
                    type="checkbox"
                    checked={!!item.checked}
                    disabled={!change || nested || !(at >= 0)}
                    aria-label="切换任务状态"
                    onChange={() => {
                      if (!/^[ xX]$/.test(doc.content[at])) return
                      change?.(doc.content.slice(0, at) + (item.checked ? ' ' : 'x') + doc.content.slice(at + 1))
                    }}
                  />
                )}
                {nodes(item.tokens)}
              </li>
            )
          })
          return t.ordered ? (
            <ol key={i} start={Number(t.start) || 1}>
              {list}
            </ol>
          ) : (
            <ul key={i}>{list}</ul>
          )
        }
        case 'table':
          return (
            <div className="reading-table" key={i}>
              <table>
                <thead>
                  <tr>
                    {t.header.map((c: {tokens: Token[]}, j: number) => (
                      <th key={j}>{nodes(c.tokens)}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {t.rows.map((row: {tokens: Token[]}[], j: number) => (
                    <tr key={j}>
                      {row.map((c, k) => (
                        <td key={k}>{nodes(c.tokens)}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        case 'text':
          return <span key={i}>{t.tokens ? nodes(t.tokens, insideLink) : insideLink ? t.text : text(t.text)}</span>
        case 'escape':
        case 'html':
          return <span key={i}>{t.text}</span>
        default:
          return <span key={i}>{t.raw}</span>
      }
    })
  }

  return (
    <article className="reading" ref={article}>
      {!nested && headings.length > 0 && (
        <NoteOutline article={article} headings={headings} title={doc.title || doc.path} jumpTo={jumpTo} />
      )}
      {headings.length >= 4 && (
        <details className="reading-outline" ref={outline}>
          <summary>本文目录（{headings.length}）</summary>
          <ol>
            {headings.map((heading, i) => (
              <li key={heading.line}>
                <button className="reading-link" onClick={() => jumpTo(i)}>
                  {heading.text || '第 ' + heading.line + ' 行'}
                </button>
              </li>
            ))}
          </ol>
        </details>
      )}
      {body.tokens.length
        ? block
          ? (nodes(body.tokens) as ReactNode[]).map((node, i) => {
              const span = body.spans[i]
              return node && span ? block(node, span, i) : node
            })
          : nodes(body.tokens)
        : children}
    </article>
  )
}
