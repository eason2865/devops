import type { TaskOptions } from './api'
import type { Column } from './pipelineTasks'
import { taskType } from './stages'

export const maxInputs = 8
export function archiveProducer(id: string, stages: string[]) {
  return id === 'build' || (id === 'test' && !stages.includes('build'))
}
export function producesFile(id: string) {
  return ['shell', 'python', 'node', 'build', 'test'].includes(taskType(id))
}
export function acceptsFiles(id: string) {
  return producesFile(id) || ['gotest', 'nodetest'].includes(taskType(id))
}

// A phase is a barrier. Within it only the consumer's own lane is ordered.
export function upstreamFiles(columns: Column[], consumer: string) {
  const sources: string[] = []
  if (!acceptsFiles(consumer)) return sources
  for (const { branches } of columns) {
    for (const lane of branches) {
      const at = lane.indexOf(consumer)
      if (at >= 0) return sources.concat(lane.slice(0, at).filter(producesFile))
    }
    sources.push(...branches.flat().filter(producesFile))
  }
  return []
}

export function consumersOf(id: string, options: Record<string, TaskOptions>) {
  return Object.keys(options).filter((key) => options[key].inputs?.includes(id))
}

export function inputConflict(columns: Column[], options: Record<string, TaskOptions>) {
  for (const [consumer, { inputs }] of Object.entries(options)) {
    if (!inputs?.length) continue
    const allowed = upstreamFiles(columns, consumer)
    const source = inputs.find(
      (id, i) => i >= maxInputs || inputs.indexOf(id) !== i || !allowed.includes(id),
    )
    if (source !== undefined) return { source, consumer }
  }
}
