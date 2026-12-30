import { shallowReactive } from 'vue'
import type { TaskOptions } from './api'
import type { SourceSelection } from './repositorySources'
import type { Column } from './pipelineTasks'
import type { Pipeline } from './stages'

export interface PipelineDraft {
  original: Pipeline
  columns: Column[]
  options: Record<string, TaskOptions>
  name: string
  source?: SourceSelection
  copied?: boolean
}

// Tab memory only. Drafts may include task parameters, never put them in
// URLs, browser storage or a history entry. A new session owns a fresh map.
let drafts = shallowReactive(new Map<string, PipelineDraft>())
type LeaveGuard = () => Promise<boolean>
let onLeave: LeaveGuard | undefined

export function protectPipeline(guard: LeaveGuard) {
  onLeave = guard
  return () => {
    if (onLeave === guard) onLeave = undefined
  }
}

export async function canLeavePipeline() {
  return onLeave ? onLeave() : true
}

export function clearPipelineDrafts() {
  drafts.clear()
  drafts = shallowReactive(new Map())
  onLeave = undefined
}

export function projectDrafts(user: string | undefined, project: string) {
  const entries = drafts
  const key = (id: string) => JSON.stringify([user, project, id])
  return {
    read(id: string) {
      return user ? entries.get(key(id)) : undefined
    },
    keep(draft: PipelineDraft) {
      if (!user || entries !== drafts) return
      entries.set(key(draft.original.id), draft)
    },
    discard(id: string) {
      entries.delete(key(id))
    },
  }
}
