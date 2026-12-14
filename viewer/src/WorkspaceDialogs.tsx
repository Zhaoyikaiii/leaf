import {useEffect, useState, type ReactNode} from 'react'
import {Modal} from './Search'
import {Icon} from './Icon'
import {readNote, sanitizePrefs, useDesk, type Job} from './desk'
import {Desktop, Library, type Config, type PermissionPolicy, type ProxyInfo, type ReplaceResult, type Settings} from './mygo'
import {POLICY_LABELS} from './AgentCard'
import {agentApi, copyText, errorText, native, type AgentProvider, type HerdrInfo, type Status} from './api'
import {format, type GlobalData} from './globalTypes'
import {markdownPath} from './vault'
import {Field} from './Properties'
import {defaultAIProperties, propertyRuleFor, templateFolder} from './queryBuilder'

function Dialog({title, children, submit, label, wide = false, disabled = false}: {
  title: string; children: ReactNode; submit: () => Promise<void> | void; label: string; wide?: boolean; disabled?: boolean
}) {
  const {dismiss} = useDesk(), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const close = () => { if (!busy) dismiss() }
  return (
    <Modal title={title} close={close} className={'vault-modal' + (wide ? ' wide' : '')}>
      <form onSubmit={async (e) => {
        e.preventDefault()
        if (busy || disabled) return
        setBusy(true); setError('')
        try { await submit() } catch (err) { setError(errorText(err)) } finally { setBusy(false) }
      }}>
        <div className="modal-head"><h2>{title}</h2><button type="button" className="icon-button" aria-label="关闭" onClick={close}><Icon name="close" /></button></div>
        <fieldset disabled={busy}>{children}</fieldset>
        {error && <p className="inline-error" role="alert">{error}</p>}
        <div className="modal-actions">
          <button type="button" className="plain-button" disabled={busy} onClick={close}>取消</button>
          <button className="primary-button" disabled={busy || disabled}>{busy ? '处理中…' : label}</button>
        </div>
      </form>
    </Modal>
  )
}

export type SettingsTab = 'writing' | 'machines' | 'agent' | 'mcp'

const SETTINGS_TABS: {id: SettingsTab; label: string; icon: string}[] = [
  {id: 'writing', label: '写作与搜索', icon: 'edit'},
  {id: 'machines', label: '机器与终端', icon: 'terminal'},
  {id: 'agent', label: 'Agent 与代理', icon: 'sparkles'},
  {id: 'mcp', label: 'MCP 接入', icon: 'link'},
]

function isSettingsTab(v: string | undefined): v is SettingsTab {
  return v === 'writing' || v === 'machines' || v === 'agent' || v === 'mcp'
}

export function WorkspaceDialogs({moved, onAgentConfigSaved}: {moved: (from: string, to: string) => void; onAgentConfigSaved?: () => void}) {
  const {job} = useDesk()
  return !job ? null : job.action === 'settings' ? <SettingsPanel initialTab={isSettingsTab(job.path) ? job.path : 'writing'} onAgentConfigSaved={onAgentConfigSaved} />
    : job.action === 'replace' ? <ReplacePanel find={job.path} /> : <FileDialog job={job} moved={moved} />
}

const titles = {create: '新建笔记', mkdir: '新建文件夹', move: '重命名或移动笔记', folder: '重命名或移动文件夹', archive: '归档笔记', trash: '移入回收站', replace: '', settings: '', save_ai: '保存 AI 解释到知识库'}
const todayISO = () => { const d = new Date(); return [d.getFullYear(), String(d.getMonth() + 1).padStart(2, '0'), String(d.getDate()).padStart(2, '0')].join('-') }

