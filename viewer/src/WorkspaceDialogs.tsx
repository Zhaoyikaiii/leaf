import {useEffect, useState, type ReactNode} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {readNote, useDesk, type Job} from './desk'
import {Desktop, Library, type Settings, type ReplaceResult} from './mygo'
import {errorText} from './api'
import {markdownPath} from './vault'
import {Field} from './Properties'
import {propertyRuleFor} from './queryBuilder'

function Dialog({
  title,
  children,
  submit,
  label,
  wide = false,
  disabled = false,
}: {
  title: string
  children: ReactNode
  submit: () => Promise<void> | void
  label: string
  wide?: boolean
  disabled?: boolean
}) {
  const {dismiss} = useDesk()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  function close() {
    if (!busy) dismiss()
  }
  return (
    <Modal title={title} close={close} className={'vault-modal' + (wide ? ' wide' : '')}>
      <form
        onSubmit={async (e) => {
          e.preventDefault()
          if (busy || disabled) return
          setBusy(true)
          setError('')
          try {
            await submit()
          } catch (e) {
            setError(errorText(e))
          } finally {
            setBusy(false)
          }
        }}
      >
        <div className="modal-head">
          <h2>{title}</h2>
          <button type="button" className="icon-button" aria-label="关闭" onClick={close}>
            <Icon name="close" />
          </button>
        </div>
        <fieldset disabled={busy}>{children}</fieldset>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="modal-actions">
          <button type="button" className="plain-button" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="primary-button" disabled={busy || disabled}>
            {busy ? '处理中…' : label}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export function WorkspaceDialogs({moved}: {moved: (from: string, to: string) => void}) {
  const {job} = useDesk()
  if (!job) return null
  switch (job.action) {
    case 'settings':
      return <SettingsPanel />
    case 'replace':
      return <ReplacePanel find={job.path} />
    default:
      return <FileDialog job={job} moved={moved} />
  }
}
const titles = {
  create: '新建笔记',
  mkdir: '新建文件夹',
  move: '重命名或移动笔记',
  folder: '重命名或移动文件夹',
  archive: '归档笔记',
  trash: '移入回收站',
  replace: '',
  settings: '',
}
function FileDialog({job, moved}: {job: Job; moved: (from: string, to: string) => void}) {
  const desk = useDesk()
  const {info, schema, root} = desk
  const {path, action} = job
  const [target, setTarget] = useState(job.destination ?? (action === 'archive' ? 'Archive/' + path : path))
  const [rule, setRule] = useState(-1)
  const source = job.missing ? undefined : job.placement?.from
  const [relation, setRelation] = useState('links_to')
  const [custom, setCustom] = useState('')
  const [reverse, setReverse] = useState(false)
  const name = (relation || custom).trim().toLowerCase()
  const declared = new Map((schema.relations ?? []).map((r) => [r.name, r]))
  const relations = [...new Set([...declared.keys(), ...(info.relations || [])])].filter((r) => r && r !== 'links_to')
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [hash, setHash] = useState('')
  const [error, setError] = useState('')
  const needsHash = ['move', 'archive', 'trash'].includes(action)
  useEffect(() => {
    if (!needsHash) return
    const ctl = new AbortController()
    readNote(path, ctl.signal)
      .then((note) => {
        if (!ctl.signal.aborted) setHash(note.content_hash)
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorText(e))
      })
    return () => ctl.abort()
  }, [path, needsHash])
  const entities = schema.entities || []
  const entity = entities[rule]
  const keys =
    entity?.required_keys?.filter(
      (k) =>
        !(source && reverse && name !== 'links_to' && k.toLowerCase() === name) &&
        k !== entity.match.frontmatter?.key &&
        !(k === 'tags' && entity.match.tag_prefix)
    ) || []
  const linkPath = reverse ? source : !target.trim() || target.endsWith('/') ? '新笔记.md' : markdownPath(target.trim())
  const wiki = '[[/' + linkPath + ']]'
  const title = source ? '关联新笔记' : titles[action]
  async function submit() {
    const dest = target.trim()
    if (action !== 'trash' && (!dest || dest.endsWith('/'))) throw Error('请输入名称')
    if (action === 'create') {
      const properties: Record<string, string> = {}
      for (const k of keys) {
        const type = schema.properties?.[k]
        const value = values[k] ?? type?.default ?? (type?.type === 'boolean' ? false : '')
        if (String(value) === '') throw Error('请填写 ' + k)
        properties[k] = String(value)
      }
      if (source && !/^[\p{L}\p{N}_][\p{L}\p{N}_-]*$/u.test(name)) throw Error('关系名可用文字、数字、下划线和连字符')
      await desk.create(
        {
          path: markdownPath(dest),
          entity: entity?.entity,
          properties,
          ...(source && {source, relation: name, reverse}),
        },
        {...job.placement, reverse}
      )
    } else if (action === 'mkdir') {
      await Library.createFolder(root, dest)
    } else {
      const req = {path, expected_hash: hash, destination: markdownPath(dest)}
      let next = ''
      if (action === 'folder') next = (await Library.renameFolder(root, path, dest)).path
      if (action === 'move') next = (await Library.moveNote(root, req)).path
      if (action === 'archive') next = (await Library.archiveNote(root, req)).path
      if (action === 'trash') await Library.trashNote(root, path, hash)
      moved(path, next)
    }
    desk.dismiss()
    if (action !== 'create') desk.refresh()
  }
  return (
    <Dialog
      title={title}
      label={
        action === 'trash'
          ? title
          : action === 'create'
            ? '创建并打开'
            : action === 'mkdir'
              ? '创建'
              : action === 'archive'
                ? '归档'
                : '确认移动'
      }
      submit={submit}
      disabled={needsHash && !hash}
    >
      {action === 'create' && entities.length > 0 && (
        <label>
          实体类型
          <select
            value={rule}
            onChange={(e) => {
              const next = Number(e.target.value)
              const folder = entities[next]?.match.path?.match(/^([^*?{}[\]]+\/)\*\*$/)?.[1]
              if (folder && !job.missing) setTarget(folder + target.split('/').pop())
              setRule(next)
              setValues({})
            }}
          >
            <option value={-1}>普通笔记</option>
            {entities.map((e, i) => (
              <option key={i} value={i}>
                {e.entity} {e.match.path || ''}
              </option>
            ))}
          </select>
        </label>
      )}
      {needsHash || action === 'folder' ? <p className="index-root">{path}</p> : null}
      {action !== 'trash' && (
        <label>
          {action === 'create' ? '标题或库内路径' : '库内路径'}
          <input
            readOnly={job.missing}
            autoFocus
            required
            value={target}
            placeholder="文件夹/名称"
            onChange={(e) => setTarget(e.target.value)}
          />
        </label>
      )}
      {source && (
        <>
          <p className="index-root">源笔记 · {source}</p>
          <label>
            关联方式
            <select
              value={relation}
              onChange={(e) => {
                const next = e.target.value
                setRelation(next)
                const rel = declared.get(next)
                if (rel?.is_hierarchy || (next && next === schema.supersession_relation)) setReverse(true)
              }}
            >
              <option value="links_to">正文双链 · links_to</option>
              {relations.map((r) => {
                const desc = declared.get(r)?.description
                return (
                  <option key={r} value={r}>
                    {r}
                    {desc ? ' · ' + desc : ''}
                  </option>
                )
              })}
              <option value="">自定义关系</option>
            </select>
          </label>
          {!relation && (
            <label>
              关系名称
              <input
                required
                value={custom}
                placeholder="例如 depends_on"
                onChange={(e) => setCustom(e.target.value)}
              />
            </label>
          )}
          <label>
            方向
            <select value={reverse ? 'reverse' : 'forward'} onChange={(e) => setReverse(e.target.value === 'reverse')}>
              <option value="forward">源笔记 → 新笔记</option>
              <option value="reverse">新笔记 → 源笔记</option>
            </select>
          </label>
          {name && (
            <p className="link-preview">
              {reverse ? '新笔记' : '源笔记'}
              {name === 'links_to' ? '正文末尾' : reverse ? '属性' : '行内关系'}
              <code>
                {name === 'links_to' ? wiki : reverse ? name + ': ' + JSON.stringify(wiki) : name + ':: ' + wiki}
              </code>
            </p>
          )}
        </>
      )}
      {action === 'trash' && <p>文件将移入库内的 .trash/，可从该目录手动恢复。其他笔记的链接将保留。</p>}
      {action === 'archive' && <p>归档会保留笔记原文，不重写其他笔记的链接。</p>}
      {(action === 'move' || action === 'folder') && <p>同时更新指向此位置的双链、关系属性和相对链接。</p>}
      {entity?.description && <p>{entity.description}</p>}
      {entity?.protected_blocks && <p>自动插入受保护区块 · {Object.keys(entity.protected_blocks).join('、')}</p>}
      {keys.map((k) => (
        <div key={rule + ':' + k} className="required-field">
          {k} *
          <Field
            name={k}
            entity={entity?.entity}
            notePath={target}
            required
            value={values[k] ?? propertyRuleFor(schema, k, entity?.entity, target)?.default}
            change={(v) => setValues({...values, [k]: v})}
          />
        </div>
      ))}
      {error && <p className="inline-error">{error}</p>}
    </Dialog>
  )
}

function ReplacePanel({find}: {find: string}) {
  const {root, refresh, dismiss, setIssue} = useDesk()
  const [term, setTerm] = useState(find)
  const [replacement, setReplacement] = useState('')
  const [preview, setPreview] = useState<ReplaceResult>()
  return (
    <Dialog
      wide
      title="全库查找替换"
      disabled={!term || term === replacement || preview?.matches.length === 0}
      label={preview ? '替换 ' + preview.matches.length + ' 篇笔记' : '预览匹配'}
      submit={async () => {
        const result = await Library.replace(root, term, replacement, preview?.token || '').catch((e) => {
          setPreview(undefined)
          throw e
        })
        if (!preview) {
          setPreview(result)
          return
        }
        refresh()
        dismiss()
        setIssue('已替换 ' + result.matches.length + ' 篇笔记')
      }}
    >
      <label>
        查找
        <input
          autoFocus
          required
          value={term}
          onChange={(e) => {
            setTerm(e.target.value)
            setPreview(undefined)
          }}
        />
      </label>
      <label>
        替换为
        <input
          value={replacement}
          onChange={(e) => {
            setReplacement(e.target.value)
            setPreview(undefined)
          }}
        />
      </label>
      <p>区分大小写，按字面匹配所有 Markdown 原文，包括属性和代码。替换后无法用编辑器撤销。</p>
      {preview && (
        <div className="matches">
          {preview.matches.length
            ? preview.matches.map((m) => (
                <div key={m.path}>
                  <strong>
                    {m.path} · {m.count} 处
                  </strong>
                  <p>{m.snippet}</p>
                </div>
              ))
            : '没有匹配'}
        </div>
      )}
    </Dialog>
  )
}

function SettingsPanel() {
  const desk = useDesk()
  const [prefs, setPrefs] = useState(desk.prefs)
  const [model, setModel] = useState('')
  const [message, setMessage] = useState('')
  const [cli, setCli] = useState('')
  useEffect(() => {
    Desktop.mcpCommand()
      .then((value) => setCli(value || 'leaf'))
      .catch((e) => setMessage(errorText(e)))
  }, [])
  useEffect(() => {
    Desktop.preferences()
      .then((p) => setModel(p.model || ''))
      .catch((e) => setMessage(errorText(e)))
  }, [])
  async function copy(client: string) {
    const args = ['mcp', '-root', desk.root, ...(model ? ['-model', model] : [])]
    const payload =
      client === 'Codex'
        ? '[mcp_servers.leaf]\ncommand = ' + JSON.stringify(cli) + '\nargs = ' + JSON.stringify(args)
        : JSON.stringify({mcpServers: {leaf: {command: cli, args}}}, null, 2)
    try {
      await Desktop.copyPath(payload)
      setMessage('已复制 ' + client + ' 配置')
    } catch (e) {
      setMessage(errorText(e))
    }
  }
  return (
    <Dialog
      title="设置"
      label="保存写作设置"
      wide
      submit={() => {
        if (prefs.folder.split('/').some((p) => !p || p === '.' || p === '..') || /[\[\]|#\\]/.test(prefs.folder))
          throw Error('请使用有效的库内附件目录')
        desk.savePrefs(prefs)
        desk.dismiss()
      }}
    >
      <h3>写作</h3>
      <label>
        附件目录
        <input required value={prefs.folder} onChange={(e) => setPrefs({...prefs, folder: e.target.value})} />
      </label>
      <div className="settings-grid">
        {(
          [
            ['font', '字号 · px', 12, 32],
            ['width', '行宽 · px', 360, 1600],
            ['delay', '自动保存 · ms', 250, 30000],
          ] as const
        ).map(([key, label, min, max]) => (
          <label key={key}>
            {label}
            <input
              type="number"
              min={min}
              max={max}
              required
              value={prefs[key]}
              onChange={(e) => setPrefs({...prefs, [key]: Number(e.target.value)})}
            />
          </label>
        ))}
      </div>
      <hr />
      <h3>本地语义搜索</h3>
      <p>
        从{' '}
        <a href="https://huggingface.co/BAAI/bge-small-zh-v1.5/tree/main" target="_blank" rel="noopener noreferrer">
          BGE 中文模型
        </a>{' '}
        下载 tokenizer.json 和 onnx/model.onnx，保留目录结构。选好目录后，在索引管理中建立向量。
      </p>
      <p className="index-root">{model || '使用默认模型目录'}</p>
      <button
        className="plain-button"
        type="button"
        onClick={async () => {
          try {
            const path = await Desktop.chooseModel()
            if (path) setModel(path)
          } catch (e) {
            setMessage(errorText(e))
          }
        }}
      >
        选择模型目录
      </button>
      {desk.root && (
        <>
          <hr />
          <h3>MCP 接入</h3>
          <label>
            Leaf 可执行文件
            <input value={cli} onChange={(e) => setCli(e.target.value)} />
          </label>
          <p>将复制的配置合并到客户端的 MCP 设置中。启用后，客户端将能读写当前库。</p>
          <div className="flex-row">
            {['Claude', 'Cursor', 'Codex'].map((c) => (
              <button type="button" key={c} className="plain-button" disabled={!cli} onClick={() => void copy(c)}>
                复制 {c} 配置
              </button>
            ))}
          </div>
        </>
      )}
      {message && <p role="status">{message}</p>}
    </Dialog>
  )
}

export function VaultPicker({
  choose,
  busy,
  error,
  close,
}: {
  choose: (open: () => Promise<string>) => void
  busy: boolean
  error: string
  close: () => void
}) {
  const [settings, setSettings] = useState<Settings>()
  const [name, setName] = useState('')
  const [template, setTemplate] = useState('blank')
  const [problem, setProblem] = useState('')
  useEffect(() => {
    Desktop.preferences()
      .then(setSettings)
      .catch((e) => setProblem(errorText(e)))
  }, [])
  return (
    <Modal title="知识库" close={close} className="vault-modal">
      <div className="modal-head">
        <h2>知识库</h2>
        <button className="icon-button" onClick={close} aria-label="关闭">
          <Icon name="close" />
        </button>
      </div>
      <fieldset disabled={busy}>
        <div className="flex-row">
          <button className="primary-button" onClick={() => choose(() => Desktop.chooseFolder())}>
            打开文件夹…
          </button>
          <button className="plain-button" onClick={() => choose(() => Desktop.tryAtlas())}>
            体验 Atlas 示例库
          </button>
        </div>
        {!!settings?.recent?.length && (
          <>
            <h3>最近打开</h3>
            {settings.recent.map((r) => (
              <button className="recent" key={r} onClick={() => choose(() => Desktop.openRecent(r))}>
                <strong>{r.split(/[\\/]/).at(-1)}</strong>
                <small>{r}</small>
              </button>
            ))}
          </>
        )}
        <hr />
        <h3>新建知识库</h3>
        <div className="flex-row">
          <input
            aria-label="知识库名称"
            placeholder="知识库名称"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <select aria-label="库模板" value={template} onChange={(e) => setTemplate(e.target.value)}>
            <option value="blank">空白</option>
            <option value="atlas">Atlas</option>
          </select>
          <button
            className="plain-button"
            disabled={!name.trim()}
            onClick={() => choose(() => Desktop.createVault(name.trim(), template))}
          >
            选择位置…
          </button>
        </div>
      </fieldset>
      {(error || problem) && (
        <p role="alert" className="inline-error">
          {error || problem}
        </p>
      )}
    </Modal>
  )
}
