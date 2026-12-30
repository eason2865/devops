import { label } from './navigation'
import type { TemplateKind } from './stages'
export type Revision = { ref: string; commit: string }
export type RuntimeSources = Revision & {
  repository_id: string
  extra_sources: (Revision & { repository_id: string; alias: string })[]
}
export type RepositoryBinding = RuntimeSources & { archive_sha: string }
export type SourceSelection = RuntimeSources & { version: string }
export type Settings = { name: string; url: string; kind: TemplateKind; enabled: boolean }
export type Repository = Settings &
  Revision & {
    id: string
    version: string
    active: boolean
    state: 'idle' | 'pending' | 'succeeded' | 'failed'
    operation: '' | 'probe' | 'sync'
    error: string
    ref_count: number
    refs: Revision[]
  }
export const failures: Record<string, string> = {
  repository_conflict:
    '仓库名称或地址重复，或项目正在同步。|This name or URL is already in use, or a sync is in progress.',
  repository_changed:
    '仓库正在同步或已变更，请刷新后重试。|The repository changed or is syncing. Refresh and retry.',
  repository_active:
    '仓库已被引用，请先解除相关绑定。|Remove existing bindings before editing this repository.',
  repository_limit:
    '每个项目最多 64 个远程仓库。|Each project supports up to 64 remote repositories.',
  invalid_repository:
    '请检查仓库名称、HTTPS 地址和构建类型。|Check the repository name, HTTPS URL and build template.',
  connector_unavailable:
    'Git 连接器不可用，请检查连接器状态。|Git connector unavailable. Check the connector.',
  repository_not_allowed:
    '请确认连接器已为此项目授权该仓库地址。|Authorize this repository URL for this project on the connector.',
  ref_changed:
    '远程版本已变更，请重新测试连接，再选择版本。|The revision changed. Test the connection again and reselect the revision.',
  connection_failed:
    '连接失败，请检查仓库地址和连接器凭据。|Check the repository URL and connector credentials.',
  too_many_refs:
    '分支和标签合计最多 2000 条，引用列表不得超过 1 MiB。请清理后重新测试连接。|Up to 2,000 branches and tags combined, with a 1 MiB limit on the reference list. Reduce the list and test again.',
  source_too_large:
    '源码包过大，请缩减仓库内容。|Source archive too large. Reduce the repository size.',
  source_changed:
    '当前源码已变更，请刷新后重新确认。|The source changed. Refresh and confirm again.',
  permission_revoked:
    '授权已撤销，请联系项目维护者。|Access revoked. Contact a project maintainer.',
  operation_timeout:
    '操作超时，请检查连接器后重试。|Operation timed out. Check the connector and retry.',
  source_required:
    '请先在流水线中完成独立源码绑定。|Complete the initial source sync in the pipeline first.',
  source_busy:
    '请等待项目中的构建完成后再同步。|Wait for active project builds to finish before syncing.',
  source_alias_missing:
    '任务使用了已移除的仓库别名，请先修改任务。|Update tasks that still reference the removed source alias.',
  invalid_archive:
    '不支持的归档文件或保留路径 .sources。|Unsupported archive entry or reserved .sources path.',
  pipeline_unavailable:
    '流水线不可用或主仓库类型不匹配。|Pipeline unavailable or primary template mismatch.',
  invalid_input: '请检查仓库、别名和提交。|Check repositories, aliases and commits.',
  extra_sources:
    '请在「配置多仓库」中管理主仓库和附加仓库。|Use Configure sources to manage all repositories together.',
}
export function issue(code: string) {
  return label(
    Object.hasOwn(failures, code)
      ? failures[code]
      : '操作失败，请检查 Git 连接器。|Operation failed. Check the Git connector.',
  )
}
export function refName(value: string) {
  return value.startsWith('refs/tags/')
    ? label('标签|Tag') + ' · ' + value.slice(10)
    : label('分支|Branch') + ' · ' + value.replace(/^refs\/heads\//, '')
}

// Only run snapshots are authoritative for historical refs. Never look up the current binding here.
export function sourceDescription(selection?: RuntimeSources, alias?: string) {
  const item = alias ? selection?.extra_sources?.find((entry) => entry.alias === alias) : selection
  return item?.ref ? '#' + item.repository_id + ' · ' + refName(item.ref) : ''
}
