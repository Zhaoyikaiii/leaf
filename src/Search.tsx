import {useEffect,useRef,useState} from 'react'
import type {ReactNode} from 'react'
import {post,errorText,type SearchItem} from './api'
import {nodeTypeLabel} from './globalTypes'
import {Icon} from './Icon'

export function Modal({title,close,children,className=''}:{title:string;close:()=>void;children:ReactNode;className?:string}) {
  const ref=useRef<HTMLDialogElement>(null)
  useEffect(()=>{const d=ref.current!;d.showModal();return ()=>d.close()},[])
  return <dialog className={'modal '+className} ref={ref} aria-label={title} onCancel={close} onClick={e=>{
    if(e.target!==e.currentTarget)return
    const r=e.currentTarget.getBoundingClientRect();if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)close()
  }}>{children}</dialog>
}

export function Search({available,close,choose,openIndex,nodeTypes,revision}:{
  available:boolean; close:()=>void; choose:(p:string)=>void; openIndex:()=>void; nodeTypes:string[]; revision:number
}) {
  const [q,setQ]=useState('')
  const [mode,setMode]=useState<'keyword'|'semantic'>('keyword')
  const [nodeType,setNodeType]=useState('')
  const [items,setItems]=useState<SearchItem[]>([])
  const [running,setRunning]=useState(false),[error,setError]=useState('')
  const term=q.trim()
  const filter=nodeTypes.includes(nodeType)?nodeType:''
  const canSearch=mode==='keyword'||available
  useEffect(()=>{
    setItems([]);setError('');setRunning(Boolean(term)&&canSearch)
    if(!term||!canSearch)return
    const controller=new AbortController()
    const timer=setTimeout(async ()=>{
      try{
        const result=await post<{items:SearchItem[]}>('query',{
          q:term,mode,include_types:filter?[filter]:undefined
        },controller.signal)
        if(!controller.signal.aborted)setItems(result.items)
      }catch(e){if(!controller.signal.aborted)setError(errorText(e))}
      finally{if(!controller.signal.aborted)setRunning(false)}
    },140)
    return ()=>{clearTimeout(timer);controller.abort()}
  },[term,mode,filter,canSearch,revision])
  return <Modal title="搜索笔记" close={close} className="search-modal"><div className="search-field"><Icon name="search"/>
    <input aria-label="搜索笔记" autoFocus value={q} placeholder="搜索知识库" onChange={e=>setQ(e.target.value)}
      onKeyDown={e=>{if(e.key==='ArrowDown'){e.preventDefault();document.querySelector<HTMLButtonElement>('.search-result')?.focus()}}}/>
    <button className="icon-button" onClick={close} aria-label="关闭搜索"><Icon name="close"/></button></div>
    <div className="search-modes"><button aria-pressed={mode==='keyword'} onClick={()=>setMode('keyword')}>全文搜索</button>
      <button aria-pressed={mode==='semantic'} onClick={()=>setMode('semantic')}>语义搜索</button>
      {nodeTypes.length>0&&<select className="search-type" aria-label="笔记类型" value={filter} onChange={e=>setNodeType(e.target.value)}>
        <option value="">全部类型</option>
        {nodeTypes.map(type=><option value={type} key={type}>{nodeTypeLabel(type)}</option>)}
      </select>}
    </div>
    {mode==='semantic'&&!available ? <div className="search-message">当前没有可用的向量索引。<button className="text-button" onClick={openIndex}>查看索引</button></div>
      : error ? <p className="search-message" role="alert">{error}</p>
      : !term ? <p className="search-message">{mode==='keyword'?'输入标题、正文关键词或文件名。':'输入问题或描述要找的内容。'}</p>
      : running ? <p className="search-message" role="status">正在搜索…</p>
      : !items.length ? <p className="search-message" role="status">没有匹配的笔记。</p>
      : <div className="search-results">{items.map((item,i)=><button key={item.path+'-'+i} className="search-result" onClick={()=>choose(item.path)}
        onKeyDown={e=>{if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();const next=e.key==='ArrowDown'?e.currentTarget.nextElementSibling:e.currentTarget.previousElementSibling;if(next instanceof HTMLElement)next.focus()}}}>
        <Icon name="file"/><span><strong>{item.title||item.path}</strong><small>{item.path}</small>{item.snippet&&<span className="snippet">{item.snippet}</span>}</span></button>)}</div>}
  </Modal>
}
