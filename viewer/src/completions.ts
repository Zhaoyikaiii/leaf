import {autocompletion, type CompletionContext} from '@codemirror/autocomplete'
import {EditorView, keymap, type Command} from '@codemirror/view'
import {redo, undo} from '@codemirror/commands'
import {suggestions} from './vault'
import type {useWorkspace} from './desk'

export function completions(get: () => ReturnType<typeof useWorkspace>) {
  return autocompletion({
    override: [
      (ctx: CompletionContext) => {
        const {nodes, info, schema} = get()
        const wiki = ctx.matchBefore(/\[\[[^\[\]\n|#]*$/)
        if (wiki) {
          const q = wiki.text.slice(2)
          return {
            from: wiki.from + 2,
            filter: false,
            options: suggestions(q, nodes, info.aliases).map((n) => ({
              label: n.title,
              detail: n.path,
              type: 'text',
              apply(view: EditorView, _c: unknown, from: number, to: number) {
                const suffix = view.state.sliceDoc(to, to + 2)
                view.dispatch({
                  changes: {from, to: to + (suffix === ']]' ? 2 : 0), insert: '/' + n.path + ']]'},
                  selection: {anchor: from + n.path.length + 3},
                })
              },
            })),
          }
        }
        const tag = ctx.matchBefore(/(?:^|\s)#[\p{L}\p{N}_/-]*$/u)
        if (tag)
          return {
            from: tag.from + tag.text.indexOf('#') + 1,
            options: info.tags.map((label) => ({label, type: 'keyword'})),
          }
        const field = ctx.matchBefore(/^[\p{L}\p{N}_-]*:?:?$/u)
        if (field && (ctx.explicit || field.text)) {
          const names = [...new Set([...(schema.relations || []).map((r) => r.name), ...(info.relations || [])])]
          if (names.length)
            return {
              from: field.from,
              options: names.map((name) => ({
                label: name + '::',
                type: 'property',
                apply: name + ':: ',
              })),
            }
        }
        return null
      },
    ],
  })
}

function wrap(left: string, right = left): Command {
  return (view) => {
    const {from, to} = view.state.selection.main
    view.dispatch({
      changes: {from, to, insert: left + view.state.sliceDoc(from, to) + right},
      selection: {anchor: from + left.length, head: to + left.length},
      scrollIntoView: true,
    })
    view.focus()
    return true
  }
}
function heading(view: EditorView) {
  const line = view.state.doc.lineAt(view.state.selection.main.from)
  const old = line.text.match(/^#{1,6} /)?.[0] || ''
  view.dispatch({changes: {from: line.from, to: line.from + old.length, insert: old === '## ' ? '' : '## '}})
  view.focus()
  return true
}
export const formats: [string, string, Command][] = [
  ['粗体', 'Mod-b', wrap('**')],
  ['标题', 'Mod-Shift-h', heading],
  ['代码块', 'Mod-Alt-c', wrap('\n```\n', '\n```\n')],
  ['撤销', 'Mod-z', undo],
  ['重做', 'Mod-Shift-z', redo],
]
export const formatting = keymap.of(formats.map(([, key, run]) => ({key, run})))
