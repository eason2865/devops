import { permits, principalName, type Principal, type Project } from './api'
import { approvalBlock } from './approval'
import { approvalFields, type ApprovalDraft } from './approvalDraft'
import { label } from './navigation'

export interface PublisherPolicy {
  publishers?: Principal[]
}

// Capabilities are returned by the member picker, never by a saved snapshot.
export interface Publisher extends Principal {
  can_request?: boolean
  can_deploy?: boolean
}
export interface PublisherDraft {
  restricted: boolean
  people: Publisher[]
}

export function publisherDraft(policy?: PublisherPolicy): PublisherDraft {
  return {
    restricted: !!policy?.publishers?.length,
    people: [...(policy?.publishers ?? [])],
  }
}

export function publisherLabel(person: Publisher) {
  const name = principalName(person)
  if (person.can_request && person.can_deploy)
    return name + label(' · 可申请和部署| · Request and deploy')
  if (person.can_request) return name + label(' · 可申请| · Request only')
  if (person.can_deploy) return name + label(' · 可部署| · Deploy only')
  return name
}

export function publisherDraftIssue(draft: PublisherDraft, review: ApprovalDraft) {
  if (!draft.restricted) return ''
  const members = draft.people
  if (!members.length) return label('请选择至少一名发布人。|Choose at least one publisher.')
  if (members.length > 20 || new Set(members.map((person) => person.id)).size !== members.length)
    return label('最多选择 20 名不同的发布人。|Choose up to 20 distinct publishers.')
  if (members.some((person) => person.can_request === undefined || person.can_deploy === undefined))
    return ''
  const requesters = members.filter((person) => person.can_request)
  if (!requesters.length)
    return label('请添加一名可申请发布的成员。|Add a member who can request releases.')
  if (!members.some((person) => person.can_deploy))
    return label('请添加一名可部署的成员。|Add a member who can deploy.')
  const policy = {
    ...approvalFields(review),
    approvers:
      review.mode === 'sequential' ? review.levels.flatMap((level) => level.people) : review.people,
  }
  if (requesters.every((person) => approvalBlock(policy, person.id)))
    return label(
      '所有可申请的发布人均为必签人，请调整发布或审批名单。|All requesters are required approvers. Change the publisher or approver list.',
    )
  return ''
}

export function publisherFields(draft: PublisherDraft, saved: PublisherPolicy & { id: string }) {
  const ids = draft.restricted ? draft.people.map((person) => person.id) : []
  const existing = saved.publishers ?? []
  if (
    saved.id &&
    existing.length === ids.length &&
    existing.every((person) => ids.includes(person.id))
  )
    return {}
  return { publisher_ids: ids }
}

export function publisherIssue(policy: PublisherPolicy | undefined, id: string, project: Project) {
  if (!policy?.publishers?.length) return ''
  if (!policy.publishers.some((person) => person.id === id))
    return label(
      '你不在该环境的指定发布人名单中。请联系项目维护者。|You are not a designated publisher for this environment. Contact a project maintainer.',
    )
  return project.explicit_member === false
    ? label(
        '你仍在发布人名单中，请重新加入项目后再发布。|You are still listed as a publisher. Rejoin the project before publishing.',
      )
    : ''
}

export function publisherDownloadIssue(policy: PublisherPolicy, id: string, project: Project) {
  if (!policy.publishers?.length) return ''
  const issue = publisherIssue(policy, id, project)
  if (issue) return issue
  if (!permits(project, 'release.download') || !permits(project, 'deployments.report'))
    return label(
      '领取受限制品需要预发布制品下载和部署上报权限。|This environment requires both staging download and deployment reporting permissions.',
    )
  return ''
}
