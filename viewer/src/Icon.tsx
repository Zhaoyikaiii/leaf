import type {ReactNode} from 'react'

const shapes: Record<string, ReactNode> = {
  edit: <path d="m4 16-1 5 5-1L21 7l-4-4zM14 6l4 4" />,
  groups: <><rect x="3" y="3" width="7" height="7" rx="1.8" /><rect x="14" y="3" width="7" height="7" rx="1.8" /><rect x="3" y="14" width="7" height="7" rx="1.8" /><path d="M14 17.5h7M17.5 14v7" /></>,
  more: <path d="M5 12h.01M12 12h.01M19 12h.01" strokeWidth="3" />,
  pin: <g transform="rotate(36 12 12)"><path d="M7 3h10v2l-1.5 1v5l3 3v1h-13v-1l3-3V6L7 5Z" /><path d="M12 15v7" /></g>,
  dock: <path d="M12 3v11m-5-5 5 5 5-5M4 15v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3" />,
  expand: <path d="M14 4h6v6m0-6-7 7M4 14v6h6m-6 0 7-7" />,
  shrink: <path d="M20 10h-6V4m0 6 7-7M4 14h6v6m0-6-7 7" />,
  resize: <path d="M6 18 18 6m-5 12 5-5" />,
  copy: <><rect x="8" y="8" width="12" height="13" rx="2.2" /><path d="M15 5V4a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h.5" /></>,
  check: <path d="m4 12 5 5L20 6" />,
  chevrons: <path d="m8 9 4-4 4 4m-8 6 4 4 4-4" />,
  plus: <path d="M5 12h14M12 5v14" />,
  minus: <path d="M5 12h14" />,
  fit: <path d="M4 9V5a1 1 0 0 1 1-1h4m6 0h4a1 1 0 0 1 1 1v4M4 15v4a1 1 0 0 0 1 1h4m6 0h4a1 1 0 0 0 1-1v-4" />,
  cursor: <path d="M4.5 3.5 20 12l-6.3 1.7L11 20z" fill="currentColor" fillOpacity=".14" />,
  hand: <path d="M7 12V5a1.5 1.5 0 0 1 3 0v5-7a1.5 1.5 0 0 1 3 0v7-6a1.5 1.5 0 0 1 3 0v7-4a1.5 1.5 0 0 1 3 0v7c0 5-2.5 7.5-6 7.5-3 0-5-1-7-4L2.7 12c-1.1-2 1-3.7 2.6-2z" />,
  help: <><circle cx="12" cy="12" r="9" /><path d="M9.4 9a2.65 2.65 0 1 1 4.3 2.3c-1.4.9-1.7 1.4-1.7 2.4M12 17h.01" /></>,
  funnel: <path d="M3 5h18M6 12h12M9 19h6" />,
  node: <><circle cx="12" cy="12" r="7.5" /><circle cx="12" cy="12" r="2" fill="currentColor" /></>,
  layers: <path d="m2 8 10-5 10 5-10 5zM2 12l10 5 10-5M2 16l10 5 10-5" />,
  map: <><rect x="3" y="4" width="18" height="16" rx="3" /><rect x="11" y="11" width="7" height="6" rx="1" /></>,
  search: <><circle cx="10.5" cy="10.5" r="6.5" /><path d="m15.5 15.5 5 5" /></>,
  folder: <path d="M2.5 6.5a2 2 0 0 1 2-2h4.7L12 7h7.5a2 2 0 0 1 2 2v8.5a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2z" fill="currentColor" fillOpacity=".08" />,
  folderOpen: <><path d="M3 18V5h6l3 3h8v3" /><path d="m3 18 3-7h16l-3 8H3z" /></>,
  network: <><circle cx="5" cy="7" r="2.5" /><circle cx="17.5" cy="10" r="3" /><circle cx="9" cy="19" r="2.5" /><path d="m7.5 7.5 7 1.8m-3.9 7.8 5.2-5" /></>,
  link: <path d="m9 15 6-6m-3-2 2-2a4.3 4.3 0 0 1 6 6l-2 2m-6 4-2 2a4.3 4.3 0 0 1-6-6l2-2" />,
  file: <path d="M5 3h9l5 5v13H5zM14 3v6h5M8.5 13h7M8.5 16.5h5" />,
  left: <path d="m14.5 5-7 7 7 7" />,
  right: <path d="m9.5 5 7 7-7 7" />,
  down: <path d="m5 9.5 7 7 7-7" />,
  close: <path d="m6 6 12 12M18 6 6 18" />,
  panelRight: <><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M15 4v16" /></>,
  arrowUp: <path d="M12 20V4m-7 7 7-7 7 7" />,
  menu: <><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M9 5v14" /></>,
  refresh: <><path d="M20 4v5h-5M4 20v-5h5" /><path d="M5 9a7 7 0 0 1 12-3l3 3M4 15l3 3a7 7 0 0 0 12-3" /></>,
  sun: <><circle cx="12" cy="12" r="3.5" /><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.6 1.6m10.8 10.8L19 19M5 19l1.6-1.6M17.4 6.6 19 5" /></>,
  moon: <path d="M20 15A8.8 8.8 0 0 1 9 4a8.8 8.8 0 1 0 11 11z" />,
  system: <><rect x="3" y="4" width="18" height="13" rx="2" /><path d="M8 21h8m-4-4v4" /></>,
  database: <><ellipse cx="12" cy="5.5" rx="8" ry="3" /><path d="M4 6v12c0 4 16 4 16 0V6M4 11c0 4 16 4 16 0" /></>,
  incoming: <path d="m19 5-13 13m0-9v9h9" />,
  outgoing: <path d="M5 19 18 6m-9 0h9v9" />,
  focus: <><circle cx="12" cy="12" r="6" /><circle cx="12" cy="12" r="1.5" /><path d="M12 2v3m0 14v3M2 12h3m14 0h3" /></>,
  filter: <><path d="M3 7h10m4 0h4M3 17h4m4 0h10" /><circle cx="15" cy="7" r="2" /><circle cx="9" cy="17" r="2" /></>,
  settings: <><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.77 1.02 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" /></>,
  terminal: <><rect x="3" y="4" width="18" height="16" rx="2.5" /><path d="m7 9 3 3-3 3m5 0h5" /></>,
  eye: <><path d="M2 12s3.6-6.5 10-6.5S22 12 22 12s-3.6 6.5-10 6.5S2 12 2 12Z" /><circle cx="12" cy="12" r="2.8" /></>,
  send: <path d="M21 3 10 14M21 3l-7 18-4-7-7-4 18-7Z" />,
  list: <path d="M8 6h13M8 12h13M8 18h13M3 6h1M3 12h1M3 18h1" />,
  sparkles: <><path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9Z" /><path d="M19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9Z" /></>,
  stop: <rect x="6" y="6" width="12" height="12" rx="2" fill="currentColor" />,
}

export function Icon({name}: {name: string}) {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {shapes[name] || shapes.file}
    </svg>
  )
}
