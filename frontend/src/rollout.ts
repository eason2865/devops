import { label } from './navigation'

export type RolloutStrategy = 'canary' | 'rolling'

// Production records created before strategy selection used canary releases.
export function rolloutLabel(strategy?: RolloutStrategy) {
  return strategy === 'rolling' ? label('滚动升级|Rolling update') : label('金丝雀发布|Canary')
}
