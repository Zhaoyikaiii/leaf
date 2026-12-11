import {useEffect,useMemo,useState} from 'react'
import {nodeTypeLabel,type GlobalNode} from './globalTypes'
import {api,errorText,type Document} from './api'
import {Icon} from './Icon'
import {Reading} from './Reading'

export interface Connections {incoming:Map<string,string[]>;outgoing:Map<string,string[]>}
interface Props {
  note:GlobalNode; cards:Map<string,GlobalNode>; links:Connections; revision:number
  local:boolean; close:()=>void; open:(path:string)=>void; focus:(path:string)=>void
}
export function Inspector({note,cards,links,revision,local,close,open,focus}:Props){
  const [tab,setTab]=useState<'connections'|'document'>('connections')
  const [doc,setDoc]=useState<Document|null>(null),[error,setError]=useState(''),[retry,setRetry]=useState(0)
  const [limits,setLimits]=useState([35,35])
  useEffect(()=>{setLimits([35,35])},[note.path])
  useEffect(()=>{
    if(tab!=='document')return
    const ctl=new AbortController();setDoc(null);setError('')
    api<Document>('/api/note?'+new URLSearchParams({path:note.path}),ctl.signal).then(v=>{if(!ctl.signal.aborted)setDoc(v)})
      .catch(e=>{if(!ctl.signal.aborted)setError(errorText(e))})
    return ()=>ctl.abort()
  },[note.path,tab,revision,retry])
  const sections=useMemo(()=>[links.outgoing.get(note.path)||[],links.incoming.get(note.path)||[]],[links,note.path])
  return <aside className="inspector" aria-label="笔记详情">
    <div className="inspector-top"><span><Icon name="file"/>笔记详情</span><button className="icon-button" aria-label="关闭笔记详情" onClick={close}><Icon name="close"/></button></div>
    <div className="note-head"><h2>{note.title||note.path}</h2><p title={note.path}>{note.node_type&&<span className="note-type">{nodeTypeLabel(note.node_type)}</span>}{note.path}</p>
      <button className="plain-button" onClick={()=>focus(note.path)} disabled={local}><Icon name="focus"/>{local?'局部图中心':'查看局部图'}</button>
    </div>
    <div className="note-tabs"><button aria-pressed={tab==='connections'} onClick={()=>setTab('connections')}>链接</button><button aria-pressed={tab==='document'} onClick={()=>setTab('document')}>正文</button></div>
    <div className="note-scroll">
    {tab==='connections'?sections.map((paths,i)=><section className="edge-section" key={i}><h3><Icon name={i?'incoming':'outgoing'}/>{i?'连入':'连出'}<small>{paths.length}</small></h3>
      {!paths.length?<p className="empty-inline">没有{i?'连入':'连出'}链接</p>:<><ul>{paths.slice(0,limits[i]).map(path=>{
        const n=cards.get(path);return <li key={path}><button title={path} onClick={()=>open(path)}><Icon name="file"/><span>{n?.title||path}</span><Icon name="right"/></button></li>
      })}</ul>{paths.length>limits[i]&&<button className="text-button" onClick={()=>setLimits(old=>old.map((lim,j)=>i===j?lim+35:lim))}>继续显示（剩余 {paths.length-limits[i]}）</button>}</>}
    </section>):error?<div className="inline-error" role="alert">{error}<button className="text-button" onClick={()=>setRetry(r=>r+1)}>重试</button></div>
      :!doc||doc.path!==note.path?<p className="empty-inline" role="status">正在读取正文…</p>
      :doc.content?<Reading doc={doc} open={open}/>:<p className="empty-inline">正文为空。</p>}
    </div>
  </aside>
}
