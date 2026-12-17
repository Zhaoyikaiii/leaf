import {Lexer, type Token} from 'marked'

const inline = /^(?:!?\[\[[^\]\n]+\]\]|\$\$[\s\S]+?\$\$|\$(?!\s)(?:\\.|[^$\n\\])+?\$)/
export function lex(source: string) {
  return new Lexer({
    gfm: true,
    extensions: {
      inline: [(src: string) => {
        const raw = src.match(inline)?.[0]
        return raw ? {type: raw.startsWith('$') ? 'formula' : 'wiki', raw} : undefined
      }],
      startInline: [(src: string) => src.search(/!?\[\[|\$/)],
      block: [(src: string) => {
        const raw = src.match(/^\$\$[\s\S]+?\$\$[ \t]*(?:\n|$)/)?.[0]
        return raw ? {type: 'formula', raw} : undefined
      }],
      startBlock: [(src: string) => src.search(/^\$\$/m)],
      renderers: {},
      childTokens: {},
    },
  }).lex(source)
}

export function taskOffsets(source: string, tokens: Token[]) {
  const offsets: number[] = [], normalized = source.replace(/\r\n/g, '\n')
  let cursor = 0
  for (const token of tokens) {
    const start = normalized.indexOf(token.raw, cursor)
    if (start < 0) continue
    cursor = start + token.raw.length
    if (token.type !== 'list' && token.type !== 'blockquote') continue
    let at = 0
    function visit(parts: Token[]) {
      for (const t of parts) {
        if (t.type === 'list_item' && t.task) {
          const first = t.raw.split('\n')[0].trimStart(), pos = token.raw.indexOf(first, at), index = first.search(/\[[ xX]\]/)
          if (pos < 0 || index < 0) { offsets.push(-1); continue }
          at = pos + index + 1
          const absolute = start + at
          offsets.push(absolute + (source.includes('\r\n') ? normalized.slice(0, absolute).split('\n').length - 1 : 0))
        }
        if (t.type === 'code') { const pos = token.raw.indexOf(t.raw, at); if (pos >= 0) at = pos + t.raw.length }
        if (t.type === 'list') visit(t.items)
        else if ('tokens' in t && t.tokens) visit(t.tokens)
      }
    }
    visit([token])
  }
  return offsets
}

export type BlockSpan = {start: number; end: number; line: number}
export function blockSpans(content: string, body: string, tokens: Token[]) {
  const normalized = body.replace(/\r\n/g, '\n')
  let cursor = 0, absolute = content.length - body.length, line = content.slice(0, absolute).split('\n').length
  function advance(to: number) {
    while (cursor < to) {
      if (normalized[cursor] === '\n') { if (content[absolute] === '\r') absolute++; line++ }
      absolute++; cursor++
    }
  }
  return tokens.map((t) => {
    const start = normalized.indexOf(t.raw, cursor)
    if (start < 0) return null
    advance(start)
    const span = {start: absolute, line, end: absolute}
    advance(start + t.raw.replace(/\n+$/, '').length)
    span.end = absolute
    advance(start + t.raw.length)
    return t.type === 'def' ? null : span
  })
}
