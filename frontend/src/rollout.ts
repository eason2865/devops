import { label } from './navigation'

export type RolloutStrategy = 'canary' | 'rolling' | 'helm'

export interface HelmConfig {
  release: string
  chart: string
  version: string
  image_key: string
  chart_digest: string
  values_digest: string
}

// Production records created before strategy selection used canary releases.
export function rolloutLabel(strategy?: RolloutStrategy) {
  if (strategy === 'helm') return label('Helm 升级|Helm upgrade')
  return strategy === 'rolling' ? label('滚动升级|Rolling update') : label('金丝雀发布|Canary')
}

export function helmDraft(config?: HelmConfig): HelmConfig {
  return {
    release: config?.release ?? '',
    chart: config?.chart ?? '',
    version: config?.version ?? '',
    image_key: config?.image_key ?? '',
    chart_digest: config?.chart_digest ?? '',
    values_digest: config?.values_digest ?? '',
  }
}

const semver =
  /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/

export function validHelmField(key: keyof HelmConfig, value: string) {
  if (typeof value !== 'string') return false
  switch (key) {
    case 'release':
    case 'chart':
      return (
        value.length <= (key === 'release' ? 53 : 63) &&
        /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(value)
      )
    case 'version': {
      const match = semver.exec(value)
      return !!match && !match[4]?.split('.').some((part) => /^0[0-9]+$/.test(part))
    }
    case 'image_key':
      return (
        value.length <= 128 && /^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*$/.test(value)
      )
    default:
      return /^sha256:[a-f0-9]{64}$/.test(value)
  }
}

const keys = Object.keys(helmDraft()) as (keyof HelmConfig)[]
export function validHelm(config?: HelmConfig): config is HelmConfig {
  return !!config && keys.every((key) => validHelmField(key, config[key]))
}

export function helmSummary(config?: HelmConfig) {
  if (!validHelm(config))
    return label(
      'Helm 配置不完整，请刷新后核对。|Incomplete Helm configuration. Refresh and verify before continuing.',
    )
  return [
    'Release · ' + config.release,
    'Chart · ' + config.chart + ' @ ' + config.version,
    label('镜像键|Image key') + ' · ' + config.image_key,
    'Chart · ' + config.chart_digest,
    'Values · ' + config.values_digest,
  ].join('\n')
}
