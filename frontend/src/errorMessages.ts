export const variablesConflict =
  '项目变量与任务参数合并后超出限额。每个任务最多 16 个参数，整条流水线的任务配置最多 64 KiB。请减少参数或缩短变量值后重试。'

export const staleBatch = '前序批次已重新部署，请重新申请发布'
export const protectedTarget = '此发布通道已有受限环境，请选择命名的 CD 流水线'
export const actionErrors: Record<string, string> = {
  variables_conflict: variablesConflict,
  ci_access_changed: '权限已变更，请核对最新名单后再保存。',
  invalid_ci_members: '有成员已失效或缺少相应项目权限，请核对名单后再保存。',
  cd_access_changed: '权限已变更，请核对最新名单后再保存。',
  invalid_cd_members: '有成员已失效或缺少相应项目权限，请核对名单后再保存。',
  cd_edit_forbidden: '你不在编辑名单中，请联系项目维护者。',
  cd_request_forbidden: '你不在申请名单中，请联系项目维护者。',
  ci_run_forbidden: '你不在运行名单中，请联系项目维护者。',
  ci_edit_forbidden: '你不在编辑名单中，请联系项目维护者。',
}

export const errorMessages: Record<string, string> = {
  流水线不存在或不可见: 'Pipeline not found or inaccessible.',
  [actionErrors.ci_access_changed]: 'Access changed. Review the current list before saving.',
  [actionErrors.invalid_ci_members]:
    'A member is unavailable or lacks the required project permission. Check the list before saving.',
  [actionErrors.cd_request_forbidden]:
    'You are not on the request list. Contact a project maintainer.',
  [actionErrors.ci_run_forbidden]: 'You are not on the run list. Contact a project maintainer.',
  [actionErrors.ci_edit_forbidden]: 'You are not on the edit list. Contact a project maintainer.',
  [variablesConflict]:
    'Merged project variables and task parameters exceed the limit of 16 parameters per task or 64 KiB of task settings per pipeline. Remove parameters or shorten values and retry.',
  请检查构建搜索条件: 'Check the build filters.',
  请检查审计搜索条件: 'Check the audit filters.',
  请检查令牌搜索条件: 'Check the token filters.',
  '请检查项目名称、构建开关和设置版本':
    'Check the project name, build access and settings version.',
  '项目设置已变更，请刷新后重试': 'Settings changed. Refresh the project and try again.',
  项目已暂停新构建: 'New builds are paused for this project.',
  构建模板或来源与项目绑定不一致: 'The project source or template has changed.',
  运行器任务已超时: 'The runner timed out.',
  原始构建模板已不可用: 'The original build template is unavailable.',
  接口不存在: 'Endpoint not found.',
  该接口不允许令牌访问: 'This endpoint does not allow token authentication.',
  '本次构建的分支或标签已变更，请重新探测仓库并选择版本':
    'A branch or tag changed. Refresh remote refs and select the revision again.',
  'Git 连接器不可用，请检查 Worker 配置':
    'Git connector unavailable. Check the worker configuration.',
  '仓库未获 Git 连接器授权': 'The Git connector has not authorized this repository.',
  '源码归档超过 32 MiB': 'The source archive exceeds 32 MiB.',
  源码归档包含不支持的文件或保留路径:
    'The source archive contains unsupported files or reserved paths.',
  '拉取源码失败，请检查仓库连接后重试':
    'Failed to fetch sources. Check the repository connection and retry.',
  当前开发者权限或项目绑定已失效: 'The project binding or build permission has changed.',
  '流水线快照已失效，请检查配置后重新构建':
    'The saved pipeline is invalid. Check the configuration and start a new build.',
  '请输入 1 至 64 个字符的用户名称': 'Enter a name of 1 to 64 characters.',
  该用户名称已被使用: 'This user name is already in use.',
  只能重置已启用的托管用户凭据: 'Only active managed accounts can be reset.',
  角色名称已存在: 'This role name is already in use.',
  角色不可编辑或已变更: 'This role is read-only or has changed.',
  请先指定另一位有效的项目维护者: 'Assign another active maintainer first.',
  '请检查角色名、权限及依赖项': 'Check the role name, permissions and dependencies.',
  该规则已存在: 'This rule already exists.',
  接口规则不存在: 'Rule not found.',

  请检查审批方式并选择具有审批权限的项目成员:
    'Check the approval policy and choose project members with approval permission.',
  '指定审批人不可用，请检查环境审批设置及成员权限':
    'Designated approvers are unavailable. Check environment settings and member permissions.',
  你不是该申请的指定审批人: 'You are not a designated approver for this request.',
  '当前审批级别不由你审核，请刷新后查看进度':
    'You are not assigned to the current approval level. Refresh to see progress.',
  '你已审核此申请，请刷新': 'You have already reviewed this request. Refresh to see its status.',
  请先完成发布计划审批和前序批次部署:
    'Complete all approvals and deploy earlier waves before starting this wave.',
  '请检查计划名称、批次和服务，每条 CD 和每个环境只能选择一次':
    'Check the name, waves and services. Each CD pipeline and destination can be selected only once.',
  '后续批次的部署窗口早于前序批次，请调整时间':
    'A deployment window closes before an earlier wave opens. Adjust the window times.',
  [staleBatch]: 'An earlier wave was redeployed. Submit a new release request.',
  [protectedTarget]:
    'This channel has a restricted environment. Choose a CD pipeline bound to the environment.',
  '同一部署目标已有启用的环境，请先停用重复环境再设置发布或审批限制':
    'An active environment already uses this deployment target. Disable the duplicate before restricting publishers or approvers.',
  '请检查发布人名单，至少一人能申请且一人能部署':
    'Check that at least one publisher can request and at least one can deploy.',
  你不是该环境当前有权限的发布人: 'You are not authorized to publish to this environment.',
  '环境发布人不可用，请检查名单及项目权限':
    'Publishers are unavailable. Check the list and project permissions.',
  '所有可申请的发布人均为必签人，请调整发布或审批名单':
    'All requesters are required approvers. Change the publisher or approver list.',
  缺少发布或审批权限: 'Publisher or approver access is required.',
  外部镜像许可已失效或与发布目标不匹配:
    'The image permit has expired, was revoked or does not match this destination.',
  '请检查制品来源、目标环境和发布理由': 'Check the artifact source, destination and reason.',
  该制品在此环境已有待审批计划:
    'A pending request already exists for this artifact and destination.',
  发布视图无效: 'Invalid release view.',
  '请检查部署窗口的起止时间、时区和有效范围':
    'Check the deployment window start, end, time zone and allowed range.',
  部署窗口尚未开启: 'The deployment window has not opened yet.',
  '部署窗口已结束，请重新申请发布':
    'The deployment window has closed. Submit a new release request.',
  请使用已领取本次预发布制品的账号上报:
    'Report using the account that fetched this staging artifact.',
  '请检查构建、目标环境和发布理由': 'Check the build, target and reason.',
  未找到可发布的成功构建: 'The successful build could not be found.',
  构建视图无效: 'Invalid build view.',
  '编译包已进入清理流程，无法发布，请重新构建':
    'This build bundle has expired. Rebuild before requesting a release.',
  '该制品尚未复检，请先在质量报告中完成复检':
    'This artifact has not been checked. Run a check in Quality reports first.',
  '该制品最近一次复检未通过，请查看质量报告':
    'The latest artifact check failed. See Quality reports for details.',
  该构建在此环境已有待审批计划: 'This build already has a pending request for that target.',
  请检查审批结论和审批意见: 'Choose a decision and enter a review note.',
  发布计划不存在或不可见: 'Release plan not found or inaccessible.',
  不能审批本人提交的计划: 'You cannot review your own request.',
  '计划已审批，请刷新': 'The request has already been reviewed. Refresh the list.',
  '申请已结束，请刷新': 'This request is closed. Refresh the list.',
  '审批权限正在变更，请刷新后重试': 'Approval permissions are changing. Refresh and try again.',
  '发布申请正在变更，请刷新后重试': 'This request is changing. Refresh and try again.',
  仅申请人可撤回发布申请: 'Only the requester can withdraw a release request.',
  '撤回理由须为 1 至 500 个字符': 'Enter a withdrawal reason between 1 and 500 characters.',
  '审批时限须为 1 至 43200 的整数分钟': 'Enter a whole number of minutes between 1 and 43,200.',
  未找到已批准的预发布制品: 'No approved staging artifact was found.',
  // Session and request handling
  仅限本机访问: 'Access is limited to this machine.',
  请求来源无效: 'The request origin is invalid.',
  '请求失败，请根据请求编号排查': 'The request failed. Use the request ID to investigate.',
  资源编号格式无效: 'The resource ID is invalid.',
  请先登录: 'Sign in to continue.',
  请提供幂等键: 'Provide an idempotency key.',
  请求过大或无法读取: 'The request body is too large or could not be read.',
  同一请求键的内容已改变: 'This idempotency key was used for a different request.',
  需要平台管理权限: 'This action requires platform administrator access.',
  无法复核请求权限: 'We could not verify your permissions for this request.',
  操作权限已变更: 'Your permissions for this action have changed.',
  请检查请求字段与格式: 'Check the request fields and format.',
  账号无效: 'The account is invalid.',
  账号不可用: 'This account is unavailable.',
  登录令牌无效: 'The sign-in token is invalid.',

  // Projects and membership
  分页游标无效: 'The pagination cursor is invalid.',
  分页条数超出范围: 'The page size is outside the allowed range.',
  '每页数量须为 1 到 100': 'Choose a page size between 1 and 100.',
  项目编号无效: 'The project ID is invalid.',
  项目不存在或不可见: 'The project does not exist or you do not have access.',
  仅平台管理员可创建项目: 'Only platform administrators can create projects.',
  请检查项目标识和名称: 'Check the project slug and name.',
  不能指定本人为首位维护者: 'You cannot assign yourself as the first maintainer.',
  项目标识已存在: 'This project slug is already in use.',
  请选择有效账号: 'Select a valid account.',
  仅平台管理员可查询首位维护者: 'Only platform administrators can search for the first maintainer.',
  请输入账号显示名: 'Enter the account display name.',
  仅项目维护者可管理成员: 'Only project maintainers can manage members.',
  请选择有效且不重复的角色: 'Select valid roles without duplicates.',
  该账号已是项目成员: 'This account is already a project member.',
  请提供成员版本: 'Provide the membership version.',
  成员版本格式无效: 'The membership version format is invalid.',
  成员不存在或不可见: 'The member does not exist or you do not have access.',
  不能修改或移除本人: 'You cannot change your own roles or remove yourself.',
  '成员已变更，请刷新后重试': 'The membership has changed. Refresh and try again.',

  // Build actions and downloads
  需要项目开发者角色: 'This action requires the project developer role.',
  测试报告不存在或不可见: 'The test report does not exist or you do not have access.',
  运行不存在或不可见: 'The run does not exist or you do not have access.',
  '请填写 1 到 500 字的操作原因': 'Enter a reason between 1 and 500 characters.',
  运行尚未结束或原始构建输入已不可用:
    'The run is still in progress or its original inputs are unavailable.',
  只能取消自己发起的运行: 'You can only cancel runs you started.',
  '运行已结束，无法取消': 'This run has finished and cannot be canceled.',
  制品不存在或不可见: 'The artifact does not exist or you do not have access.',

  // Worker failures only. Cancellation and rerun reasons are user input.
  派发前开发者权限已失效: 'The developer lost access before the build started.',
  '本地构建连续中断，已停止重试':
    'The local build was interrupted repeatedly. Retries have stopped.',
  站点构建或归档校验失败: 'The site build or archive validation failed.',

  // Client-side fallback messages
  '请求超时，请稍后重试。': 'The request timed out. Try again later.',
  '网络连接失败，请确认服务可用后重试。':
    'The connection failed. Check that the service is available and try again.',
  '登录已失效，请重新登录。': 'Your session has expired. Sign in again.',
  '当前账号没有操作权限。': 'Your account does not have permission to perform this action.',
  '请求的资源不存在或不可见。': 'The requested resource does not exist or you do not have access.',
  '数据已变化，请刷新后重新确认。': 'The data has changed. Refresh and review it again.',
  '请求过于频繁，请稍后再试。': 'Too many requests. Try again later.',
  '服务暂不可用，请稍后重试。': 'The service is temporarily unavailable. Try again later.',
  '请求失败，请检查服务状态。': 'The request failed. Check the service status.',
  '服务响应格式异常，请检查接口地址。': 'Unexpected response format. Check the API URL.',
  '列表响应格式异常，请检查接口地址。': 'Unexpected list response format. Check the API URL.',

  // Component messages
  '请输入登录令牌。': 'Enter your sign-in token.',
  '令牌无效或已失效，请重新获取登录令牌。':
    'The token is invalid or expired. Get a new sign-in token.',
  '登录失败，请稍后重试。': 'Sign-in failed. Try again later.',
  项目不可访问: 'Project unavailable',
  '项目可能已移除或访问权限已变更。':
    'The project may have been removed or your access may have changed.',
  '没有可选账号，请更换关键词。': 'No matching accounts. Try a different search.',
  不能修改本人权限: 'You cannot change your own permissions.',
  '请核对最新成员列表。': 'Review the latest member list.',
  ' 请核对最新成员列表。': ' Review the latest member list.',
  '没有可用的构建模板或来源。': 'No build template or source is available.',
  '构建状态或权限已变化，本次操作已不可用。请关闭后查看最新记录。':
    'The build status or your permissions have changed. Close this dialog and review the latest run.',
}
