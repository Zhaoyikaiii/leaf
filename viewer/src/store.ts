import {create} from 'zustand'
import {
  COMMAND_DEFS, DEFAULT_LEADER_KEY, KEYBINDINGS_STORAGE_KEY, LEADER_STORAGE_KEY,
  findShortcutConflict, normalizeSequence, parseLeaderKey, parseStoredKeybindings,
  type CommandId, type KeybindingOverrides, type LeaderKey,
} from './commands.ts'
import type {FindDirection} from './noteFind.ts'
import {parsePalette, type Palette, type Theme} from './palettes.ts'

export type Sidebar = 'views' | 'workflows' | 'terminal' | 'settings'
export type SettingsTab = 'vault' | 'writing' | 'appearance' | 'shortcuts' | 'machines' | 'mcp' | 'skill'
type CanvasOption = 'graph' | 'labels' | 'grid' | 'minimap'

export interface NoteFindState {
  path: string
  direction: FindDirection
  seq: number
  step?: {delta: 1 | -1; seq: number}
}

export type NoteMotionKind =
  | 'scrollDown'
  | 'scrollUp'
  | 'halfPageDown'
  | 'halfPageUp'
  | 'scrollTop'
  | 'scrollBottom'
  | 'prevHeading'
  | 'nextHeading'
  | 'toggleSource'

export interface NoteMotionState {
  path: string
  kind: NoteMotionKind
  seq: number
}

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
  leaderKey: LeaderKey
  setLeaderKey: (leader: LeaderKey) => void
  keybindings: KeybindingOverrides
  setKeybinding: (id: CommandId, combo: string) => void
  resetKeybinding: (id: CommandId) => void
  resetAllKeybindings: () => void
  noteFind: NoteFindState | null
  openNoteFind: (path: string, direction: FindDirection) => void
  stepNoteFind: (delta: 1 | -1) => void
  closeNoteFind: () => void
  noteMotion: NoteMotionState | null
  dispatchNoteMotion: (path: string, kind: NoteMotionKind) => void
}

const wideLayout = typeof matchMedia === 'function' ? matchMedia('(min-width:800px)') : {matches: true}
const {theme, palette} = typeof document !== 'undefined' ? document.documentElement.dataset : {}

function canvasOption(key: CanvasOption) {
  try { return localStorage.getItem('wuwei.canvas.' + key) !== 'false' } catch { return true }
}

function readLeaderKey(): LeaderKey {
  try { return parseLeaderKey(localStorage.getItem(LEADER_STORAGE_KEY)) } catch { return DEFAULT_LEADER_KEY }
}

function saveLeaderKey(leader: LeaderKey) {
  try { localStorage.setItem(LEADER_STORAGE_KEY, leader) } catch {}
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
  leaderKey: readLeaderKey(),
  setLeaderKey: leaderKey => set(() => {
    saveLeaderKey(leaderKey)
    return {leaderKey}
  }),
  keybindings: readKeybindings(),
  setKeybinding: (id, rawSeq) => set(state => {
    const seq = normalizeSequence(rawSeq)
    const def = COMMAND_DEFS.find(d => d.id === id)
    const next: KeybindingOverrides = {...state.keybindings}
    // Clear any conflicting command sharing a prefix with this sequence.
    if (seq) {
      let conflict = findShortcutConflict(seq, id, next, state.leaderKey)
      while (conflict) {
        next[conflict] = ''
        conflict = findShortcutConflict(seq, id, next, state.leaderKey)
      }
    }
    if (def && seq === def.defaultShortcut) delete next[id]
    else next[id] = seq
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
  noteFind: null,
  openNoteFind: (path, direction) => set(state => ({
    noteFind: {path, direction, seq: (state.noteFind?.seq || 0) + 1},
  })),
  stepNoteFind: delta => set(state => (state.noteFind ? {
    noteFind: {
      ...state.noteFind,
      step: {delta, seq: (state.noteFind.step?.seq || 0) + 1},
    },
  } : state)),
  closeNoteFind: () => set({noteFind: null}),
  noteMotion: null,
  dispatchNoteMotion: (path, kind) => set(state => ({
    noteMotion: {path, kind, seq: (state.noteMotion?.seq || 0) + 1},
  })),
}))