function FileDialog({job, moved}: {job: Job; moved: (from: string, to: string) => void}) {
  const desk = useDesk(), {info, schema, root, nodes} = desk, {path, action, aiSave: ai} = job
  const isCreate = action === 'create' || action === 'save_ai', taskFolder = job.preset?.taskFolder
  const entities = schema.entities || [], declared = new Map((schema.relations ?? []).map((r) => [r.name, r]))
  const relations = [...new Set([...declared.keys(), ...(info.relations || [])])].filter((r) => r && r !== 'links_to')

  const [target, setTarget] = useState(() => ai ? (ai.sourcePath ? ai.sourcePath.replace(/\.md$/i, '') + ' - AI解释.md' : `AI 解释 ${todayISO()}.md`) : job.destination ?? (action === 'archive' ? 'Archive/' + path : path))
  const [rule, setRule] = useState(() => (job.preset?.entity ? entities.findIndex((e) => e.entity === job.preset?.entity) : -1))
  const [linkEnabled, setLinkEnabled] = useState(() => (ai ? !!ai.sourcePath : !!(job.placement?.from && !job.missing)))
  const [sourceNote, setSourceNote] = useState(() => (ai ? ai.sourcePath || '' : job.missing ? '' : job.placement?.from || ''))
  const [relation, setRelation] = useState(() => {
    if (ai) for (const p of ['related_to', 'explains', 'ai_explains']) { const r = declared.get(p); if (r && !r.from && !r.to) return p }
    return ai ? 'links_to' : job.preset?.relation || 'links_to'
  })
  const [custom, setCustom] = useState(ai ? 'ai_explains' : ''), [reverse, setReverse] = useState(ai ? true : !!job.preset?.reverse)
  const [values, setValues] = useState<Record<string, unknown>>({}), [editedProps, setMetaProps] = useState<{key: string; value: string}[]>()
  const [body, setBody] = useState(() => (ai ? (ai.provider ? `> 由 Leaf AI（${ai.provider}）生成\n\n` : '') + ai.body.trim() : ''))
  const [hash, setHash] = useState(''), [error, setError] = useState(''), needsHash = ['move', 'archive', 'trash'].includes(action)

  useEffect(() => {
    if (!needsHash) return
    const ctl = new AbortController()
    readNote(path, ctl.signal).then((n) => { if (!ctl.signal.aborted) setHash(n.content_hash) }).catch((e) => { if (!ctl.signal.aborted) setError(errorText(e)) })
    return () => ctl.abort()
  }, [path, needsHash])

  const entity = entities[rule], source = linkEnabled ? sourceNote.trim() : '', name = (relation || custom).trim().toLowerCase()
  const aiDefaults = ai ? defaultAIProperties(schema, entity?.entity || 'note', target, todayISO(), ai.provider) : []
  const keys = entity?.required_keys?.filter((k) => !(source && reverse && name !== 'links_to' && k.toLowerCase() === name) && k !== entity.match.frontmatter?.key && !(k === 'tags' && entity.match.tag_prefix)) || []
  const metaProps = ai ? (editedProps ?? aiDefaults.filter(({key}) => !keys.includes(key) && key !== entity?.match.frontmatter?.key)) : []
  const fullTarget = (taskFolder || '') + target
  const requiredVal = (k: string) => values[k] ?? propertyRuleFor(schema, k, entity?.entity || 'note', fullTarget)?.default ?? aiDefaults.find((p) => p.key === k)?.value ?? (propertyRuleFor(schema, k, entity?.entity || 'note', fullTarget)?.type === 'boolean' ? false : '')
  const wiki = '[[/' + (reverse ? source : !target.trim() || target.endsWith('/') ? '新笔记.md' : markdownPath(target.trim())) + ']]'
  const title = job.preset?.title || (!ai && source ? '关联新笔记' : titles[action])

  async function submit() {
    const dest = (taskFolder || '') + target.trim()
    if (taskFolder && /[/\\]/.test(target)) throw Error('任务名称不能包含路径分隔符')
    if (action !== 'trash' && (!dest || dest.endsWith('/'))) throw Error('请输入有效的路径或名称')
    if (isCreate) {
      const properties: Record<string, string> = {}
      for (const item of metaProps) {
        const k = item.key.trim(), v = item.value.trim()
        if (k && v && !(source && reverse && name !== 'links_to' && k.toLowerCase() === name) && !(entity?.match.frontmatter?.key && k === entity.match.frontmatter.key)) properties[k] = v
      }
      for (const k of keys) { const v = requiredVal(k); if (String(v) === '') throw Error('请填写 ' + k); properties[k] = String(v) }
      if (ai && linkEnabled && !source) throw Error('请选择关联目标笔记')
      if (source && !/^[\p{L}\p{N}_][\p{L}\p{N}_-]*$/u.test(name)) throw Error('关系名可用文字、数字、下划线和连字符')
      const createdPath = await desk.create(
        {path: markdownPath(dest), entity: entity?.entity, properties, ...(ai ? {body} : {}), ...(source && {source, relation: name, reverse})},
        ai ? (source ? {from: source, reverse} : {}) : {...job.placement, reverse}
      )
      ai?.onSaved?.(createdPath)
    } else if (action === 'mkdir') await Library.createFolder(root, dest)
    else {
      const req = {path, expected_hash: hash, destination: markdownPath(dest)}
      let next = ''
      if (action === 'folder') next = (await Library.renameFolder(root, path, dest)).path
      if (action === 'move') next = (await Library.moveNote(root, req)).path
      if (action === 'archive') next = (await Library.archiveNote(root, req)).path
      if (action === 'trash') await Library.trashNote(root, path, hash)
      moved(path, next)
    }
    desk.dismiss(); if (!isCreate) desk.refresh()
  }

  return (
    <Dialog title={title} wide={!!ai} disabled={needsHash && !hash} submit={submit}
      label={action === 'trash' ? title : isCreate ? '创建并打开' : action === 'mkdir' ? '创建' : action === 'archive' ? '归档' : '确认移动'}>
      {isCreate && !taskFolder && entities.length > 0 && (
        <label>实体类型
          <select value={rule} onChange={(e) => {
            const next = Number(e.target.value), folder = templateFolder(entities[next]?.match.path)
            if (folder && !job.missing && !target.startsWith(folder)) setTarget(folder + target.split('/').pop())
            setRule(next); setValues({})
          }}>
            <option value={-1}>普通笔记</option>
            {entities.map((e, i) => <option key={i} value={i}>{e.entity}{e.description ? ' · ' + e.description : e.match.path ? ' · ' + e.match.path : ''}</option>)}
          </select>
        </label>
      )}
      {(needsHash || action === 'folder') && <p className="index-root">{path}</p>}
      {action !== 'trash' && (
        <label>{taskFolder ? '任务名称' : ai ? '笔记路径' : action === 'create' ? '标题或库内路径' : '库内路径'}
          <input readOnly={job.missing} autoFocus required value={target} placeholder={taskFolder ? '输入任务名称' : '文件夹/名称'} onChange={(e) => setTarget(e.target.value)} />
        </label>
      )}
      {taskFolder && <p className="index-root">所属项目 · {source}<br />保存到 · {taskFolder}</p>}
      {ai && <label className="ai-save-check"><input type="checkbox" checked={linkEnabled} onChange={(e) => setLinkEnabled(e.target.checked)} /><span>与知识库笔记建立关联（写入图谱关系）</span></label>}
      {isCreate && linkEnabled && !taskFolder && (
        <>
          {ai ? (
            <label>关联目标笔记
              <input list="leaf-ai-save-notes" required value={sourceNote} placeholder="选择或输入库内笔记路径" onChange={(e) => setSourceNote(e.target.value)} />
              <datalist id="leaf-ai-save-notes">{nodes.map((n) => <option key={n.path} value={n.path}>{n.title}</option>)}</datalist>
            </label>
          ) : <p className="index-root">源笔记 · {source}</p>}
          <div className={ai ? 'settings-grid two' : undefined}>
            <label>关联方式
              <select value={relation} onChange={(e) => {
                const next = e.target.value; setRelation(next)
                if (declared.get(next)?.is_hierarchy || (next && next === schema.supersession_relation)) setReverse(true)
              }}>
                <option value="links_to">正文双链 · links_to</option>
                {relations.map((r) => <option key={r} value={r}>{r}{declared.get(r)?.description ? ' · ' + declared.get(r)!.description : ''}</option>)}
                <option value="">自定义关系</option>
              </select>
            </label>
            <label>方向
              <select value={reverse ? 'reverse' : 'forward'} onChange={(e) => setReverse(e.target.value === 'reverse')}>
                <option value="forward">{ai ? '源笔记 → AI 笔记' : '源笔记 → 新笔记'}</option>
                <option value="reverse">{ai ? 'AI 笔记 → 源笔记（不改原笔记）' : '新笔记 → 源笔记'}</option>
              </select>
            </label>
          </div>
          {!relation && <label>关系名称<input required value={custom} placeholder={ai ? '例如 ai_explains' : '例如 depends_on'} onChange={(e) => setCustom(e.target.value)} /></label>}
          {name && source && (
            <p className="link-preview">
              {reverse ? (ai ? 'AI 笔记' : '新笔记') : '源笔记'}{name === 'links_to' ? '正文末尾' : reverse ? '属性' : '行内关系'}
              <code>{name === 'links_to' ? wiki : reverse ? name + ': ' + JSON.stringify(wiki) : name + ':: ' + wiki}</code>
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
          <Field name={k} entity={entity?.entity} notePath={fullTarget} required value={requiredVal(k)} change={(v) => setValues({...values, [k]: v})} />
        </div>
      ))}
      {ai && (
        <>
          <div className="ai-save-props">
            <div className="ai-save-props-head"><span>笔记属性（Frontmatter）</span><button type="button" className="text-button" onClick={() => setMetaProps([...metaProps, {key: '', value: ''}])}>＋ 添加属性</button></div>
            {metaProps.map((item, idx) => (
              <div className="ai-save-prop-row" key={idx}>
                <input aria-label="属性名" placeholder="属性名" value={item.key} onChange={(e) => setMetaProps(metaProps.map((p, i) => (i === idx ? {...p, key: e.target.value} : p)))} />
                <input aria-label="属性值" placeholder="属性值" value={item.value} onChange={(e) => setMetaProps(metaProps.map((p, i) => (i === idx ? {...p, value: e.target.value} : p)))} />
                <button type="button" className="icon-button" aria-label="删除属性" onClick={() => setMetaProps(metaProps.filter((_, i) => i !== idx))}><Icon name="close" /></button>
              </div>
            ))}
          </div>
          <label>笔记正文（可微调后再写入）<textarea className="ai-save-body" rows={8} value={body} onChange={(e) => setBody(e.target.value)} /></label>
        </>
      )}
      {error && <p className="inline-error">{error}</p>}
    </Dialog>
  )
}

function ReplacePanel({find}: {find: string}) {
  const {root, refresh, dismiss, setIssue} = useDesk()
  const [term, setTerm] = useState(find), [replacement, setReplacement] = useState(''), [preview, setPreview] = useState<ReplaceResult>()
  return (
    <Dialog wide title="全库查找替换" disabled={!term || term === replacement || preview?.matches.length === 0}
      label={preview ? '替换 ' + preview.matches.length + ' 篇笔记' : '预览匹配'}
      submit={async () => {
        const res = await Library.replace(root, term, replacement, preview?.token || '').catch((e) => { setPreview(undefined); throw e })
        if (!preview) return setPreview(res)
        refresh(); dismiss(); setIssue('已替换 ' + res.matches.length + ' 篇笔记')
      }}>
      <label>查找<input autoFocus required value={term} onChange={(e) => { setTerm(e.target.value); setPreview(undefined) }} /></label>
      <label>替换为<input value={replacement} onChange={(e) => { setReplacement(e.target.value); setPreview(undefined) }} /></label>
      <p>区分大小写，按字面匹配所有 Markdown 原文，包括属性和代码。替换后无法用编辑器撤销。</p>
      {preview && <div className="matches">{preview.matches.length ? preview.matches.map((m) => <div key={m.path}><strong>{m.path} · {m.count} 处</strong><p>{m.snippet}</p></div>) : '没有匹配'}</div>}
    </Dialog>
  )
}

function SettingsPanel({initialTab = 'writing', onAgentConfigSaved}: {initialTab?: SettingsTab; onAgentConfigSaved?: () => void}) {
  const desk = useDesk(), [tab, setTab] = useState<SettingsTab>(initialTab)
  const [prefs, setPrefs] = useState(desk.prefs), [model, setModel] = useState(''), [message, setMessage] = useState(''), [cli, setCli] = useState('leaf')
  const [acpConfig, setAcpConfig] = useState<Config | null>(null), [acpError, setAcpError] = useState('')
  const [providers, setProviders] = useState<AgentProvider[]>([]), [proxyInfo, setProxyInfo] = useState<ProxyInfo | null>(null), [herdrInfo, setHerdrInfo] = useState<HerdrInfo | null>(null)
  const [customCmd, setCustomCmd] = useState<Record<string, {command: string; args: string}>>({gemini: {command: '', args: ''}, codex: {command: '', args: ''}})
  const [mTarget, setMTarget] = useState(''), [mName, setMName] = useState(''), [mVia, setMVia] = useState(''), [mBusy, setMBusy] = useState(false)
  const [busy, setBusy] = useState(false), [error, setError] = useState('')

  useEffect(() => { setTab(initialTab) }, [initialTab])

  const refreshHerdrSettings = async () => {
    const hd = await agentApi.herdr(desk.root || '').catch(() => null)
    setHerdrInfo(hd)
    onAgentConfigSaved?.()
  }

  useEffect(() => {
    if (!native) return
    Desktop.mcpCommand().then((v) => setCli(v || 'leaf')).catch((e) => setMessage(errorText(e)))
    Desktop.preferences().then((p) => setModel(p.model || '')).catch((e) => setMessage(errorText(e)))
  }, [])
  useEffect(() => {
    Promise.all([agentApi.config(), agentApi.providers(), agentApi.proxy(), agentApi.herdr(desk.root || '').catch(() => null)])
      .then(([cfg, list, px, hd]) => {
        setAcpConfig({default_provider: cfg?.default_provider || 'gemini', default_policy: cfg?.default_policy || 'mcp', proxy: cfg?.proxy || '', providers: cfg?.providers})
        setProviders(list || []); setProxyInfo(px || null); setHerdrInfo(hd)
        setCustomCmd({gemini: {command: cfg?.providers?.gemini?.command || '', args: (cfg?.providers?.gemini?.args || []).join(' ')}, codex: {command: cfg?.providers?.codex?.command || '', args: (cfg?.providers?.codex?.args || []).join(' ')}})
      }).catch((e) => setAcpError(errorText(e)))
  }, [desk.root])

  const copyMcp = async (client: string) => {
    const args = ['mcp', '-root', desk.root, ...(model ? ['-model', model] : [])]
    const payload = client === 'Codex' ? `[mcp_servers.leaf]\ncommand = ${JSON.stringify(cli)}\nargs = ${JSON.stringify(args)}` : JSON.stringify({mcpServers: {leaf: {command: cli, args}}}, null, 2)
    try { await copyText(payload); setMessage('已复制 ' + client + ' 配置') } catch (e) { setMessage(errorText(e)) }
  }

  const close = () => { if (!busy) desk.dismiss() }
  const submit = async () => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const folder = prefs.folder.trim()
      if (!folder || folder.split('/').some((p) => !p || p === '.' || p === '..') || /[\[\]|#\\]/.test(folder)) {
        setTab('writing')
        throw Error('请使用有效的库内附件目录')
      }
      if (acpConfig) {
        const nextProviders: NonNullable<Config['providers']> = {}
        for (const id of ['gemini', 'codex']) {
          const entry = customCmd[id], cmd = entry?.command.trim() || '', args = (entry?.args || '').trim().split(/\s+/).filter(Boolean)
          if (cmd || args.length) nextProviders[id] = {command: cmd, args}
        }
        await agentApi.saveConfig({default_provider: acpConfig.default_provider || 'gemini', default_policy: acpConfig.default_policy || 'mcp', proxy: acpConfig.proxy?.trim() || '', providers: nextProviders})
        onAgentConfigSaved?.()
      }
      desk.savePrefs(sanitizePrefs({...prefs, folder}))
      desk.dismiss()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title="设置" close={close} className="vault-modal wide settings-modal">
      <form className="settings-form" onSubmit={(e) => { e.preventDefault(); void submit() }}>
        <div className="modal-head">
          <h2>设置</h2>
          <button type="button" className="icon-button" aria-label="关闭" onClick={close}><Icon name="close" /></button>
        </div>
        <div className="settings-tabs" role="tablist" aria-label="设置分组">
          {SETTINGS_TABS.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={tab === item.id}
              className="settings-tab"
              onClick={() => { setTab(item.id); setMessage('') }}
            >
              <Icon name={item.icon} />
              <span>{item.label}</span>
              {item.id === 'machines' && herdrInfo?.machines?.length ? <small>{herdrInfo.machines.length}</small> : null}
            </button>
          ))}
        </div>
        <fieldset className="settings-body" disabled={busy}>
          {tab === 'writing' && (
            <div className="settings-pane" role="tabpanel" aria-label="写作与搜索">
              <section className="settings-section">
                <h3>写作与阅读</h3>
                <label>附件目录<input required value={prefs.folder} onChange={(e) => setPrefs({...prefs, folder: e.target.value})} /></label>
                <div className="settings-grid">
                  {([['font', '字号 · px', 12, 32], ['width', '行宽 · px', 360, 1600], ['delay', '自动保存 · ms', 250, 30000]] as const).map(([k, l, min, max]) => (
                    <label key={k}>{l}<input type="number" min={min} max={max} required value={prefs[k]} onChange={(e) => setPrefs({...prefs, [k]: Number(e.target.value)})} /></label>
                  ))}
                </div>
              </section>
              {native && (
                <section className="settings-section">
                  <h3>本地语义搜索</h3>
                  <p>从 <a href="https://huggingface.co/BAAI/bge-small-zh-v1.5/tree/main" target="_blank" rel="noopener noreferrer">BGE 中文模型</a> 下载 tokenizer.json 和 onnx/model.onnx。选好目录后在索引管理中建立向量。</p>
                  <p className="index-root">{model || '使用默认模型目录'}</p>
                  <button className="plain-button" type="button" onClick={async () => { try { const p = await Desktop.chooseModel(); if (p) setModel(p) } catch (e) { setMessage(errorText(e)) } }}>选择模型目录</button>
                </section>
              )}
            </div>
          )}

          {tab === 'machines' && (
            <div className="settings-pane" role="tabpanel" aria-label="机器与终端">
              <section className="settings-section">
                <h3>远端机器与 Herdr 终端</h3>
                {herdrInfo && (
                  <div className="agent-provider-note" data-ok={herdrInfo.available}>
                    <Icon name="terminal" />
                    <span>{herdrInfo.summary || (herdrInfo.available ? 'Herdr 已就绪' : '未检测到 Herdr (hc)')}</span>
                  </div>
                )}
                {herdrInfo?.available ? (
                  <div className="settings-machines">
                    <div className="settings-machine-list">
                      {(herdrInfo.machines || []).map((m) => (
                        <div className="settings-machine-row" key={m.local ? '__local__' : m.name}>
                          <div className="settings-machine-info">
                            <strong>{m.local ? `本机 · ${m.name}` : m.name}</strong>
                            <small>{[m.host && m.host !== m.name ? m.host : '', m.target, m.state || 'connected', m.version && 'hc ' + m.version].filter(Boolean).join(' · ')}</small>
                          </div>
                          {!m.local && (
                            <div className="settings-machine-ops">
                              <button type="button" className="plain-button" disabled={mBusy} onClick={async () => {
                                setMBusy(true); setMessage('')
                                try { await agentApi.connectHerdrMachine(m.name); await refreshHerdrSettings(); setMessage(`已重新连接 ${m.name}`) }
                                catch (e) { setMessage(errorText(e)) }
                                finally { setMBusy(false) }
                              }}>重连</button>
                              <button type="button" className="plain-button" disabled={mBusy} onClick={async () => {
                                setMBusy(true); setMessage('')
                                try { await agentApi.removeHerdrMachine(m.name); await refreshHerdrSettings(); setMessage(`已移除 ${m.name}`) }
                                catch (e) { setMessage(errorText(e)) }
                                finally { setMBusy(false) }
                              }}>移除</button>
                            </div>
                          )}
                        </div>
                      ))}
                    </div>
                    <div className="settings-grid two">
                      <label>SSH 目标<input placeholder="如 workspace 或 user@10.0.0.7" value={mTarget} onChange={(e) => setMTarget(e.target.value)} /></label>
                      <label>显示名称（可选）<input placeholder="留空默认主机名" value={mName} onChange={(e) => setMName(e.target.value)} /></label>
                    </div>
                    <div className="flex-row">
                      <input placeholder="--via 自定义连接命令（可选，如 wsl.exe -d Ubuntu -e sh -c）" value={mVia} onChange={(e) => setMVia(e.target.value)} />
                      <button type="button" className="plain-button" disabled={mBusy || (!mTarget.trim() && !mVia.trim())} onClick={async () => {
                        setMBusy(true); setMessage('')
                        try {
                          const added = await agentApi.addHerdrMachine({target: mTarget.trim() || undefined, name: mName.trim() || undefined, via: mVia.trim() || undefined})
                          setMTarget(''); setMName(''); setMVia('')
                          await refreshHerdrSettings()
                          setMessage(`已接入机器 ${added.name}`)
                        } catch (e) { setMessage(errorText(e)) }
                        finally { setMBusy(false) }
                      }}>添加机器</button>
                    </div>
                  </div>
                ) : (
                  <p>安装并启动 Herdr（<code>hc</code>）后，可在此管理本机与远端 SSH 机器并在画布中并排操作终端。</p>
                )}
              </section>
            </div>
          )}

          {tab === 'agent' && (
            <div className="settings-pane" role="tabpanel" aria-label="Agent 与代理">
              <section className="settings-section">
                <h3>代理与兼容配置</h3>
                {!acpConfig ? <p role="status">{acpError ? '读取设置失败 · ' + acpError : '正在读取设置…'}</p> : (
                  <>
                    <div className="settings-grid two">
                      <label>默认 Agent
                        <select value={acpConfig.default_provider || 'gemini'} onChange={(e) => setAcpConfig({...acpConfig, default_provider: e.target.value})}>
                          {(providers.length ? providers : [{id: 'gemini', name: 'Gemini CLI'}, {id: 'codex', name: 'Codex'}]).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                        </select>
                      </label>
                      <label>新会话默认权限策略
                        <select value={acpConfig.default_policy || 'mcp'} onChange={(e) => setAcpConfig({...acpConfig, default_policy: e.target.value as PermissionPolicy})}>
                          {(Object.entries(POLICY_LABELS) as [PermissionPolicy, {label: string}][]).map(([k, m]) => <option key={k} value={k}>{m.label}</option>)}
                        </select>
                      </label>
                    </div>
                    <label>网络代理（留空自动识别系统代理{proxyInfo ? ' · 当前：' + proxyInfo.summary : ''}）
                      <input placeholder="例如 http://127.0.0.1:7897" value={acpConfig.proxy || ''} onChange={(e) => setAcpConfig({...acpConfig, proxy: e.target.value})} />
                    </label>
                    {(['gemini', 'codex'] as const).map((id) => {
                      const info = providers.find((p) => p.id === id), entry = customCmd[id] || {command: '', args: ''}
                      return (
                        <div className="acp-provider-card" key={id}>
                          <div className="acp-provider-head"><strong>{id === 'gemini' ? 'Gemini CLI (ACP)' : 'Codex (codex-acp)'}</strong><small>{info ? info.detail : '默认配置'}</small></div>
                          <div className="acp-provider-grid">
                            <label>自定义命令<input placeholder={id === 'gemini' ? 'gemini' : 'codex-acp'} value={entry.command} onChange={(e) => setCustomCmd({...customCmd, [id]: {...entry, command: e.target.value}})} /></label>
                            <label>启动参数<input placeholder={id === 'gemini' ? '--acp' : '(留空)'} value={entry.args} onChange={(e) => setCustomCmd({...customCmd, [id]: {...entry, args: e.target.value}})} /></label>
                          </div>
                        </div>
                      )
                    })}
                  </>
                )}
              </section>
            </div>
          )}

          {tab === 'mcp' && (
            <div className="settings-pane" role="tabpanel" aria-label="MCP 接入">
              <section className="settings-section">
                <h3>MCP 接入</h3>
                {desk.root ? (
                  <>
                    {herdrInfo?.mcp?.url && (
                      <div className="herdr-mcp-box">
                        <div className="herdr-mcp-head">
                          <span><strong>动态 HTTP MCP</strong> · 随当前工作区自动切换</span>
                          <code>{herdrInfo.mcp.url}</code>
                        </div>
                        <div className="herdr-mcp-actions">
                          <button type="button" className="plain-button" onClick={async () => {
                            const cfg: Record<string, unknown> = {url: herdrInfo.mcp!.url}
                            if (herdrInfo.mcp!.token) cfg.headers = {Authorization: 'Bearer ' + herdrInfo.mcp!.token}
                            try { await copyText(JSON.stringify({leaf: cfg}, null, 2)); setMessage('已复制动态 HTTP MCP 配置') } catch (e) { setMessage(errorText(e)) }
                          }}>复制 HTTP MCP 配置</button>
                          {(herdrInfo.machines || []).filter((m) => !m.local && herdrInfo.mcp?.port).map((m) => {
                            const target = m.target || m.name
                            const cmd = `ssh -N -R ${herdrInfo.mcp!.port}:127.0.0.1:${herdrInfo.mcp!.port} ${target}`
                            return <button type="button" key={m.name} className="plain-button" title={cmd} onClick={async () => {
                              try { await copyText(cmd); setMessage(`已复制 ${m.name} 的 SSH 反向隧道命令`) } catch (e) { setMessage(errorText(e)) }
                            }}>复制 {m.name} 反向隧道</button>
                          })}
                        </div>
                      </div>
                    )}
                    <label>Leaf 可执行文件<input value={cli} onChange={(e) => setCli(e.target.value)} /></label>
                    <div className="flex-row">{['Claude', 'Cursor', 'Codex'].map((c) => <button type="button" key={c} className="plain-button" disabled={!cli} onClick={() => void copyMcp(c)}>复制 {c} stdio 配置</button>)}</div>
                  </>
                ) : (
                  <p>请先打开一个知识库，随后即可在此复制动态 HTTP MCP 或各客户端 stdio 接入配置。</p>
                )}
              </section>
            </div>
          )}
        </fieldset>
        {error && <p className="inline-error" role="alert">{error}</p>}
        <div className="modal-actions settings-footer">
          {message && <span className="settings-status" role="status">{message}</span>}
          <button type="button" className="plain-button" disabled={busy} onClick={close}>取消</button>
          <button className="primary-button" disabled={busy}>{busy ? '处理中…' : '保存设置'}</button>
        </div>
      </form>
    </Modal>
  )
}

