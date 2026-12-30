// One ordered navigation definition for the authenticated console.
export const groups: [string, string, Record<string, string>][] = [
  [
    'FolderKanban',
    '项目管理|Projects',
    {
      projects: '项目管理|Projects',
      home: '概览|Overview',
      repositories: '仓库管理|Repositories',
      variables: '项目变量|Variables',
      members: '成员管理|Members',
    },
  ],
  [
    'Workflow',
    '流水线|Pipelines',
    {
      pipelines: 'CI 流水线|CI pipelines',
      runs: '执行记录|Runs',
      artifacts: '构建制品|Build artifacts',
      reports: '质量报告|Quality reports',
    },
  ],
  [
    'Rocket',
    '发布中心|Releases',
    {
      cd_pipelines: 'CD 流水线|CD pipelines',
      environments: '环境配置|Environments',
      releases: '发布申请|Release requests',
      release_plans: '发布计划|Release plans',
      deployments: '部署记录|Deployments',
    },
  ],
  [
    'ClipboardCheck',
    '审批中心|Approvals',
    {
      inbox: '待我审批|Inbox',
      requests: '我的申请|Requests',
      history: '审批记录|History',
    },
  ],
  [
    'Server',
    '资源管理|Resources',
    {
      services: '服务状态|Service health',
      clusters: '集群管理|Clusters',
      vms: '虚拟机管理|Virtual machines',
    },
  ],
  [
    'Settings',
    '系统管理|System',
    {
      runtime: '平台服务|Platform services',
      users: '用户|Users',
      roles: '角色|Roles',
      permissions: '权限|Permissions',
      audit: '审计日志|Audit',
      system: 'OpenAPI白名单|OpenAPI allowlist',
    },
  ],
]
