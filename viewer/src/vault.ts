import {parseDocument, isMap} from 'yaml'
import type {GlobalNode} from './globalTypes'

export interface Property {
  type: string
  values?: string[]
  min?: number
  max?: number
  default?: unknown
}
export interface Entity {
  entity: string
  match: {path?: string; tag_prefix?: string; filename_regex?: string; frontmatter?: {key: string; equals: string}}
  description?: string
  scope_dir?: string
  required_keys?: string[]
  required_headings?: string[]
  properties?: Record<string, Property>
  protected_blocks?: Record<string, string>
}
export interface ScopedProperties {
  scope_dir: string
  properties: Record<string, Property>
}
export interface Relation {
  name: string
  from?: string | string[]
  to?: string | string[]
  is_hierarchy?: boolean
  acyclic?: boolean
  description?: string
}
export interface SchemaView {
  name: string
  description?: string
  anchor?: string
  direction?: string
  relation?: string
  tree_scope?: string
  max_depth?: number
  entity?: string
  folder?: string
  tags?: string[]
  where?: Record<string, unknown>
  q?: string
  include_superseded?: boolean
  ancestors?: boolean
}
export interface Schema {
  entities?: Entity[]
  relations?: Relation[]
  views?: SchemaView[]
  keys?: string[]
  properties?: Record<string, Property>
  scoped_properties?: ScopedProperties[]
  supersession_relation?: string
  lint?: {enforce?: boolean}
}

export function yamlDoc(source: string) {
  const doc = parseDocument(source || '{}')
  if (doc.errors.length) throw doc.errors[0]
  if (doc.contents === null) doc.contents = parseDocument('{}').contents
  if (!isMap(doc.contents)) throw Error('需要 YAML 键值表')
  return doc
}
export function readSchema(raw: string): Schema {
  try {
    const schema = yamlDoc(raw).toJS({maxAliasCount: 30}) as Schema
    return {
      ...schema,
      entities: schema.entities ?? [],
      relations: schema.relations ?? [],
      views: schema.views ?? [],
      properties: schema.properties ?? {},
    }
  } catch {
    return {}
  }
}
export const frontPattern = /^\uFEFF?---[ \t]*\r?\n([\s\S]*?)^(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/m
export function frontmatter(content: string) {
  const match = content.match(frontPattern)
  if (match?.index === 0) return {source: match[1], body: content.slice(match[0].length)}
  return {source: '', body: content.replace(/^\uFEFF/, '')}
}

export function updateField(content: string, key: string, value: unknown) {
  const {source, body} = frontmatter(content)
  if (!source && /^\uFEFF?---[ \t]*\r?\n/.test(content) && body === content.replace(/^\uFEFF/, ''))
    throw Error('请先在源码中检查属性分隔符')
  const doc = yamlDoc(source)
  if (value === undefined) doc.delete(key)
  else doc.set(key, value)
  if (isMap(doc.contents)) doc.contents.flow = false
  const header = '---\n' + doc.toString({lineWidth: 0}) + '---\n'
  return (
    (content.startsWith('\uFEFF') ? '\uFEFF' : '') +
    (content.includes('\r\n') ? header.replace(/\r?\n/g, '\r\n') : header) +
    body
  )
}

export const ext = /\.(?:md|markdown|mdown|mkd)$/i
export const markdownPath = (value: string) => (ext.test(value) ? value : value + '.md')
export const basename = (path: string) => path.split('/').at(-1)!.replace(ext, '')
export function wikiPath(target: string, origin: string) {
  const name = target.split(/[|#]/)[0].trim()
  if (!name || /^[a-z]+:|^\/\/|[\[\]\\]/i.test(name)) return ''
  const parts = name.startsWith('./') || name.startsWith('../') ? origin.split('/').slice(0, -1) : []
  for (const part of name.split('/')) {
    if (part === '..') {
      if (!parts.length) return ''
      parts.pop()
    } else if (part && part !== '.') parts.push(part)
  }
  return parts.length ? markdownPath(parts.join('/')) : ''
}
export function resolveWiki(target: string, origin: string, nodes: GlobalNode[], aliases: Record<string, string[]>) {
  const raw = target.split(/[|#]/)[0].trim().toLowerCase()
  if (!raw) return origin
  const full = wikiPath(raw, origin).toLowerCase().replace(ext, '')
  const unique = (matches: GlobalNode[]) => (matches.length > 1 ? null : matches[0]?.path)
  if (raw.includes('/')) {
    const exact = unique(nodes.filter((n) => n.path.toLowerCase().replace(ext, '') === full))
    if (exact !== undefined || /^(?:\.{1,2})?\//.test(raw)) return exact
    return unique(
      nodes.filter((n) =>
        n.path
          .toLowerCase()
          .replace(ext, '')
          .endsWith('/' + full)
      )
    )
  }
  const stem = unique(nodes.filter((n) => basename(n.path).toLowerCase() === raw.replace(ext, '')))
  if (stem !== undefined) return stem
  const title = unique(nodes.filter((n) => n.title.toLowerCase() === raw))
  return title !== undefined
    ? title
    : unique(nodes.filter((n) => aliases[n.path]?.some((a) => a.toLowerCase() === raw)))
}

export function suggestions(q: string, nodes: GlobalNode[], aliases: Record<string, string[]>) {
  const term = q.toLowerCase()
  const hits: {node: GlobalNode; rank: number}[] = []
  for (const node of nodes) {
    let rank = Infinity
    for (const text of [node.title, node.path, ...(aliases[node.path] || [])]) {
      const value = text.toLowerCase()
      if (value.includes(term)) rank = Math.min(rank, value === term ? 0 : value.startsWith(term) ? 1 : 2)
      else if (rank > 3) {
        let at = -1
        for (const c of term) {
          at = value.indexOf(c, at + 1)
          if (at < 0) break
        }
        if (at >= 0) rank = 3
      }
    }
    if (Number.isFinite(rank)) hits.push({node, rank})
  }
  return hits
    .sort((a, b) => a.rank - b.rank)
    .slice(0, 60)
    .map((h) => h.node)
}
export function section(content: string, headings: {level: number; line: number}[], line: number) {
  const i = headings.findIndex((h) => h.line === line)
  if (i < 0) return ''
  const end = headings.slice(i + 1).find((h) => h.level <= headings[i].level)
  return content
    .split('\n')
    .slice(line - 1, end ? end.line - 1 : undefined)
    .join('\n')
}
