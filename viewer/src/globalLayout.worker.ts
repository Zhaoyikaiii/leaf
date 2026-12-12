import { layoutSteps, type LayoutInput } from './globalLayout'

self.onmessage = (event: MessageEvent<LayoutInput>) => {
  try {
    const steps = layoutSteps(event.data)
    let result = steps.next()
    while (!result.done) result = steps.next()
    const layout = result.value
    postMessage({layout}, {transfer: [layout.xy.buffer, layout.degree.buffer]})
  } catch (error) {
    postMessage({error: error instanceof Error ? error.message : String(error)})
  }
}
