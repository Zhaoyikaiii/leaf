import type { ReactNode } from 'react'
const shapes: Record<string, ReactNode> = {
  search: <><circle cx="10.5" cy="10.5" r="6.5"/><path d="m15.5 15.5 5 5"/></>,
  folder: <path d="M3 7V5h6l3 3h9v11H3z"/>,
  folderOpen: <><path d="M3 18V5h6l3 3h8v3"/><path d="m3 18 3-7h16l-3 8H3z"/></>,
  network: <><circle cx="5" cy="7" r="2.5"/><circle cx="17.5" cy="10" r="3"/><circle cx="9" cy="19" r="2.5"/><path d="m7.5 7.5 7 1.8m-3.9 7.8 5.2-5"/></>,
  link: <><path d="m9 15 6-6m-3-2 2-2a4.3 4.3 0 0 1 6 6l-2 2m-6 4-2 2a4.3 4.3 0 0 1-6-6l2-2"/></>,
  file: <><path d="M5 3h9l5 5v13H5zM14 3v6h5M8.5 13h7M8.5 16.5h5"/></>,
  left:<path d="m14.5 5-7 7 7 7"/>,right:<path d="m9.5 5 7 7-7 7"/>,down:<path d="m5 9.5 7 7 7-7"/>,
  close:<path d="m6 6 12 12M18 6 6 18"/>,menu:<><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 5v14"/></>,
  refresh:<><path d="M20 4v5h-5M4 20v-5h5"/><path d="M5 9a7 7 0 0 1 12-3l3 3M4 15l3 3a7 7 0 0 0 12-3"/></>,
  sun:<><circle cx="12" cy="12" r="3.5"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.6 1.6m10.8 10.8L19 19M5 19l1.6-1.6M17.4 6.6 19 5"/></>,
  moon:<path d="M20 15A8.8 8.8 0 0 1 9 4a8.8 8.8 0 1 0 11 11z"/>,
  system:<><rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8m-4-4v4"/></>,
  database:<><ellipse cx="12" cy="5.5" rx="8" ry="3"/><path d="M4 6v12c0 4 16 4 16 0V6M4 11c0 4 16 4 16 0"/></>,
  incoming:<path d="m19 5-13 13m0-9v9h9"/>,outgoing:<path d="M5 19 18 6m-9 0h9v9"/>,
  focus:<><circle cx="12" cy="12" r="6"/><circle cx="12" cy="12" r="1.5"/><path d="M12 2v3m0 14v3M2 12h3m14 0h3"/></>,
  filter:<><path d="M3 7h10m4 0h4M3 17h4m4 0h10"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></>,
  list:<><path d="M8 6h13M8 12h13M8 18h13M3 6h1M3 12h1M3 18h1"/></>
}
export function Icon({name}: {name:string}) {
  return <svg className="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{shapes[name] || shapes.file}</svg>
}
