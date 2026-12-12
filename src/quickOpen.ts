import type {GlobalNode} from './globalTypes'

// The palette can navigate the graph before a slower backend query returns.
// Require every term, with at least one in the title, so a folder match alone
// cannot crowd the list. Keep group order stable as the user types.
export function quickOpen(nodes: GlobalNode[], term: string, filter: string) {
  const phrase = term.toLowerCase().trim()
  const words = [...new Set(phrase.split(/\s+/))]
  if (words.length < 2 || words.length > 8) return []
  const groups: GlobalNode[][] = [[], [], []]
  for (const node of nodes) {
    if (filter && node.node_type !== filter) continue
    const title = node.title.toLowerCase()
    if (!words.some((word) => title.includes(word))) continue
    let group = 0
    if (!title.includes(phrase)) {
      group = 1
      const path = node.path.toLowerCase()
      if (!words.every((word) => title.includes(word) || path.includes(word))) continue
      if (!words.every((word) => title.includes(word))) group = 2
    }
    if (groups[group].length < 3) groups[group].push(node)
    if (groups[0].length === 3) break
  }
  return groups.flat().slice(0, 3)
}
