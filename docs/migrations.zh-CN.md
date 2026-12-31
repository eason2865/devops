# PostgreSQL 迁移与回退

`make init` 只准备数据库、凭据和迁移任务。`make up` 会先完成相同的迁移，再更新应用。日常镜像发布不会自动执行 SQL。涉及结构或权限变更时，先备份数据库、构建持久卷和凭据，再从本次发布对应的代码执行 `make init`。部署与应用回退步骤见[运维手册](operations.zh-CN.md)。

## 数据库连接

本机安装不设置 `DEVOPS_DB_HOST`，连接命名空间内的 `db`。使用外部 PostgreSQL 时，请预建独立的 `devops` 数据库，确保迁移账号 `postgres` 有建表、创建登录角色及授权所需权限。迁移 Job、API 和 Worker 须配置同一个 `DEVOPS_DB_HOST`。端口固定为 5432，主机名必须包含点和小写英文字母，标签可含数字和连字符。空值、IP 地址、连接串及带端口的地址会导致启动失败。

将可信 PostgreSQL CA 的 PEM 证书链存入 `devops-db-ca` ConfigMap 的 `ca.crt`，在上述三个工作负载中只读挂载为 `/run/devops-db/ca.crt`。服务器证书的 DNS 名称须与配置一致。外部连接强制 `verify-full`，校验失败时不会回退到明文或本机库。轮换 CA 时先合并新旧信任链并重启客户端，确认新证书可用后再移除原 CA 并再次重启。

迁移账号使用挂载的 `/run/secrets/db`，API 和 Worker 分别使用 `/run/secrets/api` 和 `/run/secrets/worker`。首次安装时，脚本使用后两个文件为 `devops_api` 和 `devops_worker` 设置密码。重复迁移不会重设密码。从已有数据库恢复时须同步还原角色和凭据。修改连接地址不会搬迁数据。

连接超时为 3 秒，应用启动时检查数据库迁移版本的总时限为 10 秒，迁移事务中单条 SQL 的执行时限为 90 秒。外部环境使用受信任的运维连接执行下文核验 SQL，跳过针对本机 `db-0` 的命令。

## 安装和升级

1. 操作机将 [SQL 目录](../backend/migrations/) 的所有 `*.sql` 与[安装脚本](../deploy/k8s/init.sh)一起放入 ConfigMap。迁移 Job 从同一个挂载版本复制文件到临时内存卷，按三位数字前缀排序，逐个计算 SHA-256。
2. 迁移使用 PostgreSQL 管理账号，在单个事务内取得咨询锁。锁等待上限为 5 秒，Job 总时限为 120 秒。并发任务在取锁后重新读取已安装版本。脚本、授权或历史校验失败会回滚整个事务。
3. 空库按顺序执行全部脚本，建立 API 与 Worker 的数据库角色，初始化四个身份。已部署的旧库应完整安装到 012 并保有 `schema_revision = 1`。初次接管时会验证 001 至 012 原始文件的固定校验值、关键列、触发器及授权依赖，将 001 至 011 记为 `adopted=true`。012 只调整历史流水线数据，接管时安全重跑一次。原安装器没有记录摘要，接管记录只能证明当前核验的基线，无法还原旧库过去实际执行的 SQL 字节。
4. 后续每次安装都比对 `schema_migrations` 中已执行脚本的版本、文件名、内容摘要和连续性，只执行新增脚本并重新核对授权。应用角色只有迁移记录的查询权限。表中时间是登记时间，接管的旧记录使用本次升级时间。
5. API 与 Worker 启动时都验证兼容版本和所需的完整迁移前缀。已应用的额外版本不会阻止兼容镜像启动。迁移记录核验覆盖发布文件历史，不能代替对人工 DDL、业务数据和备份的独立检查。

## 核验

`make init` 会输出本次 Job 名。以下命令只读，将示例中的名称替换为实际值。

```sh
kubectl --context docker-desktop -n devops get jobs
kubectl --context docker-desktop -n devops logs job/devops-migrate-xxxxx
kubectl --context docker-desktop -n devops exec db-0 -- psql -X -U postgres -d devops \
  -c 'SELECT version,filename,sha256,adopted,recorded_at FROM schema_migrations ORDER BY version'
```

