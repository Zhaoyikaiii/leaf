import {useCallback,useDeferredValue,useEffect,useMemo,useRef,useState} from 'react'
import GlobalCanvas from './GlobalCanvas'
import {nodeTypeLabel,type GlobalData} from './globalTypes'
import {api,errorText,post,type Status} from './api'
import {Library} from './Library'
import {Icon} from './Icon'
import {Inspector} from './Inspector'
import {Search,Modal} from './Search'

const empty:GlobalData={nodes:[],edges:[]}
const format=(n:number)=>n.toLocaleString('zh-CN')
const themeNames={system:'跟随系统',light:'浅色',dark:'深色'}
type Theme=keyof typeof themeNames

function buildLinks(data:GlobalData){
  const incoming=new Map<string,Set<string>>(),outgoing=new Map<string,Set<string>>()
  function add(map:Map<string,Set<string>>,path:string,other:string){
    const group=map.get(path);if(group)group.add(other);else map.set(path,new Set([other]))
  }
  for(const e of data.edges){add(outgoing,e.source,e.target);add(incoming,e.target,e.source)}
  return {incoming:new Map([...incoming].map(([k,v])=>[k,[...v]])),outgoing:new Map([...outgoing].map(([k,v])=>[k,[...v]]))}
}
export default function App() {
  const [data,setData]=useState<GlobalData>(empty),[status,setStatus]=useState<Status|null>(null)
  const [loading,setLoading]=useState(true),[loadError,setLoadError]=useState(''),[revision,setRevision]=useState(0)
  const [statusReady,setStatusReady]=useState(false)
  const [statusError,setStatusError]=useState(''),[actionError,setActionError]=useState(''),[submitting,setSubmitting]=useState(false)
  const storeGeneration=useRef(0),switching=useRef(false)
  const [switchBusy,setSwitchBusy]=useState(false),[libraryError,setLibraryError]=useState(''),[libraryPath,setLibraryPath]=useState('')
  const statusRequest=useRef(0),statusSnapshot=useRef<Status|null>(null),pending=useRef<'reindex'|'vectors'|null>(null)
  const [folder,setFolder]=useState(''),[query,setQuery]=useState(''),[selected,setSelected]=useState<string|null>(null),[trail,setTrail]=useState<string[]>([])
  const center=trail.at(-1)||null
  const [dialog,setDialog]=useState<'search'|'index'|'library'|null>(null),[libraryOpen,setLibraryOpen]=useState(()=>window.innerWidth>=800)
  const [motion,setMotion]=useState(()=>!matchMedia('(prefers-reduced-motion: reduce)').matches)
  const [theme,setTheme]=useState<Theme>(()=>{const value=document.documentElement.dataset.theme;return value==='dark'||value==='light'?value:'system'})
  const filterInput=useRef<HTMLInputElement>(null)
  useEffect(()=>{
    document.documentElement.dataset.theme=theme
    try{localStorage.setItem('leaf.theme',theme)}catch{}
  },[theme])
  useEffect(()=>{
    const mq=matchMedia('(prefers-reduced-motion: reduce)'),update=()=>setMotion(!mq.matches)
    const narrow=matchMedia('(min-width:800px)'),reflow=()=>setLibraryOpen(narrow.matches)
    mq.addEventListener('change',update);narrow.addEventListener('change',reflow)
    return ()=>{mq.removeEventListener('change',update);narrow.removeEventListener('change',reflow)}
  },[])
  const checkStatus=useCallback(async(force=false)=>{
    if(switching.current&&!force)return
    const id=++statusRequest.current
    try{
      const next=await api<Status>('/api/status')
      if(id!==statusRequest.current)return
      const old=statusSnapshot.current;statusSnapshot.current=next;setStatus(next);setStatusError('')
      const changed=!!old&&old.root!==next.root
      if(changed){
        storeGeneration.current++;pending.current=null
        setData(empty);setLoading(true);setLoadError('');setActionError('');setQuery('');setFolder('');setTrail([]);setSelected(null);setDialog(null)
      }
      const completedScan=!next.indexing&&(old?.indexing||pending.current==='reindex')
      if(changed||(old && old.revision!==next.revision)||completedScan)setRevision(n=>n+1)
      if(completedScan||(!next.vectors.busy&&pending.current==='vectors'))pending.current=null
    }catch(e){if(id===statusRequest.current)setStatusError(errorText(e))}
    finally{if(id===statusRequest.current)setStatusReady(true)}
  },[])
  useEffect(()=>{void checkStatus();const timer=setInterval(()=>{void checkStatus()},status?.indexing||status?.vectors.busy||submitting?900:4500)
    return ()=>clearInterval(timer)},[checkStatus,status?.indexing,status?.vectors.busy,submitting])
  useEffect(()=>{
    if(!statusReady)return
    const ctl=new AbortController(), generation=storeGeneration.current;setLoading(true);setLoadError('')
    api<GlobalData>('/api/graph',ctl.signal).then(graph=>{
      if(ctl.signal.aborted||generation!==storeGeneration.current)return
      setData(graph);document.title=(statusSnapshot.current?.name||'笔记图谱')+' · Leaf'
    }).catch(e=>{if(!ctl.signal.aborted&&generation===storeGeneration.current)setLoadError(errorText(e))}).finally(()=>{if(!ctl.signal.aborted&&generation===storeGeneration.current)setLoading(false)})
    return ()=>ctl.abort()
  },[revision,statusReady])
  const cards=useMemo(()=>new Map(data.nodes.map(n=>[n.path,n])),[data.nodes])
  const nodeTypes=useMemo(()=>{
    const types=new Set(data.nodes.flatMap(note=>note.node_type?[note.node_type]:[]))
    return [...types].sort((a,b)=>nodeTypeLabel(a).localeCompare(nodeTypeLabel(b),'zh-CN'))
  },[data.nodes])
  const links=useMemo(()=>buildLinks(data),[data])
  const text=useDeferredValue(query.trim().toLowerCase())
  const visible=useMemo(()=>{
    let nodes=data.nodes
    if(center&&cards.has(center)){
      const paths=new Set([center,...(links.incoming.get(center)||[]),...(links.outgoing.get(center)||[])])
      nodes=[...paths].flatMap(p=>cards.has(p)?[cards.get(p)!]:[])
    }
    if(folder||text)nodes=nodes.filter(n=>n.path.startsWith(folder)&&(!text||[n.title,n.path].some(v=>v.toLowerCase().includes(text))))
    if(nodes===data.nodes)return data
    const paths=new Set(nodes.map(n=>n.path))
    return {nodes,edges:data.edges.filter(e=>paths.has(e.source)&&paths.has(e.target))}
  },[data,cards,links,center,folder,text])
  const note=selected?cards.get(selected):null
  function local(path:string){
    setFolder('');setQuery('');setSelected(path);setTrail(old=>old.at(-1)===path?old:[...old,path])
    if(window.innerWidth<800)setLibraryOpen(false)
  }
  function openLinked(path:string){if(center)local(path);else{setFolder('');setQuery('');setSelected(path)}}
  function back(){setTrail(old=>old.slice(0,-1));setSelected(trail.length>1?trail[trail.length-2]:null)}
  function chooseFolder(path:string){setFolder(path);setTrail([]);setSelected(null);if(window.innerWidth<800)setLibraryOpen(false)}
  useEffect(()=>{
    function keys(e:KeyboardEvent){
      if(e.isComposing)return
      if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'){e.preventDefault();setDialog(prev=>prev==='search'?null:'search');return}
      if(dialog)return
      if(e.key==='/'&&!(e.target instanceof HTMLElement&&e.target.closest('input,textarea,select,[contenteditable]'))){e.preventDefault();filterInput.current?.focus()}
      if(e.key==='Escape'&&window.innerWidth<800)setLibraryOpen(false)
    }
    window.addEventListener('keydown',keys);return ()=>window.removeEventListener('keydown',keys)
  },[dialog])
  async function submit(action:'reindex'|'vectors'){
    setSubmitting(true);setActionError('')
    const generation=storeGeneration.current
    try{await post(action);if(generation===storeGeneration.current){pending.current=action;await checkStatus()}}
    catch(e){setActionError(errorText(e))}
    finally{setSubmitting(false)}
  }
  function showLibrary(){setLibraryPath(status?.root||'');setLibraryError('');setDialog('library')}
  async function changeLibrary(){
    if(switching.current||!libraryPath.trim())return
    switching.current=true;statusRequest.current++;setSwitchBusy(true);setLibraryError('')
    try{await post('library',{root:libraryPath.trim()});await checkStatus(true);setDialog(null)}
    catch(e){setLibraryError(errorText(e))}
    finally{switching.current=false;setSwitchBusy(false)}
  }
  const vectors=status?.vectors
  const indexBusy=!!(status?.indexing||vectors?.busy)
  const themeIcon=theme==='system'?'system':theme==='light'?'sun':'moon'
  return <div className="app" data-library={libraryOpen} data-inspect={!!note}>
    <header className="topbar">
      <div className="wordmark"><img src="./assets/leaf.svg" alt=""/><span>Leaf</span></div>
      <span className="top-divider"/><button className="vault-name" aria-label="打开文件夹" title={'打开文件夹'+(status?.root?' · '+status.root:'')} onClick={showLibrary}><Icon name="folder"/><span>{status?.name||'打开文件夹'}</span><Icon name="down"/></button>
      <button className="open-search" onClick={()=>setDialog('search')}><Icon name="search"/><span>搜索笔记</span><kbd>Ctrl K</kbd></button>
      <label className="theme-control" title={'外观 · '+themeNames[theme]}><Icon name={themeIcon}/>
        <select aria-label="外观" value={theme} onChange={e=>setTheme(e.target.value as Theme)}>{Object.entries(themeNames).map(([key,label])=><option key={key} value={key}>{label}</option>)}</select>
      </label>
    </header>
    <div className="layout">
      {libraryOpen&&<><button aria-label="收起目录" className="side-scrim" onClick={()=>setLibraryOpen(false)}/><aside className="library"><Library nodes={data.nodes} folder={folder} select={chooseFolder} showIndex={()=>{setDialog('index');if(window.innerWidth<800)setLibraryOpen(false)}}/></aside></>}
      <main className="workspace">
        <header className="workspace-heading"><div className="workspace-title">
          <button title={libraryOpen?'收起目录':'展开目录'} aria-label={libraryOpen?'收起目录':'展开目录'} aria-expanded={libraryOpen} className="icon-button" onClick={()=>setLibraryOpen(!libraryOpen)}><Icon name="menu"/></button>
          <span className="head-divider"/>{center&&<button className="icon-button" title="上一步" aria-label="上一步" onClick={back}><Icon name="left"/></button>}
          <h1>{center?'局部图谱':'关系图谱'}</h1>{(folder||center)&&<span className="scope-name" title={folder||cards.get(center!)?.title}>{folder.replace(/\/$/,'')||cards.get(center!)?.title}</span>}
          </div><div className="graph-stats" role="status"><span>{format(visible.nodes.length)} 笔记</span><i/> <span>{format(visible.edges.length)} 链接</span></div>
        </header>
        <section className="map-area" aria-label="笔记关系图">
          <div className="canvas-tools"><label className="map-filter"><Icon name="filter"/><input aria-label="过滤图中笔记" ref={filterInput} placeholder="过滤名称或路径" value={query} onChange={e=>setQuery(e.target.value)}/>
            {query&&<button aria-label="清除名称过滤" onClick={()=>setQuery('')}><Icon name="close"/></button>}</label>
            {center&&<button className="reset-scope" onClick={()=>{setTrail([]);setSelected(null);setFolder('');setQuery('')}}><Icon name="network"/>全局图</button>}
          </div>
          {loadError?<div className="plot-message" role="alert"><Icon name="network"/><p>{loadError}</p><button className="plain-button" onClick={()=>setRevision(v=>v+1)}>重新读取</button></div>
           :(loading||status?.indexing)&&!data.nodes.length?<div className="plot-message" role="status">{status?.indexing?'正在索引当前文件夹…':'正在读取图谱…'}</div>
           :status&&!status.root?<div className="plot-message"><Icon name="folderOpen"/><h2>打开 Markdown 文件夹</h2><button className="primary-button" onClick={showLibrary}>选择文件夹</button></div>
           :!visible.nodes.length?<div className="plot-message"><Icon name="network"/><h2>{data.nodes.length?'没有匹配的笔记':'还没有已索引的笔记'}</h2>
            {data.nodes.length?<button className="plain-button" onClick={()=>{chooseFolder('');setQuery('')}}>清除筛选</button>:<button className="plain-button" onClick={()=>setDialog('index')}>查看索引</button>}</div>
           :<GlobalCanvas nodes={visible.nodes} edges={visible.edges} selected={selected} onSelect={setSelected} onWalk={local} motion={motion} active/>}
        </section>
        <footer className="statusbar"><span className="status-note"><i data-busy={indexBusy}/>{statusError?'状态不可用':indexBusy?'正在更新索引':'本地知识库'}</span>
          <span className="graph-hint">单击查看笔记 · 双击进入局部图</span>
          <button onClick={()=>setDialog('index')}><Icon name="database"/>{vectors?.busy?'向量索引中':vectors?.enabled&&vectors.indexed?'语义搜索就绪':'索引状态'}</button></footer>
      </main>
      {note&&<Inspector note={note} cards={cards} links={links} revision={revision} local={center===note.path}
        close={()=>setSelected(null)} open={openLinked} focus={local}/>}
    </div>
    {dialog==='search'&&<Search close={()=>setDialog(null)} choose={p=>{setDialog(null);openLinked(p);if(window.innerWidth<800)setLibraryOpen(false)}} available={!!(vectors?.enabled&&vectors.indexed>0)} nodeTypes={nodeTypes} revision={revision} openIndex={()=>setDialog('index')}/>}
    {dialog==='library'&&<Modal title="打开文件夹" close={()=>{if(!switchBusy)setDialog(null)}}><form onSubmit={e=>{e.preventDefault();void changeLibrary()}}>
      <div className="modal-head"><div><Icon name="folderOpen"/><h2>打开文件夹</h2></div><button type="button" className="icon-button" aria-label="关闭打开文件夹" disabled={switchBusy} onClick={()=>setDialog(null)}><Icon name="close"/></button></div>
      <label className="path-field">Markdown 文件夹路径<input autoFocus required spellCheck={false} placeholder="输入本机文件夹的绝对路径" value={libraryPath} onChange={e=>setLibraryPath(e.target.value)}/></label>
      {libraryError&&<p className="inline-error" role="alert">{libraryError}</p>}
      <div className="modal-actions"><button type="button" className="plain-button" disabled={switchBusy} onClick={()=>setDialog(null)}>取消</button>
        <button className="primary-button" disabled={!libraryPath.trim()||switchBusy}>{switchBusy?'正在打开…':'打开并索引'}</button></div>
    </form></Modal>}
    {dialog==='index'&&<Modal title="索引管理" close={()=>setDialog(null)}><div className="modal-head"><div><Icon name="database"/><h2>索引管理</h2></div><button autoFocus className="icon-button" aria-label="关闭索引管理" onClick={()=>setDialog(null)}><Icon name="close"/></button></div>
      {status?.root&&<p className="index-root">{status.root}</p>}
      <div className="index-row"><div><h3>笔记与链接</h3><p>{status?.indexing?'正在更新索引…':format(data.nodes.length)+' 篇笔记 · '+format(data.edges.length)+' 条链接'}</p></div>
        <button className="plain-button" disabled={!status?.root||submitting||indexBusy} onClick={()=>void submit('reindex')}><Icon name="refresh"/>刷新索引</button></div>
      <div className="index-row"><div><h3>语义搜索</h3><p>{!vectors?'正在读取状态…':!vectors.enabled?'尚未配置向量模型':vectors.busy?'正在建立向量索引…':!vectors.indexed?'模型已配置，尚未建立向量索引':format(vectors.indexed)+' / '+format(vectors.total)+' 已索引'}</p></div>
        <button className="plain-button" disabled={!vectors?.enabled||submitting||indexBusy} onClick={()=>void submit('vectors')}>{vectors?.indexed?'更新向量':'建立向量'}</button></div>
      {(actionError||statusError||status?.error||vectors?.error)&&<p className="inline-error" role="alert">{actionError||statusError||status?.error||vectors?.error}</p>}
    </Modal>}
  </div>
}
