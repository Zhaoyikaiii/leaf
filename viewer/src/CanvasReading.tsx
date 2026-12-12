import {useEffect, useLayoutEffect, useRef, useState, type RefObject, type ReactNode, type MouseEvent} from 'react'
import type {CanvasDraft} from './canvasDraft'
import type {BlockSpan} from './markdown'
import {Reading} from './Reading'
import {headingOffset} from './outline'
import {CardEditor, type Edit} from './CardEditor'

export function CanvasReading({
  session,
  open,
  children,
  cursor,
  fresh,
}: {
  session: CanvasDraft
  open: (path: string) => void
  children: ReactNode
  cursor: RefObject<number>
  fresh: boolean
}) {
  const {doc, recover} = session.snapshot()
  const current = doc!
  const blocked = !!recover
  const [edit, setEdit] = useState<Edit>()
  const lastText = useRef('')
  const bodyRef = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    // CodeMirror counts LF as one character even in a CRLF file.
    if (!cursor.current) return
    const viewport = bodyRef.current!.closest<HTMLElement>('.card-body-scroll')
    if (!viewport) return
    const line = current.content.replace(/\r\n/g, '\n').slice(0, cursor.current).split('\n').length
    const blocks = bodyRef.current!.querySelectorAll<HTMLElement>('[data-source-line]')
    const block = Array.from(blocks)
      .reverse()
      .find((node) => Number(node.dataset.sourceLine) <= line)
    if (block) viewport.scrollTop = headingOffset(viewport, block) - 12
  }, [])
  const finish = () => setEdit(undefined)
  const editing = edit && !blocked && lastText.current === current.content ? edit : undefined
  useEffect(() => {
    if (edit && !editing) finish()
  }, [edit, editing])
  useEffect(() => {
    if (fresh) begin({start: current.content.length, end: current.content.length, line: 0})
  }, [fresh])
  function begin(span: BlockSpan, e?: MouseEvent<HTMLElement>) {
    if (blocked) return
    if (e) {
      if (
        (e.target as Element).closest('a,button,input,summary,textarea,select,.note-embed,.inline-source') ||
        !window.getSelection()?.isCollapsed
      )
        return
    }
    const raw = current.content.slice(span.start, span.end).replace(/\r\n/g, '\n')
    let offset = raw.length
    const selection = window.getSelection()
    if (e && selection?.focusNode?.nodeType === Node.TEXT_NODE && e.currentTarget.contains(selection.focusNode)) {
      const r = document.createRange()
      r.selectNodeContents(e.currentTarget)
      r.setEnd(selection.focusNode, selection.focusOffset)
      const prefix = r.toString()
      const nodeText = selection.focusNode.textContent || ''
      const at = raw.indexOf(nodeText, Math.max(0, prefix.length - selection.focusOffset))
      offset = at >= 0 ? at + selection.focusOffset : Math.min(prefix.length, raw.length)
    }
    lastText.current = current.content
    setEdit({...span, offset, initial: current, append: !e})
  }
  const body = editing?.initial || current
  function field() {
    return (
      <CardEditor
        key={editing!.start}
        session={session}
        edit={editing}
        open={open}
        cursor={cursor}
        finish={finish}
        changed={(value) => {
          lastText.current = value
        }}
      />
    )
  }
  return (
    <div ref={bodyRef}>
      <Reading
        doc={body}
        open={open}
        change={editing || blocked ? undefined : session.replace}
        block={(node, span, index) => (
          <div
            key={index}
            className="inline-block"
            data-source-line={span.line}
            onClick={(e) => {
              if (editing) {
                if (editing.start === span.start) return
                const delta = current.content.length - editing.initial.content.length
                if (span.start > editing.start) span = {...span, start: span.start + delta, end: span.end + delta}
              }
              begin(span, e)
            }}
          >
            {editing && !editing.append && editing.start === span.start ? field() : node}
          </div>
        )}
      >
        {children}
      </Reading>
      {editing?.append ? (
        field()
      ) : (
        <button
          className="inline-append"
          disabled={blocked}
          onClick={() => begin({start: current.content.length, end: current.content.length, line: 0})}
        >
          ＋ 继续写作
        </button>
      )}
    </div>
  )
}