const vaultPresets = [
  {id: 'workspace', name: '项目与任务工作区（推荐）', desc: '在项目卡片上创建任务，按状态查看进度。也可以直接写普通笔记。'},
  {id: 'research', name: '科研与实验记录', desc: '主题 / 项目 / 实验记录 + 优先级与置信度数值筛选 + 实验视图'},
  {id: 'atlas', name: 'Atlas 架构阅读示例', desc: '16 篇互相链接的缓存架构笔记，适合体验无限画布沿链阅读'},
  {id: 'blank', name: '极简空白库', desc: '创建空文件夹，直接写 Markdown，随时添加自己的规则。'},
] as const

export function VaultModal({choose, submitPath, path, setPath, busy, error, close}: {
  choose: (open: () => Promise<string>) => void; submitPath: () => void; path: string; setPath: (v: string) => void; busy: boolean; error: string; close: () => void
}) {
  const [settings, setSettings] = useState<Settings>(), [name, setName] = useState(''), [template, setTemplate] = useState('workspace'), [problem, setProblem] = useState('')
  useEffect(() => { if (native) Desktop.preferences().then(setSettings).catch((e) => setProblem(errorText(e))) }, [])

  if (!native) {
    return (
      <Modal title="打开文件夹" close={() => { if (!busy) close() }}>
        <form onSubmit={(e) => { e.preventDefault(); submitPath() }}>
          <div className="modal-head"><div><Icon name="folderOpen" /><h2>打开文件夹</h2></div><button type="button" className="icon-button" aria-label="关闭打开文件夹" disabled={busy} onClick={close}><Icon name="close" /></button></div>
          <label className="path-field">Markdown 文件夹路径<input autoFocus required spellCheck={false} placeholder="输入本机文件夹的绝对路径" value={path} onChange={(e) => setPath(e.target.value)} /></label>
          {error && <p className="inline-error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="plain-button" disabled={busy} onClick={close}>取消</button>
            <button className="primary-button" disabled={busy || !path.trim()}>{busy ? '正在打开…' : '打开并索引'}</button>
          </div>
        </form>
      </Modal>
    )
  }
  return (
    <Modal title="知识库" close={() => { if (!busy) close() }} className="vault-modal">
      <div className="modal-head"><h2>知识库</h2><button className="icon-button" onClick={close} aria-label="关闭"><Icon name="close" /></button></div>
      <fieldset disabled={busy}>
        <div className="flex-row">
          <button className="primary-button" onClick={() => choose(() => Desktop.chooseFolder())}>打开文件夹…</button>
          <button className="plain-button" onClick={() => choose(() => Desktop.tryAtlas())}>体验 Atlas 示例库</button>
        </div>
        {!!settings?.recent?.length && <><h3>最近打开</h3>{settings.recent.map((r) => <button className="recent" key={r} onClick={() => choose(() => Desktop.openRecent(r))}><strong>{r.split(/[\\/]/).at(-1)}</strong><small>{r}</small></button>)}</>}
        <hr /><h3>新建知识库</h3>
        <div className="preset-grid" role="group" aria-label="选择知识库套件">
          {vaultPresets.map((p) => <button type="button" key={p.id} className="preset-card" aria-pressed={template === p.id} onClick={() => setTemplate(p.id)}><strong>{p.name}</strong><small>{p.desc}</small></button>)}
        </div>
        <div className="flex-row">
          <input aria-label="知识库名称" placeholder="输入新知识库名称" value={name} onChange={(e) => setName(e.target.value)} />
          <button className="primary-button" disabled={!name.trim()} onClick={() => choose(() => Desktop.createVault(name.trim(), template))}>选择位置并创建…</button>
        </div>
      </fieldset>
      {(error || problem) && <p role="alert" className="inline-error">{error || problem}</p>}
    </Modal>
  )
}

export function IndexModal({status, data, submitting, indexBusy, issue, submit, close}: {
  status: Status | null; data: GlobalData; submitting: boolean; indexBusy: boolean; issue?: string; submit: (action: 'reindex' | 'vectors') => void; close: () => void
}) {
  const vectors = status?.vectors
  return (
    <Modal title="索引管理" close={close}>
      <div className="modal-head"><div><Icon name="database" /><h2>索引管理</h2></div><button autoFocus className="icon-button" aria-label="关闭索引管理" onClick={close}><Icon name="close" /></button></div>
      {status?.root && <p className="index-root">{status.root}</p>}
      <div className="index-row">
        <div><h3>笔记与链接</h3><p>{status?.indexing ? '正在更新索引…' : format(data.nodes.length) + ' 篇笔记 · ' + format(data.edges.length) + ' 条链接'}</p></div>
        <button className="plain-button" disabled={!status?.root || submitting || indexBusy} onClick={() => submit('reindex')}><Icon name="refresh" />刷新索引</button>
      </div>
      <div className="index-row">
        <div><h3>语义搜索</h3><p>{!vectors ? '正在读取状态…' : !vectors.enabled ? '尚未配置向量模型' : vectors.busy ? '正在建立向量索引…' : !vectors.indexed ? '模型已配置，尚未建立向量索引' : format(vectors.indexed) + ' / ' + format(vectors.total) + ' 已索引'}</p></div>
        <button className="plain-button" disabled={!vectors?.enabled || submitting || indexBusy} onClick={() => submit('vectors')}>{vectors?.indexed ? '更新向量' : '建立向量'}</button>
      </div>
      {issue && <p className="inline-error" role="alert">{issue}</p>}
    </Modal>
  )
}

export function HelpModal({command, close}: {command: string; close: () => void}) {
  const shortcuts = [
    ['在画布打开笔记', '点节点、侧栏笔记或搜索结果'], ['切换工作组', '点组名或 ⌥ 1–9'], ['组内笔记 / 整理卡片', '点当前组名 / 点卡片工作组图标'],
    ['保留固定笔记', '点图钉固定，批量关闭未固定卡片'], ['沿链接展开 / 后退前进', '点正文双链 / ⌥ ← · ⌥ →'], ['移动 / 调整大小 / 展开阅读', '拖标题栏 / 拖右下角 / 双击标题栏'],
    ['收进 Dock / 查看局部关系', '点卡片 − / 点连线图标'], ['平移画布 / 缩放', '拖空白处或按住空格 / 滚轮或双指捏合'], ['选择与平移工具 / 适应全图', 'V · H / F · 0'],
    ['搜索与关联查询', command + 'K'], ['筛选画布与列表', '/'], ['新建笔记', '双击空白处 / ' + command + 'N'], ['切换 AI 面板 / 新建会话', command + 'J / ' + command + 'Shift J'],
    ['编辑段落 / 源码 / 保存', '点击段落 / 点「源码」 / ' + command + 'S'], ['跟随双链 / 格式化', command + '点击双链 / ' + command + 'B · Shift H'], ['关闭或返回', 'Esc'],
  ]
  return (
    <Modal title="操作指南" close={close}>
      <div className="modal-head"><h2>操作指南</h2><button className="icon-button" aria-label="关闭操作指南" onClick={close}><Icon name="close" /></button></div>
      <div className="shortcuts">{shortcuts.map(([label, key]) => <div key={label}><span>{label}</span><kbd>{key}</kbd></div>)}</div>
    </Modal>
  )
}
