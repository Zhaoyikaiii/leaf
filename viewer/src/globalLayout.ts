import {forceCenter, forceCollide, forceLink, forceManyBody, forceSimulation, type SimulationNodeDatum} from 'd3-force'
import {packSiblings} from 'd3-hierarchy'

export interface LayoutInput { count: number; ends: Int32Array }
export interface GlobalLayout { xy: Float32Array; degree: Uint32Array; bounds: [number, number, number, number] }
interface Particle extends SimulationNodeDatum { i: number; x: number; y: number }
interface Spring { source: Particle; target: Particle }
interface Component { nodes: Particle[]; links: Spring[]; r: number }

export function* layoutSteps({count, ends}: LayoutInput): Generator<void, GlobalLayout> {
  const degree = new Uint32Array(count), xy = new Float32Array(count * 2), parents = Int32Array.from({length: count}, (_, i) => i)
  const root = (i: number) => { while (i !== parents[i]) { parents[i] = parents[parents[i]]; i = parents[i] } return i }
  const pairs = new Set<number>()
  for (let i = 0; i < ends.length; i += 2) {
    const a = ends[i], b = ends[i + 1]; degree[a]++; degree[b]++
    if (a !== b) { parents[root(a)] = root(b); pairs.add(Math.min(a, b) * count + Math.max(a, b)) }
  }
  const nodes: Particle[] = Array.from({length: count}, (_, i) => ({i, x: 0, y: 0})), components = new Map<number, Component>()
  for (const p of nodes) {
    const id = root(p.i); let part = components.get(id)
    if (!part) components.set(id, (part = {nodes: [], links: [], r: 0}))
    part.nodes.push(p)
  }
  for (const key of pairs) { const a = Math.floor(key / count); components.get(root(a))!.links.push({source: nodes[a], target: nodes[key % count]}) }
  const clusters: Component[] = [], isolated: Particle[] = [], golden = Math.PI * (3 - Math.sqrt(5))
  for (const part of components.values()) {
    if (part.nodes.length === 1) { isolated.push(part.nodes[0]); continue }
    part.nodes.forEach((p, j) => { const r = Math.sqrt(j + 0.5) * 10; p.x = Math.cos(j * golden) * r; p.y = Math.sin(j * golden) * r })
    const sim = forceSimulation(part.nodes).stop()
      .force('link', forceLink<Particle, Spring>(part.links).distance(18))
      .force('repulsion', forceManyBody<Particle>().strength(-28).distanceMax(230).theta(1))
      .force('overlap', forceCollide<Particle>().radius((p) => 3.3 + Math.log1p(degree[p.i])))
      .force('center', forceCenter())
    for (let i = 0, ticks = part.nodes.length > 64 ? 125 : 50; i < ticks; i++) { sim.tick(); yield }
    for (const p of part.nodes) part.r = Math.max(part.r, Math.hypot(p.x, p.y))
    part.r += 14; clusters.push(part)
  }
  clusters.sort((a, b) => b.r - a.r)
  let radiusX = 1, radiusY = 1
  for (const c of packSiblings(clusters)) for (const p of c.nodes) { p.x += c.x; p.y += c.y; radiusX = Math.max(radiusX, Math.abs(p.x)); radiusY = Math.max(radiusY, Math.abs(p.y)) }
  if (isolated.length) {
    const gap = 10, occupied = new Map<string, Particle[]>()
    const occupy = (p: Particle) => { const k = Math.floor(p.x / gap) + ',' + Math.floor(p.y / gap), b = occupied.get(k); b ? b.push(p) : occupied.set(k, [p]) }
    const clear = (x: number, y: number) => {
      const col = Math.floor(x / gap), row = Math.floor(y / gap)
      for (let a = col - 1; a <= col + 1; a++) for (let b = row - 1; b <= row + 1; b++)
        if (occupied.get(a + ',' + b)?.some((p) => (p.x - x) ** 2 + (p.y - y) ** 2 < gap * gap)) return false
      return true
    }
    for (const c of clusters) for (const p of c.nodes) occupy(p)
    let seed = 128079753
    const random = () => { seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0; return seed / 4294967296 }
    radiusX = Math.hypot(radiusX * 1.02, gap * Math.sqrt(isolated.length) * 0.95)
    radiusY = Math.hypot(radiusY * 1.02, gap * Math.sqrt(isolated.length) * 0.85)
    for (const p of isolated) {
      for (let j = 0; ; j++) {
        const phi = random() * 2 * Math.PI, r = Math.sqrt(random()) * (1 + 0.03 * Math.floor(j / 32))
        p.x = r * radiusX * Math.cos(phi); p.y = r * radiusY * Math.sin(phi)
        if (clear(p.x, p.y)) break
      }
      occupy(p); if ((p.i & 63) === 0) yield
    }
  }
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity
  for (const p of nodes) { xy[p.i * 2] = p.x; xy[p.i * 2 + 1] = p.y; x0 = Math.min(x0, p.x); y0 = Math.min(y0, p.y); x1 = Math.max(x1, p.x); y1 = Math.max(y1, p.y) }
  return {xy, degree, bounds: count ? [x0, y0, x1, y1] : [0, 0, 0, 0]}
}