在仓库根目录用 `shasum -a 256 backend/migrations/*.sql` 对照摘要。保留原始换行符。重复执行时不会新增历史记录，也不会重建账号。

## 新增迁移

- 只追加脚本，文件名采用 `NNN_description.sql`，从 001 起连续编号，描述由小写字母开头，只含小写字母、数字和下划线。不要编辑、重命名或删除已发布的文件。
- 使用能在事务中执行的普通 SQL，禁止自行提交事务、执行 psql 元命令或使用 `CREATE INDEX CONCURRENTLY`。索引构建可能阻塞写入，先在相近规模的备份副本演练并确认时限与维护窗口。
- 优先添加可选列、表或索引。在安装脚本的授权段列出角色所需的最小权限。若新程序依赖新增结构，同步更新安装脚本和[后端启动检查](../backend/internal/service/database.go)中的最低版本。先验证新旧镜像均可读写，再切换应用。

## 升级到 057

当前 API 和 Worker 要求至少 057。升级前暂停新构建、仓库同步和发布，等待队列排空，使用原版本备份并验证数据库与交付文件。停用旧版 API 及存量连接，按本机或[外部集群](cluster.zh-CN.md)流程完成迁移。先准备新版 Job 工具链镜像，再更新 Worker、Git 连接器、全部 API 副本、前端和操作机。确认 Worker 引用新镜像后再恢复触发器和发布。

