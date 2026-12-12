import {useLayoutEffect, useRef, type RefObject} from 'react'
import {EditorView, keymap, lineNumbers, highlightActiveLine} from '@codemirror/view'
import {EditorState, Prec} from '@codemirror/state'
import {defaultKeymap, history, historyKeymap} from '@codemirror/commands'
import {searchKeymap} from '@codemirror/search'
import {defaultHighlightStyle, syntaxHighlighting} from '@codemirror/language'
import {markdown} from '@codemirror/lang-markdown'
import {yamlFrontmatter} from '@codemirror/lang-yaml'
import {lintGutter, openLintPanel, setDiagnostics} from '@codemirror/lint'
import {errorText, uploadAsset, type Document} from './api'
import type {CanvasDraft} from './canvasDraft'
import {useDesk} from './desk'
import {formats, formatting, completions} from './completions'
import {resolveWiki} from './vault'
import type {BlockSpan} from './markdown'

function encode(file: File) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',')[1])
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

export interface Edit extends BlockSpan {
  initial: Document
  offset: number
  append: boolean
}

interface Props {
  session: CanvasDraft
  open: (path: string) => void
  edit?: Edit
  finish?: () => void
  changed?: (content: string) => void
  cursor: RefObject<number>
  lintPanel?: number
}

