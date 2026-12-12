import {nodeTypeLabel} from './globalTypes'
import {Icon} from './Icon'
import {CopyPath, NotePanels, type NoteContentProps} from './CardContent'

export type {Connections} from './CardContent'

interface Props extends NoteContentProps {
  local: boolean
  close: () => void
  focus: (path: string) => void
}

export function Inspector({local, close, focus, ...content}: Props) {
  const {note} = content
  return (
    <aside className="inspector" aria-label="笔记详情">
      <div className="inspector-top">
        <span>
          <Icon name="file" />
          笔记详情
        </span>
        <div className="inspector-actions">
          <CopyPath key={note.path} path={note.path} />
          <button className="icon-button" aria-label="关闭笔记详情" onClick={close}>
            <Icon name="close" />
          </button>
        </div>
      </div>
      <div className="note-head">
        <h2 title={note.title || note.path}>{note.title || note.path}</h2>
        <p title={note.path}>
          {note.node_type && <span className="note-type">{nodeTypeLabel(note.node_type)}</span>}
          {note.path}
        </p>
        <button className="plain-button" onClick={() => focus(note.path)} disabled={local}>
          <Icon name="focus" />
          {local ? '当前中心笔记' : '查看局部图谱'}
        </button>
      </div>
      <NotePanels {...content} />
    </aside>
  )
}