- [057](../backend/migrations/057_cd_access.sql) 为具名 CD 增加独立的[编辑和申请名单](operations.zh-CN.md#cd-流水线权限)。现有流水线沿用项目权限，审批、部署和回执保留原快照。迁移并重新授权后，替换全部 API 实例、控制台和 Worker，再设置名单。旧标签页先保存草稿并刷新。
  - 对照原库，核对恢复校验中的 `restricted_edit_cd` 和 `restricted_request_cd`。两项分别统计 `cd_edit_policy` 和 `cd_request_policy` 中 `cardinality(member_ids)>0` 的行数。旧 API 不校验名单。任一名单非空时禁止降级到旧 API，恢复备份后需核对备份以来的授权变更。

- [056](../backend/migrations/056_ci_edit_policy.sql) 增加 [CI 编辑名单](pipeline.zh-CN.md#编辑权限)。保留原有编排、运行名单及历史构建，新增编辑名单默认为空。重新执行授权脚本，API 需要读取和写入 `ci_edit_policy`，Worker 无需访问。设置编辑名单前须替换全部旧 API 实例，旧实例不会限制编排修改和归档。
  - 将恢复校验的 `restricted_edit_ci` 与原库 `SELECT count(*) FROM ci_edit_policy WHERE cardinality(member_ids)>0` 比对，并单独核对 `restricted_ci`。名单非空时保留支持 056 的版本，优先向前修复。如需整套恢复，在重新开放写入前核对备份后的编排和授权变更。

- [055](../backend/migrations/055_ci_run_policy.sql) 增加 [CI 运行名单](pipeline.zh-CN.md#运行权限)。历史流水线沿用项目权限，构建快照不变。重新执行授权脚本，确保 API 能读取和写入 `ci_run_policy`，Worker 能读取。启用名单前先停用旧 Git 接收器、旧版 API 及 Worker，避免旧实例继续按项目权限触发或执行任务。
  - 核对恢复校验中的 `restricted_ci` 和原库 `SELECT count(*) FROM ci_run_policy WHERE cardinality(member_ids)>0`。名单非空时禁止降级到忽略名单的版本。先停写并排空构建，优先向前修复。需要整套恢复时核对备份之后的授权变更，在恢复触发器前逐条确认名单。

- [054](../backend/migrations/054_release_batches.sql) 新增[多服务发布计划](operations.zh-CN.md#多服务发布计划)及分批放行条件。`release_batch` 保存计划，`release_plan` 继续保存每个服务的申请。历史申请的批次字段为空，原有审批和准入继续有效。需要重跑授权脚本，为 API 增加计划表查询、插入和序列使用权限。旧 API 可能放行尚未轮到的制品或集群密文。启用前确保所有请求都已切到新版。
  - 回退前暂停申请与部署，执行 `SELECT count(*) FROM release_batch`。有记录时保留 054 及兼容应用，优先向前修复。确需回到旧版时，核对升级后的部署和未完成操作，从演练过的升级前备份整套恢复。不要删除计划或单独清空准入记录。

- [053](../backend/migrations/053_environment_publishers.sql) 给环境和申请增加[发布人名单](operations.zh-CN.md#环境发布人)。原有名单为空，原申请、审批票和已记录的准入继续有效。新策略只约束新申请。改动环境版本后，旧批准不能授权新的部署。先切走所有旧 API 实例及存量连接，确认线上所有副本都使用新版并刷新页面，再配置名单。旧 API 可能放行受限 ZIP 或生产配置密文。
  - 回退前分别执行 `SELECT count(*) FROM project_environment WHERE cardinality(publisher_ids)>0` 和 `SELECT count(*) FROM release_plan WHERE publishers<>'[]'`。任一结果非零就保留 053 及兼容的应用和操作机，优先向前修复。清空环境名单无法清除历史申请的限制。确需回到旧版时，先停写，核对占用、部署、回执和新写入，再从已验证的升级前备份恢复。

- [039](../backend/migrations/039_pipeline_branches.sql) 为默认 CI、命名 CI 和运行快照增加 `stage_branches`。原有记录仍按阶段内每个任务独占一条分支执行。旧 Job 工具链无法执行含串联任务的分支。升级时不要让旧 Worker 领取新编排的任务。
- [040](../backend/migrations/040_delivery_stages.sql) 为环境增加 `category`，已有环境以原部署通道为初始类型。命名 CD 新增有序的 `prerequisite_ids`，原环境保留为最终目标。已有 CD 默认没有前序环境。发布申请通过 `cd_path` 保存当次路径，旧申请保留原有单目标行为。数据库函数 `cd_can_promote` 逐级核对前序环境最近的成功操作。
- [041](../backend/migrations/041_pipeline_source_request.sql) 在命名 CI 中保留首次独立同步的仓库选择。已有流水线的来源保持不变。迁移后执行配套授权，Worker 发布快照时由触发器清空请求。首次绑定未成功时，数据库拒绝向该 CI 插入构建。回退应用前先完成待绑定的同步或归档对应 CI，再停用新建时选源入口，旧版看不到待重试配置。
- [042](../backend/migrations/042_retained_logs.sql) 为已完成日志回传的任务保留最多 128 KiB 的可读输出。历史尾部片段保持不变。日志与构建记录一起存储和删除，升级前请评估数据库和备份容量。
- [043](../backend/migrations/043_runtime_sources.sql) 增加本次临时构建的仓库引用、原绑定摘要和源码准备租约。现有记录保持原语义。请同步执行新版授权，以便 API 在取消时清理租约。数据库触发器禁止临时构建进入镜像登记、发布申请或重跑。旧 Worker 无法等待源码准备完成，启用前须确认所有旧副本均已退出。回退旧程序前停止临时构建并排空任务。
- [044](../backend/migrations/044_test_reports.sql) 按项目、构建、尝试和任务实例保存测试用例与统计。API 只读，Worker 只追加。旧任务不补录结果。升级后用一条 Node.js 或 Go 测试确认能看到用例，再恢复触发器。回退应用前排空构建，保留数据表。旧版 Worker 或旧版 Job 均不采集用例，依赖脚本报告判定时请让测试命令本身在失败时返回非零。

- [047](../backend/migrations/047_helm.sql) 新增命名生产 CD 的 Helm 配置与申请快照，沿用现有角色授权。升级前暂停申请、审批和操作机发布，迁移后更新全部 API、Worker、控制台与操作机工具，刷新已打开的页面。历史滚动升级和金丝雀记录保留原策略。存在 Helm 申请时须保留新版驱动、数据库、[本机操作日志与 Helm 历史](production.zh-CN.md#helm-升级)，降级前先恢复配套备份。
- [048](../backend/migrations/048_resource_probes.sql) 增加 `resource_probe` 表，按项目和资源保留最近一次上报，授予 `devops_api` 查询、插入和更新权限。资源版本变化时旧结果不可见。已有资源初始无上报，原有发布权限和白名单不变。更新所有 API 副本及控制台后再[接入操作机探测](operations.zh-CN.md#集群与虚拟机探测)。回退应用前停用探测调度，保留表和迁移历史。
- [049](../backend/migrations/049_approval_lifecycle.sql) 增加审批截止时间、关闭时间与撤回理由，历史申请沿用原状态且不限时。同步授予 `devops_api` 更新 `closed_at`、`withdraw_reason` 的权限。所有 API 和控制台更新后再启用时限与撤回。数据库按语句开始时间计算状态，提交决定时再次检查实际时间。待审批统计使用 `release_status(status, approval_deadline)='pending'`。在重新占用同一目标前，过期行的存储状态可以仍为 `pending`。
  - 回退前检查 `SELECT count(*) FROM release_plan WHERE approval_deadline IS NOT NULL OR status IN ('withdrawn','expired');`。有记录时应保留兼容 049 的 API 和前端，旧版可能显示错误待办或无法读取申请人消息。必须恢复旧应用时，先停止写入，核对备份后的审批与部署变化，再按下方流程从一致备份恢复。
- [050](../backend/migrations/050_environment_reviews.sql) 增加[环境审批](operations.zh-CN.md#环境审批)名单、申请快照和逐票意见。原环境和已有申请沿用项目审批，历史审核人及意见保留。迁移会为多人审批的部署通知建索引，请预留维护时间。全部副本和操作机更新前不要启用指定审批。
  - 回退前分别查询 `SELECT count(*) FROM project_environment WHERE approval_mode <> 'project'` 和 `SELECT count(*) FROM release_plan WHERE approval_mode <> 'project'`。任一结果非零时，保留支持 050 的 API、前端和发布脚本。旧版无法准确区分待办与已投票记录，也无法验证全部审批意见。必须恢复旧应用时，暂停写入并核对审批和部署变化，从升级前已验证的备份整体恢复。
- [052](../backend/migrations/052_deployment_windows.sql) 增加[部署窗口](operations.zh-CN.md#部署窗口)和预发布领取记录。旧申请两个边界均为空，执行方式不变。为 `devops_api` 追加 `staging_admission` 的 SELECT、INSERT 权限。先停止旧 API 接流并等待在途请求完成，再启用新功能。旧版下载接口仍可在窗口外返回 ZIP，数据库对成功回执的校验无法阻止旧版下载。
  - 回退前运行 `SELECT count(*) FROM release_plan WHERE deploy_from IS NOT NULL`。结果非零时，保留支持 052 的 API、控制台及操作机。恢复备份时核对 `staging_admissions`、生产占用和部署记录，保留操作机原始回执。
- [051](../backend/migrations/051_approval_levels.sql) 在环境和申请快照中加入有序的审批级别。旧策略的级别列表为空，已有的单级会签和投票继续有效。先升级所有 API 副本、Worker、前端及操作机脚本，让用户刷新已打开的控制台页面，最后再启用[多级审批](operations.zh-CN.md#多级审批)。旧页面不能识别新策略，旧版操作机无法验证分级结果。
  - 回退前分别执行 `SELECT count(*) FROM project_environment WHERE approval_mode='sequential'` 和 `SELECT count(*) FROM release_plan WHERE approval_mode='sequential'`。任一结果非零时，请保留兼容 051 的组件。不要将多级配置改写为单级来恢复旧版。必须回到旧版本时，先暂停写入，核对升级后的审批、部署与回执，再从升级前已校验的一致备份恢复。
- [046](../backend/migrations/046_rollout_strategy.sql) 在 CD、发布申请和生产占用记录保存发布策略。历史生产记录填入 `canary`。升级时暂停生产申请和操作，先备份数据库及操作机占用文件。迁移后更新全部 API、Worker、控制台和生产驱动，再启用[滚动升级](production.zh-CN.md#上线准备)。旧驱动无法领取滚动申请。已存在滚动申请时请保留新版驱动和原配置用于恢复，禁止直接降级组件或把记录改为金丝雀。
- [045](../backend/migrations/045_coverage.sql) 新增任务覆盖率表和构建快照、成功状态检查。API 只读报告，Worker 追加并校验报告。迁移不修改历史任务，不添加个人令牌白名单。更新后分别用未启用门禁的旧 CI 和启用门禁的新 CI 验证。回退前先用新版本移除在用流水线中的覆盖率门禁，再排空构建。旧版无法执行包含门禁的历史配置，降级期间不要重跑这些记录。

旧程序无法保留串行分支和前序环境约束。启用这些功能后，直接切回旧 Worker 或 API 可能改变任务顺序或绕过晋级校验。需降级时先停写、排空任务并核对现场部署，评估升级后的新增数据，再使用匹配的升级前恢复点和应用版本。

## 历史版本

038 为命名 CI 增加独立源码快照，保存主仓库、附仓别名及固定版本。已有流水线继续继承项目源码。切回旧应用前应停止使用独立绑定、自由任务和多仓同步，旧版无法识别这些配置。

037 增加生产申请占用表，并标识升级前已批准的生产申请。先暂停生产发布，保存数据库、工作负载注解和操作机的 `.local/production/`。完成迁移后同步更新所有 API 副本和[生产发布驱动](production.zh-CN.md)，检查发布账号对 `POST /openapi/projects/*/releases/*/claim` 的访问权限，再恢复发布。旧版驱动无法上报新格式的生产回执，切勿混用。降级前须先处理未完成的占用、核对实际部署与回执，旧版 API 无法强制执行占用约束。

036 增加通用归档构建，请先更新任务镜像与 Worker，再启用新模板。回退前须排空此类任务并停用对应入口。033 增加远程仓库及同步任务，034 增加项目变量和构建快照版本，035 支持没有内部构建编号的外部镜像发布。升级时先暂停发布并升级全部 API 和交付驱动，再启用外部镜像。写入外部镜像申请后，回退到不支持此格式的版本需恢复升级前的备份。

025 保存多条 CI 及并行分组，026 增加 CD，027 增加资源和环境，028 移除 CD 对 CI 的固定关联，029 保存任务实例配置，030 保存附加仓库版本。031 将待审批申请按构建和环境去重，未指定环境时按构建和目标去重。032 增加集群身份和可选的凭据密文。执行 031 前请暂停旧 API 的流量并停止旧 API，旧版本写入依赖已替换的唯一索引。完成迁移并部署新版后恢复流量。升级时单独备份操作机的 `.local/k8s/secrets/deployment.pem`，还原时必须与公钥和密文匹配。执行 028 前请排空构建、备份数据库并停止依赖旧列的服务。升级 API、Worker 和 Job 镜像后再恢复流量。需要回到依赖旧列的版本时，应同时恢复升级前的数据备份。

020 新增 Git 推送配置和去重记录，021 新增 OCI 镜像，022 固定生产审批镜像，023 新增统一登录挑战并删除 project.auth_epoch，024 新增编译包保留状态和引用保护。升级前先将仍写入 auth_epoch 的服务升级至 v0.2.0，确认旧实例退出并备份数据库。执行 make init 后再升级应用及 Job 镜像。

018 仅更新仍使用原始名称且目标名未占用的预置账号。019 增加公告格式列，旧公告沿用纯文本。升级时先执行 `make init`，同步令牌名称更新和 Worker 项目编号读取权限。

013 为质量检查和消息查询建立索引，014 新增阶段日志，015 保存托管用户登录凭据的摘要，016 为部署记录增加可选的去重键，017 新增项目设置版本、构建开关和维护者的项目设置权限。暂停新构建由 017 配套 API 执行。回退到旧版 API 前须在入口停止接受新的构建请求，以免旧版忽略该开关。项目成员变更继续锁定项目行并复核当前权限，新版已停止写入未被读取的 `project.auth_epoch`。迁移到 023 后不能直接回退到仍使用该列的版本。

## 故障和回退

- 遇到文件缺失、重复、重命名、摘要不符或历史断档，先停止升级，对照原发布归档和数据库备份恢复正确文件。已提交的错误变更通过新的顺序脚本修正，禁止手改历史摘要或清空历史表跳过校验。
- 旧库结构不完整、缺少授予权限的对象或版本不兼容时，恢复至经过验证的完整基线再重试。锁超时应先排查长事务，选取维护窗口后重新执行 `make init`。
- 应用回退只切换镜像，保持数据库向前迁移的版本和 `schema_revision = 1`。不要用旧代码覆盖迁移历史。若确实需要恢复数据库，先隔离写入，从同一时间点的备份演练恢复，评估备份后新增数据的处理方式。不要删除现有持久卷。
