import {create} from 'zustand'
import {parsePalette, type Palette, type Theme} from './palettes.ts'

export type Sidebar = 'views' | 'workflows' | 'terminal' | 'settings'
export type SettingsTab = 'vault' | 'writing' | 'appearance' | 'machines' | 'mcp' | 'skill'
type CanvasOption = 'graph' | 'labels' | 'grid' | 'minimap'

interface ViewState extends Record<CanvasOption, boolean> {
  setCanvasOption: (key: CanvasOption, enabled: boolean) => void
  workbench: boolean
  setWorkbench: (enabled: boolean) => void
  sidebar: Sidebar | null
  setSidebar: (sidebar: Sidebar | null) => void
  toggleSidebar: (mode: Sidebar) => void
  closeDrawer: () => void
  sidebarWidth?: number
  setSidebarWidth: (width?: number) => void
  theme: Theme
  setTheme: (theme: Theme) => void
  palette: Palette
  setPalette: (palette: Palette) => void
}

const workbenchKey = 'wuwei.ui.workbench'
const wideLayout = matchMedia('(min-width:800px)')
const {theme, palette} = document.documentElement.dataset

function canvasOption(key: CanvasOption) {
  try { return localStorage.getItem('wuwei.canvas.' + key) !== 'false' } catch { return true }
}

function savedWorkbench() {
  try { return localStorage.getItem(workbenchKey) === 'true' } catch { return false }
}

export const useView = create<ViewState>(set => ({
  workbench: savedWorkbench(),
  setWorkbench: workbench => {
    try { localStorage.setItem(workbenchKey, String(workbench)) } catch {}
    set({workbench})
  },
  graph: canvasOption('graph'),
  labels: canvasOption('labels'),
  grid: canvasOption('grid'),
  minimap: canvasOption('minimap'),
  setCanvasOption: (key, enabled) => {
    try { localStorage.setItem('wuwei.canvas.' + key, String(enabled)) } catch {}
    set({[key]: enabled})
  },
  sidebar: wideLayout.matches ? 'views' : null,
  setSidebar: sidebar => set({sidebar}),
  toggleSidebar: mode => set(state => ({sidebar: state.sidebar === mode ? null : mode})),
  closeDrawer: () => { if (!wideLayout.matches) set({sidebar: null}) },
  setSidebarWidth: sidebarWidth => set({sidebarWidth}),
  theme: theme === 'light' || theme === 'dark' ? theme : 'system',
  setTheme: theme => set({theme}),
  palette: parsePalette(palette),
  setPalette: palette => set({palette}),
}))
