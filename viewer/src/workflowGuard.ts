import {tr} from './i18n.ts'

export function createWorkflowGuard(host: Window = window) {
  let dirty = false, revision = 0
  let declinedRoot: string | undefined
  const canDiscard = () => !dirty || host.confirm(tr('放弃未保存的工作流更改？'))
  function warnBeforeUnload(event: BeforeUnloadEvent) {
    event.preventDefault()
    event.returnValue = true
  }

  return {
    onDirtyChange(value: boolean) {
      revision++
      if (dirty === value) return
      dirty = value
      if (dirty) host.addEventListener('beforeunload', warnBeforeUnload)
      else {
        host.removeEventListener('beforeunload', warnBeforeUnload)
        declinedRoot = undefined
      }
    },
    canDiscard,
    get revision() { return revision },
    // A picker can be cancelled, fail, or outlive another edit. Its approval only
    // covers the draft the user saw. Polls can also discover another tab's switch.
    allowRootChange(root: string, approvedRevision?: number) {
      if (!dirty || approvedRevision === revision) return true
      if (declinedRoot === root) return false
      if (canDiscard()) return true
      declinedRoot = root
      return false
    },
  }
}
