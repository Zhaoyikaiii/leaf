import type {GlobalNode} from './globalTypes'

export function quickOpen(nodes: GlobalNode[], term: string, filter: string) {
  const phrase = term.toLowerCase().trim(), words = [...new Set(phrase.split(/\s+/))]
  if (words.length < 2 || words.length > 8) return []
  const groups: GlobalNode[][] = [[], [], []]
  for (const node of nodes) {
    if (filter && node.node_type !== filter) continue
    const title = node.title.toLowerCase()
    if (!words.some((w) => title.includes(w))) continue
    let group = 0
    if (!title.includes(phrase)) {
      group = 1
      const path = node.path.toLowerCase()
      if (!words.every((w) => title.includes(w) || path.includes(w))) continue
      if (!words.every((w) => title.includes(w))) group = 2
    }
    if (groups[group].length < 3) groups[group].push(node)
    if (groups[0].length === 3) break
  }
  return groups.flat().slice(0, 3)
}
