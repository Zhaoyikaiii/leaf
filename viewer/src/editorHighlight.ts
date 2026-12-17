import {HighlightStyle, syntaxHighlighting} from '@codemirror/language'
import {tags} from '@lezer/highlight'

// CSS variables let open Markdown and YAML editors follow palette changes without remounting.
export const editorHighlight = syntaxHighlighting(HighlightStyle.define([
  {tag: tags.heading, color: 'var(--ink)', fontWeight: '600'},
  {tag: tags.strong, fontWeight: 'bold'},
  {tag: tags.emphasis, fontStyle: 'italic'},
  {tag: tags.strikethrough, textDecoration: 'line-through'},
  {tag: [tags.link, tags.url], color: 'var(--accent)', textDecoration: 'underline'},
  {tag: [tags.propertyName, tags.attributeName, tags.inserted], color: 'var(--accent)'},
  {tag: [tags.string, tags.special(tags.string), tags.monospace], color: 'var(--string)'},
  {tag: tags.number, color: 'var(--number)'},
  {tag: [tags.bool, tags.null, tags.atom, tags.keyword, tags.labelName], color: 'var(--keyword)'},
  {tag: tags.comment, color: 'var(--muted)', fontStyle: 'italic'},
  {tag: [tags.meta, tags.punctuation, tags.processingInstruction], color: 'var(--muted)'},
  {tag: [tags.invalid, tags.deleted], color: 'var(--danger)'},
]))
