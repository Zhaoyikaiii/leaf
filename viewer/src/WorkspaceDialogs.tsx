import {useEffect, useState, type ReactNode} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {readNote, useDesk, type Job} from './desk'
import {Desktop, Library, Agent, type Config, type PermissionPolicy, type ProviderInfo, type ProxyInfo, type Settings, type ReplaceResult} from './mygo'
import {POLICY_LABELS} from './AgentCard'
import {errorText} from './api'
import {markdownPath} from './vault'
import {Field} from './Properties'
import {defaultAIProperties, propertyRuleFor, templateFolder} from './queryBuilder'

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

export function WorkspaceDialogs({
  moved,
  onAgentConfigSaved,
}: {
  moved: (from: string, to: string) => void
  onAgentConfigSaved?: () => void
}) {
  const {job} = useDesk()
  if (!job) return null
  switch (job.action) {
    case 'settings':
      return <SettingsPanel onAgentConfigSaved={onAgentConfigSaved} />
    case 'replace':
      return <ReplacePanel find={job.path} />
    case 'save_ai':
      return job.aiSave ? <SaveAINoteDialog payload={job.aiSave} /> : null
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
  save_ai: '保存 AI 解释到知识库',
}
function FileDialog({job, moved}: {job: Job; moved: (from: string, to: string) => void}) {
  const desk = useDesk()
  const {info, schema, root} = desk
  const {path, action} = job
  const taskFolder = job.preset?.taskFolder
  const entities = schema.entities || []
  const initialRule = job.preset?.entity ? entities.findIndex((e) => e.entity === job.preset?.entity) : -1
  const [target, setTarget] = useState(job.destination ?? (action === 'archive' ? 'Archive/' + path : path))
  const [rule, setRule] = useState(initialRule)
  const source = job.missing ? undefined : job.placement?.from
  const [relation, setRelation] = useState(job.preset?.relation || 'links_to')
  const [custom, setCustom] = useState('')
  const [reverse, setReverse] = useState(!!job.preset?.reverse)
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
  const title = job.preset?.title || (source ? '关联新笔记' : titles[action])
  async function submit() {
    const dest = (taskFolder || '') + target.trim()
    if (taskFolder && /[/\\]/.test(target)) throw Error('任务名称不能包含路径分隔符')
    if (action !== 'trash' && (!dest || dest.endsWith('/'))) throw Error('请输入名称')
    if (action === 'create') {
      const properties: Record<string, string> = {}
      for (const k of keys) {
        const type = propertyRuleFor(schema, k, entity?.entity || 'note', dest)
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
      {action === 'create' && !taskFolder && entities.length > 0 && (
        <label>
          实体类型
          <select
            value={rule}
            onChange={(e) => {
              const next = Number(e.target.value)
              const folder = templateFolder(entities[next]?.match.path)
              if (folder && !job.missing && !target.startsWith(folder)) setTarget(folder + target.split('/').pop())
              setRule(next)
              setValues({})
            }}
          >
            <option value={-1}>普通笔记</option>
            {entities.map((e, i) => (
              <option key={i} value={i}>
                {e.entity}
                {e.description ? ' · ' + e.description : e.match.path ? ' · ' + e.match.path : ''}
              </option>
            ))}
          </select>
        </label>
      )}
      {needsHash || action === 'folder' ? <p className="index-root">{path}</p> : null}
      {action !== 'trash' && (
        <label>
          {taskFolder ? '任务名称' : action === 'create' ? '标题或库内路径' : '库内路径'}
          <input
            readOnly={job.missing}
            autoFocus
            required
            value={target}
            placeholder={taskFolder ? '输入任务名称' : '文件夹/名称'}
            onChange={(e) => setTarget(e.target.value)}
          />
        </label>
      )}
      {taskFolder && (
        <p className="index-root">所属项目 · {source}<br />保存到 · {taskFolder}</p>
      )}
      {source && !taskFolder && (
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
      {!taskFolder && entity?.description && <p>{entity.description}</p>}
      {entity?.protected_blocks && <p>自动插入受保护区块 · {Object.keys(entity.protected_blocks).join('、')}</p>}
      {keys.map((k) => (
        <div key={rule + ':' + k} className="required-field">
          {taskFolder && k === 'status' ? '任务状态' : k} *
          <Field
            name={k}
            entity={entity?.entity}
            notePath={(taskFolder || '') + target}
            required
            value={values[k] ?? propertyRuleFor(schema, k, entity?.entity, (taskFolder || '') + target)?.default}
            change={(v) => setValues({...values, [k]: v})}
          />
        </div>
      ))}
      {error && <p className="inline-error">{error}</p>}
    </Dialog>
  )
}

function todayISO() {
  const now = new Date()
  return [
    now.getFullYear(),
    String(now.getMonth() + 1).padStart(2, '0'),
    String(now.getDate()).padStart(2, '0'),
  ].join('-')
}

function defaultAINotePath(sourcePath?: string) {
  if (sourcePath) {
    const clean = sourcePath.replace(/\.md$/i, '')
    return clean + ' - AI解释.md'
  }
  return `AI 解释 ${todayISO()}.md`
}

function SaveAINoteDialog({payload}: {payload: NonNullable<Job['aiSave']>}) {
  const desk = useDesk()
  const {info, schema, nodes} = desk
  const [target, setTarget] = useState(() => defaultAINotePath(payload.sourcePath))
  const [rule, setRule] = useState(-1)
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [editedProps, setMetaProps] = useState<{key: string; value: string}[]>()
  const [linkEnabled, setLinkEnabled] = useState(!!payload.sourcePath)
  const [source, setSource] = useState(payload.sourcePath || '')
  const declared = new Map((schema.relations ?? []).map((r) => [r.name, r]))
  const relations = [...new Set([...declared.keys(), ...(info.relations || [])])].filter((r) => r && r !== 'links_to')
  const [relation, setRelation] = useState(() => {
    for (const preferred of ['related_to', 'explains', 'ai_explains']) {
      const r = declared.get(preferred)
      if (r && !r.from && !r.to) return preferred
    }
    return 'links_to'
  })
  const [custom, setCustom] = useState('ai_explains')
  const [reverse, setReverse] = useState(true)
  const [body, setBody] = useState(() => {
    const attribution = payload.provider ? `> 由 Leaf AI（${payload.provider}）生成\n\n` : ''
    return attribution + payload.body.trim()
  })

  const relName = (relation || custom).trim().toLowerCase()
  const entities = schema.entities || []
  const entity = entities[rule]
  const defaults = defaultAIProperties(schema, entity?.entity || 'note', target, todayISO(), payload.provider)
  const keys =
    entity?.required_keys?.filter(
      (k) =>
        !(linkEnabled && source && reverse && relName !== 'links_to' && k.toLowerCase() === relName) &&
        k !== entity.match.frontmatter?.key &&
        !(k === 'tags' && entity.match.tag_prefix)
    ) || []
  const metaProps = editedProps ?? defaults.filter(({key}) => !keys.includes(key) && key !== entity?.match.frontmatter?.key)
  function requiredValue(key: string) {
    const rule = propertyRuleFor(schema, key, entity?.entity || 'note', target)
    return values[key] ?? rule?.default ?? defaults.find((p) => p.key === key)?.value ?? (rule?.type === 'boolean' ? false : '')
  }
  const linkPath = reverse ? source : !target.trim() || target.endsWith('/') ? 'AI解释.md' : markdownPath(target.trim())
  const wiki = '[[/' + linkPath + ']]'

  async function submit() {
    const dest = target.trim()
    if (!dest || dest.endsWith('/')) throw Error('请输入有效的笔记路径')
    const properties: Record<string, string> = {}
    for (const item of metaProps) {
      const k = item.key.trim()
      const v = item.value.trim()
      if (!k || !v) continue
      if (linkEnabled && source.trim() && reverse && relName !== 'links_to' && k.toLowerCase() === relName) continue
      if (entity?.match.frontmatter?.key && k === entity.match.frontmatter.key) continue
      properties[k] = v
    }
    for (const k of keys) {
      const value = requiredValue(k)
      if (String(value) === '') throw Error('请填写 ' + k)
      properties[k] = String(value)
    }
    const src = linkEnabled ? source.trim() : ''
    if (linkEnabled && !src) throw Error('请选择关联目标笔记')
    if (src && !/^[\p{L}\p{N}_][\p{L}\p{N}_-]*$/u.test(relName)) throw Error('关系名可用文字、数字、下划线和连字符')
    const createdPath = await desk.create(
      {
        path: markdownPath(dest),
        entity: entity?.entity,
        properties,
        body,
        ...(src && {source: src, relation: relName, reverse}),
      },
      src ? {from: src, reverse} : {}
    )
    payload.onSaved?.(createdPath)
    desk.dismiss()
  }

  return (
    <Dialog title="保存 AI 解释到知识库" label="创建并打开" wide submit={submit}>
      <label>
        笔记路径
        <input
          autoFocus
          required
          value={target}
          placeholder="文件夹/名称.md"
          onChange={(e) => setTarget(e.target.value)}
        />
      </label>
      {entities.length > 0 && (
        <label>
          实体类型
          <select
            value={rule}
            onChange={(e) => {
              const next = Number(e.target.value)
              const folder = templateFolder(entities[next]?.match.path)
              if (folder && !target.startsWith(folder)) setTarget(folder + target.split('/').pop())
              setRule(next)
              setValues({})
            }}
          >
            <option value={-1}>普通笔记</option>
            {entities.map((e, i) => (
              <option key={i} value={i}>
                {e.entity}
                {e.description ? ' · ' + e.description : e.match.path ? ' · ' + e.match.path : ''}
              </option>
            ))}
          </select>
        </label>
      )}
      <label className="ai-save-check">
        <input type="checkbox" checked={linkEnabled} onChange={(e) => setLinkEnabled(e.target.checked)} />
        <span>与知识库笔记建立关联（写入图谱关系）</span>
      </label>
      {linkEnabled && (
        <>
          <label>
            关联目标笔记
            <input
              list="leaf-ai-save-notes"
              required
              value={source}
              placeholder="选择或输入库内笔记路径"
              onChange={(e) => setSource(e.target.value)}
            />
            <datalist id="leaf-ai-save-notes">
              {nodes.map((n) => (
                <option key={n.path} value={n.path}>
                  {n.title}
                </option>
              ))}
            </datalist>
          </label>
          <div className="settings-grid">
            <label>
              关联关系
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
                <option value="">自定义关系（如 ai_explains）</option>
              </select>
            </label>
            <label>
              关联方向
              <select value={reverse ? 'reverse' : 'forward'} onChange={(e) => setReverse(e.target.value === 'reverse')}>
                <option value="reverse">AI 笔记 → 源笔记（不改动原笔记）</option>
                <option value="forward">源笔记 → AI 笔记（在原笔记末尾追加）</option>
              </select>
            </label>
          </div>
          {!relation && (
            <label>
              自定义关系名
              <input
                required
                value={custom}
                placeholder="例如 ai_explains"
                onChange={(e) => setCustom(e.target.value)}
              />
            </label>
          )}
          {relName && source.trim() && (
            <p className="link-preview">
              {reverse ? 'AI 笔记' : '源笔记'}
              {relName === 'links_to' ? '正文末尾' : reverse ? '属性' : '行内关系'}
              <code>
                {relName === 'links_to' ? wiki : reverse ? relName + ': ' + JSON.stringify(wiki) : relName + ':: ' + wiki}
              </code>
            </p>
          )}
        </>
      )}
      {keys.map((k) => (
        <div key={rule + ':' + k} className="required-field">
          {k} *
          <Field
            name={k}
            entity={entity?.entity}
            notePath={target}
            required
            value={requiredValue(k)}
            change={(v) => setValues({...values, [k]: v})}
          />
        </div>
      ))}
      <div className="ai-save-props">
        <div className="ai-save-props-head">
          <span>笔记属性（Frontmatter）</span>
          <button
            type="button"
            className="text-button"
            onClick={() => setMetaProps([...metaProps, {key: '', value: ''}])}
          >
            ＋ 添加属性
          </button>
        </div>
        {metaProps.map((item, idx) => (
          <div className="ai-save-prop-row" key={idx}>
            <input
              aria-label="属性名"
              placeholder="属性名"
              value={item.key}
              onChange={(e) =>
                setMetaProps(metaProps.map((p, i) => (i === idx ? {...p, key: e.target.value} : p)))
              }
            />
            <input
              aria-label="属性值"
              placeholder="属性值"
              value={item.value}
              onChange={(e) =>
                setMetaProps(metaProps.map((p, i) => (i === idx ? {...p, value: e.target.value} : p)))
              }
            />
            <button
              type="button"
              className="icon-button"
              aria-label="删除属性"
              title="删除属性"
              onClick={() => setMetaProps(metaProps.filter((_, i) => i !== idx))}
            >
              <Icon name="close" />
            </button>
          </div>
        ))}
      </div>
      <label>
        笔记正文（可微调后再写入）
        <textarea
          className="ai-save-body"
          rows={9}
          value={body}
          onChange={(e) => setBody(e.target.value)}
        />
      </label>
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

function SettingsPanel({onAgentConfigSaved}: {onAgentConfigSaved?: () => void}) {
  const desk = useDesk()
  const [prefs, setPrefs] = useState(desk.prefs)
  const [model, setModel] = useState('')
  const [message, setMessage] = useState('')
  const [cli, setCli] = useState('')
  const [acpConfig, setAcpConfig] = useState<Config | null>(null)
  const [acpError, setAcpError] = useState('')
  const [providers, setProviders] = useState<ProviderInfo[]>([])
  const [proxyInfo, setProxyInfo] = useState<ProxyInfo | null>(null)
  const [customCmd, setCustomCmd] = useState<Record<string, {command: string; args: string}>>({
    gemini: {command: '', args: ''},
    codex: {command: '', args: ''},
  })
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
  useEffect(() => {
    Promise.all([Agent.config(), Agent.providers(), Agent.proxy()])
      .then(([cfg, list, px]) => {
        setAcpConfig({
          default_provider: cfg?.default_provider || 'gemini',
          default_policy: cfg?.default_policy || 'mcp',
          proxy: cfg?.proxy || '',
          providers: cfg?.providers,
        })
        setProviders(list || [])
        setProxyInfo(px || null)
        setCustomCmd({
          gemini: {
            command: cfg?.providers?.gemini?.command || '',
            args: (cfg?.providers?.gemini?.args || []).join(' '),
          },
          codex: {
            command: cfg?.providers?.codex?.command || '',
            args: (cfg?.providers?.codex?.args || []).join(' '),
          },
        })
      })
      .catch((e) => setAcpError(errorText(e)))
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
      label="保存设置"
      wide
      submit={async () => {
        if (prefs.folder.split('/').some((p) => !p || p === '.' || p === '..') || /[\[\]|#\\]/.test(prefs.folder))
          throw Error('请使用有效的库内附件目录')
        if (acpConfig) {
          const nextProviders: NonNullable<Config['providers']> = {}
          for (const id of ['gemini', 'codex']) {
            const entry = customCmd[id]
            const cmd = entry?.command.trim() || ''
            const args = (entry?.args || '')
              .trim()
              .split(/\s+/)
              .filter(Boolean)
            if (cmd || args.length) nextProviders[id] = {command: cmd, args}
          }
          await Agent.saveConfig({
            default_provider: acpConfig.default_provider || 'gemini',
            default_policy: acpConfig.default_policy || 'mcp',
            proxy: acpConfig.proxy?.trim() || '',
            providers: nextProviders,
          })
          onAgentConfigSaved?.()
        }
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
      <hr />
      <h3>AI 助手（ACP + Leaf MCP）</h3>
      {!acpConfig ? (
        <p role="status">{acpError ? '读取 AI 设置失败，保存时将保留原配置 · ' + acpError : '正在读取 AI 设置…'}</p>
      ) : (
        <>
          <p>
            通过 Agent Client Protocol 直接在无限画布内接入 Gemini CLI 与 Codex，启动会话时自动注入当前知识库的{' '}
            <code>leaf mcp</code>。卡片的权限策略只处理 Agent 发来的确认请求，无法限制 Agent 自行执行的操作。
          </p>
          <div className="settings-grid">
            <label>
              默认 Agent
              <select
                value={acpConfig.default_provider || 'gemini'}
                onChange={(e) => setAcpConfig({...acpConfig, default_provider: e.target.value})}
              >
                <option value="gemini">Gemini CLI</option>
                <option value="codex">Codex (codex-acp)</option>
              </select>
            </label>
            <label>
              新卡片默认权限策略
              <select
                value={acpConfig.default_policy || 'mcp'}
                onChange={(e) => setAcpConfig({...acpConfig, default_policy: e.target.value as PermissionPolicy})}
              >
                {(Object.entries(POLICY_LABELS) as [PermissionPolicy, {label: string}][]).map(([key, meta]) => (
                  <option key={key} value={key}>
                    {meta.label}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <label>
            网络代理（留空自动识别 macOS 系统代理 / 环境变量{proxyInfo ? ' · 当前：' + proxyInfo.summary : ''}）
            <input
              placeholder="例如 http://127.0.0.1:7897（留空自动识别）"
              value={acpConfig.proxy || ''}
              onChange={(e) => setAcpConfig({...acpConfig, proxy: e.target.value})}
            />
          </label>
          {(['gemini', 'codex'] as const).map((id) => {
            const info = providers.find((p) => p.id === id)
            const entry = customCmd[id] || {command: '', args: ''}
            return (
              <div className="acp-provider-card" key={id}>
                <div className="acp-provider-head">
                  <strong>{id === 'gemini' ? 'Gemini CLI' : 'Codex (codex-acp)'}</strong>
                  <small>{info ? info.detail : '检测中…'}</small>
                </div>
                <div className="acp-provider-grid">
                  <label>
                    自定义命令（留空自动检测）
                    <input
                      placeholder={id === 'gemini' ? 'gemini' : 'codex-acp'}
                      value={entry.command}
                      onChange={(e) => setCustomCmd({...customCmd, [id]: {...entry, command: e.target.value}})}
                    />
                  </label>
                  <label>
                    启动参数（空格分隔）
                    <input
                      placeholder={id === 'gemini' ? '--acp' : '(留空)'}
                      value={entry.args}
                      onChange={(e) => setCustomCmd({...customCmd, [id]: {...entry, args: e.target.value}})}
                    />
                  </label>
                </div>
              </div>
            )
          })}
        </>
      )}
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

const vaultPresets = [
  {
    id: 'workspace',
    name: '项目与任务工作区（推荐）',
    desc: '在项目卡片上创建任务，按状态查看进度。也可以直接写普通笔记。',
  },
  {
    id: 'research',
    name: '科研与实验记录',
    desc: '主题 / 项目 / 实验记录 + 优先级与置信度数值筛选 + 实验视图',
  },
  {
    id: 'atlas',
    name: 'Atlas 架构阅读示例',
    desc: '16 篇互相链接的缓存架构笔记，适合体验无限画布沿链阅读',
  },
  {
    id: 'blank',
    name: '极简空白库',
    desc: '创建空文件夹，直接写 Markdown，随时添加自己的规则。',
  },
] as const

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
  const [template, setTemplate] = useState('workspace')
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
        <div className="preset-grid" role="group" aria-label="选择知识库套件">
          {vaultPresets.map((p) => (
            <button
              type="button"
              key={p.id}
              className="preset-card"
              aria-pressed={template === p.id}
              onClick={() => setTemplate(p.id)}
            >
              <strong>{p.name}</strong>
              <small>{p.desc}</small>
            </button>
          ))}
        </div>
        <div className="flex-row">
          <input
            aria-label="知识库名称"
            placeholder="输入新知识库名称"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <button
            className="primary-button"
            disabled={!name.trim()}
            onClick={() => choose(() => Desktop.createVault(name.trim(), template))}
          >
            选择位置并创建…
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
