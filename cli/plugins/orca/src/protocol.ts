export type Item = { id: string; path: string; title: string }
export type Pages = { page: number; pages: number }
export type Group = Pages & { total: number; items: Item[] }
type Body = Pages & { text: string }

export type ViewRequest = {
  approval?: string
  evidence?: string
  pendingPage?: number
  readyPage?: number
  evidencePage?: number
  bodyPage?: number
  recordPage?: number
}
export type Review = Item & {
  task: Item
  decision: string
  revision: string
  body: Body
  evidence: Group
  record: (Item & { producer?: string; result?: string; summary: string; body: Body }) | null
}
export type View = { pending: Group; ready: Group; review: Review | null }

declare module 'orca' {
  interface PluginRequests {
    'approval.view': { input: ViewRequest; output: View }
    'approval.accept': { input: { approval: string; revision: string }; output: { saved: boolean } }
  }
}
