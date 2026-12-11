export interface GlobalNode {
  path: string
  title: string
}
export interface GlobalEdge {
  source: string
  target: string
  relation: string
}
export interface GlobalData {
  nodes: GlobalNode[]
  edges: GlobalEdge[]
}
