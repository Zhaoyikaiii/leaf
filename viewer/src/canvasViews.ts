import type {Camera, Geometry, Projection} from './graphDrawing'
import type {GlobalLayout} from './globalLayout'
import type {GlobalData} from './globalTypes'
import type {Group} from './groupState'

type Jump = Group['walk']['jump']
type Cameras = {cam: Camera; home: Camera | null}
type Layer = 'global' | 'filtered' | 'local'
export interface Drawing { graph: Geometry; edges: GlobalData['edges']; result: GlobalLayout }
export interface View extends Cameras { p: Projection; moved: Set<number>; lastJump: Jump; pinned: number; docked: number }
type Scene = {drawing: Drawing; view?: View}

const same = <T>(a: T[], b: T[]) => a === b || (a.length === b.length && a.every((v, i) => v === b[i]))
const copy = ({x, y, zoom}: Camera) => ({x, y, zoom})
const valid = (c: Camera) => c && Number.isFinite(c.x) && Number.isFinite(c.y) && Number.isFinite(c.zoom) && c.zoom >= 0.015 && c.zoom <= 24

export class CanvasViews {
  private scenes = new Map<string, Partial<Record<Layer, Scene>>>()
  private cameras = new Map<string, Cameras>()
  private startup = new Map<string, Jump>()

  constructor(groups: Group[], raw?: string | null) {
    if (!raw) return
    try {
      const saved = JSON.parse(raw)
      for (const {id, walk} of groups) {
        const entry = saved?.[id]
        if (valid(entry?.cam) && (entry.home === null || valid(entry.home))) {
          this.remember(id, entry.cam, entry.home); this.startup.set(id, walk.jump)
        }
      }
    } catch {}
  }
  find(nodes: GlobalData['nodes'], edges: GlobalData['edges']) {
    for (const layers of this.scenes.values())
      for (const {drawing} of Object.values(layers))
        if (same(drawing.graph.nodes, nodes) && same(drawing.edges, edges)) return drawing
    return undefined
  }
  enter(id: string, layer: Layer, drawing: Drawing): Scene {
    const layers = this.scenes.get(id) || {}
    if (layers[layer]?.drawing === drawing) return layers[layer]!
    this.scenes.set(id, layers); return (layers[layer] = {drawing})
  }
  camera(id: string) { return this.cameras.get(id)?.cam }
  resume(id: string) {
    if (!this.startup.has(id)) return
    const lastJump = this.startup.get(id)!; this.startup.delete(id)
    return {...this.cameras.get(id)!, lastJump}
  }
  remember(id: string, cam: Camera, home: Camera | null) { this.cameras.set(id, {cam: copy(cam), home: home && copy(home)}) }
  invalidate(groups: Group[]) {
    this.scenes.clear(); this.startup.clear()
    for (const {id, walk} of groups) if (this.cameras.has(id)) this.startup.set(id, walk.jump)
  }
  prune(groups: Group[]) {
    const keep = new Set(groups.map((g) => g.id))
    for (const map of [this.scenes, this.cameras, this.startup]) for (const id of map.keys()) if (!keep.has(id)) map.delete(id)
  }
  serialize() { return JSON.stringify(Object.fromEntries(this.cameras)) }
}