// The same CodeMirror extensions operate on a single block or the whole card.
// Block offsets are UTF-16 offsets into the original file, including CRLFs.
export function CardEditor({session, open, edit, finish, changed, cursor, lintPanel}: Props) {
  const desk = useDesk()
  const mount = useRef<HTMLDivElement>(null)
  const cm = useRef<EditorView | null>(null)
  const live = useRef({desk, finish, open, changed})
  live.current = {desk, finish, open, changed}
  const {doc, issues} = session.snapshot()
  const content = doc!.content
  useLayoutEffect(() => {
    const {path} = doc!
    const initial = edit?.initial.content ?? content
    const lineBreak = initial.includes('\r\n') ? '\r\n' : '\n'
    const start = edit?.start ?? 0,
      end = edit?.end ?? initial.length
    const head = initial.slice(0, start),
      tail = initial.slice(end)
    const gap =
      !edit?.append || !head || head.endsWith(lineBreak + lineBreak)
        ? ''
        : head.endsWith(lineBreak)
          ? lineBreak
          : lineBreak + lineBreak
    const raw = initial.slice(start, end).replace(/\r\n/g, '\n')
    const offset = head.replace(/\r\n/g, '\n').length + gap.replace(/\r\n/g, '\n').length
    const full = (value: string) => head + (value ? gap : '') + value + tail
    let destroyed = false
    let syncing = false
    const uploads = new Set<{at: number}>()
    function upload(view: EditorView, files: FileList | undefined, at: number) {
      const images = Array.from(files || []).filter((f) => /^image\/(png|jpeg|gif|webp)$/.test(f.type))
      if (!images.length) return false
      const current = live.current.desk
      const insertion = {at}
      uploads.add(insertion)
      session.uploading(1)
      void Promise.all(
        images.map(async (f) => {
          if (f.size > 32 * 1024 * 1024) throw Error('附件上限为 32 MiB')
          const name = await uploadAsset(
            current.root,
            current.prefs.folder,
            'image.' + f.type.slice(6),
            await encode(f)
          )
          return '![[' + name + ']]'
        })
      )
        .then((links) => {
          const insert = links.join('\n')
          const at = insertion.at
          if (!destroyed) {
            view.dispatch({changes: {from: at, insert}, selection: {anchor: at + insert.length}})
          } else {
            const text = view.state.doc
            if (session.snapshot().doc?.content !== full(text.sliceString(0, undefined, lineBreak))) {
              current.setIssue('正文已变化，请手动插入附件 · ' + insert)
              return
            }
            session.replace(
              full(
                text.sliceString(0, at, lineBreak) +
                  insert.replaceAll('\n', lineBreak) +
                  text.sliceString(at, undefined, lineBreak)
              )
            )
          }
        })
        .catch((e) => current.setIssue(errorText(e)))
        .finally(() => {
          uploads.delete(insertion)
          session.uploading(-1)
        })
      return true
    }
    const view = new EditorView({
      parent: mount.current!,
      state: EditorState.create({
        doc: raw,
        selection: {anchor: Math.min(edit?.offset ?? cursor.current, raw.length)},
        extensions: [
          EditorView.lineWrapping,
          history(),
          edit
            ? markdown()
            : [lineNumbers(), highlightActiveLine(), yamlFrontmatter({content: markdown()}), lintGutter()],
          EditorView.contentAttributes.of({'aria-label': edit ? '编辑当前段落' : '编辑笔记源码'}),
          syntaxHighlighting(defaultHighlightStyle, {fallback: true}),
          completions(() => live.current.desk),
          formatting,
          keymap.of([
            ...defaultKeymap,
            ...historyKeymap,
            ...searchKeymap,
            {
              key: 'Mod-s',
              run() {
                void session.save()
                return true
              },
            },
          ]),
          Prec.high(
            EditorView.domEventHandlers({
              blur() {
                if (edit)
                  requestAnimationFrame(() => {
                    if (!destroyed && !view.hasFocus) live.current.finish?.()
                  })
              },
              paste(e, v) {
                return upload(v, e.clipboardData?.files, v.state.selection.main.from)
              },
              drop(e, v) {
                return upload(
                  v,
                  e.dataTransfer?.files,
                  v.posAtCoords({x: e.clientX, y: e.clientY}) ?? v.state.selection.main.from
                )
              },
              click(e, v) {
                const pos = v.posAtCoords({x: e.clientX, y: e.clientY})
                if (pos === null) return false
                const line = v.state.doc.lineAt(pos)
                const task = line.text.match(/^\s*(?:[-*+]|\d+[.)])\s+\[([ xX])\](?:\s|$)/)
                if (task) {
                  const at = line.from + task[0].indexOf('[') + 1
                  if (Math.abs(pos - at) <= 1) {
                    v.dispatch({changes: {from: at, to: at + 1, insert: task[1] === ' ' ? 'x' : ' '}})
                    return true
                  }
                }
                if (!e.metaKey && !e.ctrlKey) return false
                for (const m of line.text.matchAll(/\[\[([^\]\n]+)\]\]/g)) {
                  if (pos < line.from + m.index || pos > line.from + m.index + m[0].length) continue
                  const w = live.current.desk
                  const found = resolveWiki(m[1], path, w.nodes, w.info.aliases)
                  if (found === null) w.setIssue('有多个同名目标，请补全路径')
                  else if (found) live.current.open(found)
                  else void w.missing(m[1], path)
                  return true
                }
                return false
              },
            })
          ),
          EditorView.updateListener.of((update) => {
            cursor.current = offset + update.state.selection.main.head
            if (!update.docChanged) return
            for (const upload of uploads) upload.at = update.changes.mapPos(upload.at, 1)
            if (syncing) return
            const value = full(update.state.doc.sliceString(0, undefined, lineBreak))
            live.current.changed?.(value)
            session.replace(value)
          }),
        ],
      }),
    })
    cm.current = view
    cursor.current = offset + view.state.selection.main.head
    if (!edit) session.check()
    let previous = content
    const unsubscribe = session.subscribe(() => {
      if (edit) return
      const next = session.snapshot().doc!.content
      if (previous === next) return
      previous = next
      const value = next.replace(/\r\n/g, '\n')
      if (value === view.state.doc.toString()) return
      syncing = true
      try {
        view.dispatch({
          changes: {from: 0, to: view.state.doc.length, insert: value},
          selection: {anchor: Math.min(value.length, cursor.current)},
        })
      } finally {
        syncing = false
      }
    })
    view.focus()
    view.dispatch({scrollIntoView: true})
    return () => {
      unsubscribe()
      destroyed = true
      view.destroy()
      cm.current = null
    }
  }, [session, edit])
  useLayoutEffect(() => {
    const view = cm.current
    if (!view || edit) return
    const text = view.state.doc
    view.dispatch(
      setDiagnostics(
        view.state,
        (issues || []).map((issue) => {
          const line = text.line(Math.max(1, Math.min(text.lines, issue.line)))
          return {
            from: line.from,
            to: line.to,
            severity: issue.warning ? ('warning' as const) : ('error' as const),
            message: issue.message,
            source: issue.code,
          }
        })
      )
    )
  }, [issues, edit])
  useLayoutEffect(() => {
    if (!edit && lintPanel && cm.current) openLintPanel(cm.current)
  }, [lintPanel, edit])
  return (
    <>
      {!edit && (
        <div className="source-tools">
          {formats.map(([title, key, run]) => (
            <button key={title} title={title + ' · ' + key} onClick={() => cm.current && run(cm.current)}>
              {title}
            </button>
          ))}
        </div>
      )}
      <div
        ref={mount}
        className={edit ? 'inline-source' : 'source-editor'}
        onKeyDownCapture={(e) => {
          if (
            edit &&
            e.key === 'Escape' &&
            !e.nativeEvent.isComposing &&
            !e.currentTarget.querySelector('.cm-tooltip-autocomplete')
          ) {
            e.preventDefault()
            e.stopPropagation()
            finish?.()
          }
        }}
      />
    </>
  )
}
