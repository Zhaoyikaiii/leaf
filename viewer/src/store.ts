import {create} from 'zustand'
import {KEYBINDINGS_STORAGE_KEY, normalizeCombo, parseStoredKeybindings, resolveShortcut, COMMAND_DEFS, type CommandId, type KeybindingOverrides} from './commands.ts'
import {parsePalette, type Palette, type Theme} from './palettes.ts'

export type Sidebar = 'views' | 'workflows' | 'terminal' | 'settings'
export type SettingsTab = 'vault' | 'writing' | 'appearance' | 'shortcuts' | 'machines' | 'mcp' | 'skill'
type CanvasOption = 'graph' | 'labels' | 'grid' | 'minimap'

interface ViewState extends Record<CanvasOption, boolean> {
  setCanvasOption: (key: CanvasOption, enabled: boolean) => void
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
  keybindings: KeybindingOverrides
  setKeybinding: (id: CommandId, combo: string) => void
  resetKeybinding: (id: CommandId) => void
  resetAllKeybindings: () => void
}

const wideLayout = typeof matchMedia === 'function' ? matchMedia('(min-width:800px)') : {matches: true}
const {theme, palette} = typeof document !== 'undefined' ? document.documentElement.dataset : {}

function canvasOption(key: CanvasOption) {
  try { return localStorage.getItem('wuwei.canvas.' + key) !== 'false' } catch { return true }
}

function readKeybindings(): KeybindingOverrides {
  try { return parseStoredKeybindings(localStorage.getItem(KEYBINDINGS_STORAGE_KEY)) } catch { return {} }
}

function saveKeybindings(next: KeybindingOverrides) {
  try { localStorage.setItem(KEYBINDINGS_STORAGE_KEY, JSON.stringify(next)) } catch {}
}

export const useView = create<ViewState>(set => ({
  graph: canvasOption('graph'),
  labels: canvasOption('labels'),
  grid: canvasOption('grid'),
  minimap: canvasOption('minimap'),
  setCanvasOption: (key, enabled) => {
    try { localStorage.setItem('wuwei.canvas.' + key, String(enabled)) } catch {}
    set({[key]: enabled})
  },
  sidebar: null,
  setSidebar: sidebar => set({sidebar}),
  toggleSidebar: mode => set(state => ({sidebar: state.sidebar === mode ? null : mode})),
  closeDrawer: () => { if (!wideLayout.matches) set({sidebar: null}) },
  setSidebarWidth: sidebarWidth => set({sidebarWidth}),
  theme: theme === 'light' || theme === 'dark' ? theme : 'system',
  setTheme: theme => set({theme}),
  palette: parsePalette(palette),
  setPalette: palette => set({palette}),
  keybindings: readKeybindings(),
  setKeybinding: (id, rawCombo) => set(state => {
    const combo = normalizeCombo(rawCombo)
    const def = COMMAND_DEFS.find(d => d.id === id)
    const next: KeybindingOverrides = {...state.keybindings}
    // Clear any conflicting command bound to the exact same combo so one key maps cleanly to one command.
    if (combo) {
      for (const other of COMMAND_DEFS) {
        if (other.id !== id && resolveShortcut(other.id, next) === combo) {
          next[other.id] = ''
        }
      }
    }
    if (def && combo === def.defaultShortcut) delete next[id]
    else next[id] = combo
    saveKeybindings(next)
    return {keybindings: next}
  }),
  resetKeybinding: id => set(state => {
    const next: KeybindingOverrides = {...state.keybindings}
    delete next[id]
    saveKeybindings(next)
    return {keybindings: next}
  }),
  resetAllKeybindings: () => set(() => {
    saveKeybindings({})
    return {keybindings: {}}
  }),
}))
