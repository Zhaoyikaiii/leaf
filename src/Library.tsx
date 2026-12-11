import {useMemo,useState} from 'react'
import type {GlobalNode} from './globalTypes'
import {Icon} from './Icon'

interface Folder {name:string;path:string;count:number;children:Map<string,Folder>}
function directories(nodes:GlobalNode[]) {
  const root:Folder={name:'全部笔记',path:'',count:nodes.length,children:new Map()}
  for (const node of nodes) {
    let group=root
    for (const name of node.path.split('/').slice(0,-1)) {
      const path=group.path+name+'/'
      let child=group.children.get(name)
      if(!child){child={name,path,count:0,children:new Map()};group.children.set(name,child)}
      child.count++;group=child
    }
  }
  return root
}
export function Library({nodes,folder,select,showIndex}:{nodes:GlobalNode[];folder:string;select:(p:string)=>void;showIndex:()=>void}) {
  const root=useMemo(()=>directories(nodes),[nodes])
  const [open,setOpen]=useState(new Set<string>())
  function branch(group:Folder) {
    const nested=group.children.size>0
    const expanded=open.has(group.path)
    return <li key={group.path}><div className="folder-row" data-current={folder===group.path}>
      {nested ? <button className="folder-arrow" aria-expanded={expanded} aria-label={(expanded?'收起':'展开')+group.name} onClick={()=>{
        const next=new Set(open);if(expanded)next.delete(group.path);else next.add(group.path);setOpen(next)
      }}><Icon name={expanded?'down':'right'}/></button> : <span className="folder-arrow"/>}
      <button className="folder-choice" aria-current={folder===group.path?'true':undefined} title={group.path}
        onClick={()=>select(group.path)}><Icon name={expanded?'folderOpen':'folder'}/><span>{group.name}</span><small>{group.count}</small></button>
    </div>{expanded&&nested&&<ul>{[...group.children.values()].sort((a,b)=>a.name.localeCompare(b.name)).map(branch)}</ul>}</li>
  }
  return <><div className="library-heading"><Icon name="folder"/><h2>目录</h2></div>
    <nav className="folders" aria-label="按目录过滤">
      <button className="all-notes" aria-current={!folder?'true':undefined} onClick={()=>select('')}><Icon name="network"/><span>全部笔记</span><small>{nodes.length}</small></button>
      <ul>{[...root.children.values()].sort((a,b)=>a.name.localeCompare(b.name)).map(branch)}</ul>
    </nav>
    <button className="index-open" onClick={showIndex}><Icon name="database"/><span>索引管理</span><Icon name="right"/></button>
  </>
}
