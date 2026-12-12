import {useMemo, useRef, type ReactNode} from 'react'
import {Lexer, type Token} from 'marked'
import {native, type Document} from './api'
import {Icon} from './Icon'

interface Props {
  doc: Document
  children?: ReactNode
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

export function Reading({doc, open, children}: Props) {
  const article = useRef<HTMLElement>(null)
  const outline = useRef<HTMLDetailsElement>(null)
  const headings = doc.headings || []
  const body = useMemo(() => {
    const front = doc.content.match(/^\uFEFF?---[ \t]*\r?\n([\s\S]*?)\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/)
    const source = front ? doc.content.slice(front[0].length) : doc.content
    return {
      meta: front?.[1],
      tokens: source.trim() ? new Lexer({gfm: true}).lex(source) : [],
    }
  }, [doc.content])
  const byRaw = useMemo(() => new Map((doc.links || []).map((l) => [l.kind + '\0' + l.raw.trim(), l])), [doc.links])

  function jumpTo(index: number) {
    const rendered = article.current?.querySelectorAll<HTMLElement>('h2,h3,h4,h5,h6')
    if (!rendered || !headings[index]) return
    const target =
      rendered.length === headings.length
        ? rendered[index]
        : [...rendered].find((h) => h.textContent === headings[index].text)
    if (!target) return
    if (outline.current) outline.current.open = false
    target.focus({preventScroll: true})
    // Only move the note's own scroll area, even on a transformed canvas.
    const viewport = target.closest<HTMLElement>('.note-scroll')
    if (viewport) {
      const rect = viewport.getBoundingClientRect()
      const scale = rect.height / viewport.offsetHeight || 1
      viewport.scrollTop += (target.getBoundingClientRect().top - rect.top) / scale - 12
    } else {
      target.scrollIntoView({block: 'start'})
    }
  }

  function link(target: string, label: ReactNode, key: number, kind: string) {
    // The index classifies wikilinks in inline properties separately.
    const ref =
      byRaw.get(kind + '\0' + target.trim()) ??
      (kind === 'wikilink' ? byRaw.get('property\0' + target.trim()) : undefined)
    if (ref?.target && ref.status === 'resolved') {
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
    return value.split(/(!?\[\[[^\]\n]+\]\])/g).map((part, i) => {
      if (i % 2 === 0) return part
      const embed = part.startsWith('!')
      const [target, ...alias] = part.slice(embed ? 3 : 2, -2).split('|')
      return link(target, alias.join('|').trim() || target, i, embed ? 'embed' : 'wikilink')
    })
  }

  function nodes(parts: Token[] | undefined, insideLink = false): ReactNode {
    return parts?.map((t, i): ReactNode => {
      switch (t.type) {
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
        case 'blockquote':
          return <blockquote key={i}>{nodes(t.tokens)}</blockquote>
        case 'code':
          return (
            <pre key={i}>
              <code>{t.text}</code>
            </pre>
          )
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
          const list = t.items.map((item: {tokens: Token[]; task?: boolean; checked?: boolean}, j: number) => (
            <li key={j}>
              {item.task && <input type="checkbox" checked={!!item.checked} readOnly disabled />}
              {nodes(item.tokens)}
            </li>
          ))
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
      {body.meta && (
        <details className="frontmatter">
          <summary>笔记属性</summary>
          <pre>{body.meta}</pre>
        </details>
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
      {body.tokens.length ? nodes(body.tokens) : children}
    </article>
  )
}
