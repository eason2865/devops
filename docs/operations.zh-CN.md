# Kubernetes 本机部署与运维

## 安装和数据

按 [README](../README.zh-CN.md) 准备工具。先确认 `kubectl --context docker-desktop get nodes` 只有本机 `desktop-control-plane`，Docker 客户端也连接同一引擎。脚本固定使用该上下文，不会切换当前 kubeconfig。

`make up` 构建前端、后端两个应用镜像和一个独立的 Job 工具链镜像，创建独立命名空间 `devops`，生成凭据并初始化数据库，等待迁移 Job 成功后滚动更新应用。再次执行会构建新镜像并复用持久卷，适用于初始化与维护。日常发布使用下方的审批流程。`make init` 单独执行数据库准备和迁移。升级前请先阅读[数据库迁移与回退](migrations.zh-CN.md)，备份数据库、交付卷和操作机凭据。

| 资源 | 访问方式 | 用途 |
| --- | --- | --- |
| web | Service 8080 | 静态资源及同源反向代理 |
| api | Service 8080 | 业务 API、会话与权限 |
| worker | Service 8081 | 从 PostgreSQL 领取任务、派发 Job 和接收结果 |
| devops-build | 每次构建一个 Job | 执行任务，源码与构建结果由 Worker 写入 10 GiB 的独立持久卷 |
| db | StatefulSet 与无头 Service 5432 | PostgreSQL 16，默认 5 GiB PVC |
| devops-migrate | 一次性 Job | 按顺序在事务内执行 SQL 并授权 |

初始数据库没有项目。四个预置账号的默认显示名依次为 `admin`、`ops01`、`dev01`、`qa01`。点击侧栏头像可管理个人访问令牌或退出。登录令牌位于 `.local/k8s/secrets/` 下的 `admin`、`maintainer`、`developer`、`tester` 文件。用系统剪贴板读取所需的单个文件，避免写入终端历史。登录令牌和个人访问令牌用途不同。请单独加密备份该目录以及数据库。丢失原凭据后，不要对已有持久卷重新生成密码。

管理员可在「系统管理 → 用户」新建普通用户。登录令牌只显示一次，数据库只保留摘要。新账号没有项目权限，须由维护者添加为项目成员并分配角色。已启用的托管账号支持重置登录令牌，旧令牌、现有会话和 PAT 随即失效。若首次签发响应丢失，重新打开用户列表并重置令牌。四个初始身份仍使用 Kubernetes Secret 管理，不能在此重置。停用会撤销会话和 PAT，重新启用后若需废弃原登录凭据，请执行重置。

`make forward` 将控制台转发至 `127.0.0.1:18180`。Pod 替换期间转发可能短暂中断，进程会自动重连。自定义端口时需为相关命令统一设置 `DEVOPS_PORT`。停止转发只需在对应前台终端按 Ctrl+C，集群应用继续运行。

## 受信任的构建与发布

1. 管理员创建项目，维护者按职责分配角色。内置角色只读，自定义角色可以组合菜单与按钮权限。项目至少保留一位已启用的维护者。
2. 运行 `python3 scripts/runner.py bind 1 stack`，将项目 1 绑定到当前 Git HEAD。绑定会保存 Git 归档和 SHA-256。未提交的工作区修改不会进入流水线。使用该来源的构建尚未结束时禁止切换。也可通过[仓库管理](git.zh-CN.md)同步一个主仓及最多八个附仓，或在 CI 编排页为命名流水线单独绑定。
3. API 与 Worker 分别以 `/devops server` 和 `/devops worker` 运行，独立配置数据库凭据和资源限制。Worker 创建临时 Job 执行构建。集群无需宿主机常驻代理。只绑定经过审核的代码。详见[流水线执行与排查](jobs.zh-CN.md)。
4. 维护者拖动调整阶段顺序，开发者触发执行。每次运行固定来源、模板及阶段顺序。Job 生成后端程序和前端静态资源，保留 ZIP 清单和构建日志。用 `python3 scripts/runner.py logs 1 1` 查看项目 1、构建 1 的日志。发布命令在操作机验证产物并封装应用镜像。
5. 检查人员在流水线的质量报告中校验摘要、归档结构和 HTML。发布人申请预发布，另一名审批人独立审核。申请、通过审批、领取预发布制品及新部署的成功上报都要求同一构建和制品摘要的最近一次复检通过。旧申请缺复检时需补检原制品。驳回、失败上报与回退不受新复检失败影响。生产目标可用[已登记的构建镜像](integrations.zh-CN.md)或获许可的外部镜像，按[生产发布手册](production.zh-CN.md)执行。
6. 发布驱动需要允许访问 `GET /openapi/me` 以核对操作人。发布人点击侧栏底部头像或用户名，进入「个人访问令牌」创建 PAT，将其放入权限受限的文件。将下列项目号、发布计划号和文件路径替换为实际值。执行发布后，按需执行第二条命令回退。

```sh
python3 scripts/deliver.py 1 1 < "$PUBLISHER_TOKEN_FILE"
python3 scripts/deliver.py 1 1 --rollback < "$PUBLISHER_TOKEN_FILE"
```

使用命名 CI 时，发布账号还需允许 `GET /openapi/projects/{id}/build_options`。单独绑定仓库的 CI 不复用默认项目的本机源码记录。独立复核主仓、附仓提交和组合归档摘要后，使用 `python3 scripts/deliver.py 1 1 --source-sha "$APPROVED_SOURCE_SHA" < "$PUBLISHER_TOKEN_FILE"`。站点适配器调用 `promote` 时传入 `source_sha`。驱动要求该 64 位十六进制摘要、构建记录和当前流水线绑定一致。继承项目源码的 CI 仍核对本机绑定。回退不传该参数。

发布驱动从集群读取旧版本并保存回退点。新镜像导入本机节点后，驱动逐一核对 Deployment 滚动结果、运行镜像、网关及项目访问。验证失败会尝试恢复原工作负载模板。回退需要仍保留的原镜像及相应的本地回执。回退仅影响工作负载，数据库变更要保持向后兼容。变更数据库结构时先备份，再执行 `make init`，确认旧版仍可用后再发布。不要在仍需回退时清理本地镜像或交付目录。

切换本机工作负载后，驱动先等待网关就绪，再使用原发布账号读取项目。连接中断、超时或网关返回 502、503、504 时，项目及账号只读校验最多各尝试三次。权限拒绝、账号变化或明确的门禁拒绝会立即中止。重试只读校验不会重复发布或重复提交回执。

回退会核对原发布 ZIP 和审批摘要，不依赖当前 Git 绑定或重新下载。若上报连接中断，请使用原操作人的凭据重试原命令。驱动优先重放本机待上报回执，服务端按项目和操作键长期去重。Kubernetes 切换期间若进程退出，再次执行会比对实际模板与切换前后快照。目标已生效则只校验和补报，仍为旧模板则重新执行，部分切换或配置漂移时停止自动处理。此时应对照本地 `applying-*.json` 和集群状态恢复一致后再重试。发布失败回执补报成功仍会告知上次发布失败。

如果新版本切换后，服务端在成功上报时明确返回 `409 check_failed` 或 `409 check_required`，内置 Kubernetes 驱动会核对现场。只有仍与目标模板一致且原镜像可验证时才自动恢复，随后上报部署失败。若恢复中断，重试同一命令会继续核对恢复结果。模板漂移时须人工复核。网络超时或其他冲突不代表复检失败，驱动会保留待上报记录。外部执行器须自行处理恢复。

### 项目设置和维护窗口

在「项目管理」列表点击「编辑」，具备 `project.manage` 的成员可修改项目名称、暂停或恢复新构建。内置维护者默认拥有该权限，自定义角色须单独勾选。保存时校验版本，设置被他人修改后应复核再提交。项目标识、Git 提交与历史记录不会随改名改变。设置写入只开放给控制台会话。

暂停后，控制台和 PAT 新建或重跑构建都会收到 `409 builds_paused`。已经受理的请求仍可用相同幂等键获取原回执。排队中和执行中的任务继续处理，取消、查看日志、复检、发布和回退均不受影响。需要完全排空时，暂停后在概览确认排队和运行数均为零。

### 其他项目

其他 Git 仓库可用 `python3 scripts/runner.py bind 2 site --repository /path/to/repo` 绑定单页站点构建。仓库须支持 `node --test`、`node build.mjs` 和 `node smoke.cjs <URL>`，构建结果为 `dist/index.html`。构建镜像提供 Node、Playwright 和 Chromium。站点发布由外部目标执行器处理，预发布记录可经 [外部接口](../backend/api/README.md) 上报。

## 管理资源与环境

在「资源管理」登记集群或 VM。集群支持粘贴 YAML 或 JSON，也可选择或拖放单个 Kubeconfig 文件（上限 1 MiB）。可用「清空」移除当前草稿。浏览器优先选中 current-context，多上下文可搜索切换。也可以直接填写已有上下文名称。默认仅登记上下文名称，部署机需自行配置同名上下文。登记操作不连接目标集群。

可选择在浏览器加密保存当前上下文的凭据，用于[命名环境的 Kubernetes 生产发布](production.zh-CN.md)。需要可信控制台、HTTPS 或本机回环地址。只支持 HTTPS API 地址、内嵌 CA，以及令牌或内嵌客户端证书和私钥。引用外部文件、执行插件等配置请使用已有上下文。密文上限 60000 字符，列表仅展示地址与 CA 指纹等元数据。编辑时留空保留原凭据。首次为已有集群添加凭据前，需停用引用它的环境。续期时保持上下文、API 地址和 CA 不变，变更集群身份时请新建资源。

在「发布中心 → 环境配置」新建环境。生产通道只支持 Kubernetes 集群，非生产通道可选择已启用的集群或 VM。使用集群时还须填写实际命名空间。VM 只支持非生产站点部署，需配置外部站点适配器。资源和环境的维护需要 `project.manage`。每个项目最多登记 100 个资源（集群与 VM 合计）和 100 个环境。

| 环境类型 | API 字段 `category` | 部署通道 `target` |
| --- | --- | --- |
| 开发、测试、集成、验收、预发布 | `development`、`test`、`integration`、`uat`、`staging` | 非生产 `staging` |
| 生产 | `production` | 生产 `production` |
| 自定义 | 1 至 32 个字符的单行名称 | 创建时指定非生产或生产 |

环境类型用于识别和筛选环境。部署通道决定申请所需的制品和审批后的发布方式。新建时选择预设类型会同步通道。选择「自定义」时请明确指定通道，例如「客户联调」可使用非生产通道。通过 API 创建时省略类型会沿用通道名。环境保存后，部署通道、资源和命名空间固定。变更目标时请创建新环境，原记录用于追溯。

集群和 VM 列表可按名称、地址、关联环境、类型、通道或状态筛选。点击资源名称展开关联环境。修改环境前须先停用所有引用它的 CD，包括把它用作前序阶段的 CD。停用资源前还须停用关联环境。

### 集群与虚拟机探测

在「资源管理 → 集群管理」或「虚拟机管理」区分配置状态、最近探测和部署回执。启用表示允许使用这份登记。探测说明操作机在采样时能否读取目标信息。回执记录某次部署的结果。探测失败不改变环境和发布门禁。

有 `project.manage` 或 `deployments.view` 权限的成员可按探测状态筛选，展开名称查看上报人、时间和详情。仅有 `release.view` 时可查看资源目录，不能读取探测结果。

1. 具有 `project.manage` 权限的成员展开「如何上报探测结果」，核对项目、资源、版本和目标。由管理员在「系统管理 → OpenAPI 白名单」检查并允许该资源的 GET 和 POST，例如 `/openapi/projects/1/resources/2/probe`。默认规则未新增此授权。禁止规则优先。白名单按路径全局生效，个人令牌继承持有人的权限，建议使用只加入必要项目的专用账号。
2. 在受信任的操作机准备清单，按下方示例二选一。将清单、令牌、主机公钥列表和私钥放在仓库外。文件由操作账号持有，权限设为 `0600`。资源编辑、停用再启用后，旧快照失效，重新核对并修改清单中的 `version`。不要从服务器自动覆盖受信清单。
3. 使用 Python 3.10 或更高版本运行[探测脚本](../scripts/resource_probe.py)。本机通过 `make forward` 连接 Web，默认端口 18180，可用 `DEVOPS_PORT` 修改。独立集群使用[安装配置](cluster.zh-CN.md)的 `DEVOPS_CLUSTER_CONFIG` 和网关 CA。每次运行只采集一项。可用操作机调度器每两分钟执行一次，避免同一资源并发采集。
4. 在控制台刷新列表并展开目标。五分钟没有新上报时，旧结果标为「已过期」。若刷新后仍为空，检查操作机退出码、白名单、权限和资源版本。无需在 API 或 Worker 中放置目标凭据。

**Kubernetes 清单**

```json
{
  "project_id": "1",
  "resource_id": "2",
  "version": "1",
  "kind": "kubernetes",
  "address": "delivery"
}
```

使用受控的本地 kubectl 上下文，允许读取 `/version` 和列出集群节点。使用正常 HTTPS 校验。上下文不能设置跳过证书校验、代理地址或 TLS 名称覆盖。登记了加密凭据时还会比对 API 地址和 CA 摘要。采集器不会下载或解密登记凭据。节点信息覆盖整个目标集群。仅将集群登记到允许查看这些信息的项目。

节点列表支持分页、搜索和只看异常。无节点、Ready 非 True、禁止调度、内存、磁盘或进程数压力，以及网络不可用都会标记异常。CPU 和内存为可分配量，实时用量请查看监控系统。最多 80 个节点，超过数量或请求体 64 KiB 限制会报告 `too_many_nodes`，不会只显示部分节点。

**Linux VM 清单**

```json
{
  "project_id": "1",
  "resource_id": "3",
  "version": "1",
  "kind": "vm",
  "address": "web.example.org",
  "user": "operator",
  "port": 22,
  "known_hosts": "/private/known_hosts",
  "identity_file": "/private/id_ed25519"
}
```

登记主机名或 IPv4 地址，端口单独填入清单。使用非 root 账号，提前独立核对主机公钥并写入指定的 known_hosts 文件。非默认端口需匹配 `[主机]:端口`。密钥和主机公钥文件使用绝对路径，路径仅允许英文字母、数字、点、下划线、连字符和斜杠。SSH 仅使用指定私钥、严格主机校验和固定只读命令，目标需要 POSIX shell、id、uname、awk、df 和可读的 /proc。可查看操作系统、架构、内核、逻辑 CPU、总内存和根分区可用量。不会执行仓库脚本或检测应用端口。

**运行与排错**

```sh
python3 scripts/resource_probe.py /private/probe.json < /private/probe.pat
```

- 退出码 0 表示成功上报采集数据，仍需检查节点异常。退出码 1 表示已上报错误码。身份不符时先核对主机公钥或集群证书，权限不足时检查 SSH 账号或 Kubernetes 只读授权。
- 退出码 2 表示无法执行或确认上报。检查清单权限、网络、令牌、审计日志和版本。再次执行会重新采样。禁用资源后停止调度任务。
- 服务端按探测前返回的 UTC 时间排序，只接收两分钟以内且比已有记录更新的报告。每个资源保留最近一份快照。上报内容由授权账号提供，不能作为独立的上线证明。

### 创建 CD 流水线

在「发布中心 → CD 流水线」点击「新建 CD 流水线」。可选「非生产环境部署」「多环境晋级」「生产镜像发布」或「空白自建」。创建和编辑需要 `pipeline.edit` 与 `release.view`，每项目最多 64 条。

1. 填写名称，为每个阶段选择一个环境。可添加阶段、移除阶段或调整非生产阶段顺序。环境不能重复，生产只能作为最后一个阶段，也可全部使用非生产环境。同一路径的非生产阶段须使用同一种制品。上下文 `docker-desktop` 的 `devops` 命名空间使用 `stack`，其他非生产集群目标及 VM 使用 `site`，两类不能混用。
2. 如果终点是 Kubernetes 生产环境，按工作负载选择「滚动升级」「金丝雀发布」或[「Helm 升级」](production.zh-CN.md#helm-升级)。确认[操作机配置和权限](production.zh-CN.md#上线准备)与策略一致。变更策略会更新 CD 版本，需重新完成前序部署或为新版本取得外部镜像许可。
3. 确认整条路径中所有环境及关联资源均已启用，保存并启用 CD。登录控制台后可按名称、环境或状态筛选，点击「发布计划」或「部署记录」查看对应 CD 的记录。
4. 发起发布时独立选择本项目符合条件的构建。按[多环境晋级](production.zh-CN.md#多环境晋级)的顺序逐级申请、审批和部署。生产外部镜像只适用于单阶段的命名 Kubernetes 生产 CD。

### 服务状态与命名空间授权

服务状态可按命名空间筛选，在服务、Pod、节点与告警事件间切换。点击服务或节点的 Pod 入口可查看相关实例、镜像、重启次数和异常原因，返回时保留原筛选。节点数据仅汇总授权范围内已观测的 Pod，无法反映整个集群的 NodeReady 状态。在「集群管理」中接入[操作机探测](#集群与虚拟机探测)后，可独立查看该集群的节点就绪与调度状态。

「资源管理 → 服务状态」需要 `monitor.view`。管理员在「系统管理 → 平台服务」查看全部已映射的命名空间。API 在当前集群使用 `devops-observer` 账号只读采集工作负载、Pod、服务和事件。每 15 秒采集一次。节点名来自 Pod 调度信息。

运维人员在 `devops` 命名空间创建或更新 `devops-runtime` ConfigMap，键 `targets.json` 保存 JSON 映射，例如 `{"1":["app-staging"],"admin":["monitoring"]}`。把示例数字替换为项目 ID。仅将该项目可读取的完整命名空间列入映射，避免多个项目共用命名空间。没有映射的项目不显示运行数据。配置卷更新需要等待 Kubernetes 同步。

在每个目标命名空间应用 [observer.yaml](../deploy/k8s/observer.yaml) 中的 Role 和 RoleBinding，跨命名空间时将 RoleBinding 的 `subjects[0].namespace` 指向安装命名空间 `devops`。无需分配集群管理员权限。登记集群和导入上下文均不会扩展采集范围。

## 概览与 Grafana

在「项目管理 → 概览」查看交付数据。最近 24 小时以构建创建时间为准。成功率分母为成功与失败之和。平均用时统计有有效结束时间的成功与失败构建，从创建计时，包含排队。没有样本显示「—」。当前排队和运行中的任务不限创建时间。最近五次构建单独读取。点击构建号进入对应 CI 的执行记录，也可以直接查看日志。交付统计需要 `monitor.view`，构建记录需要 `pipeline.view`，原有 `/monitor` API 保持兼容。旧的监控页面链接转到对应项目的概览。

外部 Grafana 管理监控大盘、日志和告警，默认不显示跳转入口。可将下方示例地址替换成用户浏览器可以访问的 HTTP(S) 大盘地址，并按需设置固定应用和环境。禁止在 URL 中放置凭据。Grafana 自行鉴权。

```sh
kubectl --context docker-desktop -n devops create configmap devops-links \
  --from-literal='grafana-dashboard-url=https://grafana.example.org/d/ci/delivery?var-application=web&var-environment=staging' \
  --dry-run=client -o yaml | kubectl --context docker-desktop -n devops apply -f -
kubectl --context docker-desktop -n devops rollout restart deployment/api
```

API 根据项目标识和查询时间生成 [Grafana URL 变量](https://grafana.com/docs/grafana/latest/visualizations/dashboards/build-dashboards/create-dashboard-url-variables/)，覆盖 `var-project`、`from` 和 `to`，仅保留 `orgId`、`var-application` 和 `var-environment`。删除配置项后重新启动 API 可隐藏入口。

## 管理和排查

管理员可以在「项目管理」查询所有项目的名称、标识与维护者。内置平台管理员拥有所有项目权限，无需加入项目。该角色只读，不能通过成员管理授予。禁止自审和最后一位维护者保护仍生效。管理员的 PAT 同样具有跨项目权限，仍受外部接口范围与访问规则限制。升级前请检查已有管理员 PAT 并撤销不再需要的令牌。普通账号仅能访问自己加入的项目。

点击铃铛进入「消息中心」。可跨页搜索项目名、编号和公告内容，按分类或未读状态筛选，打开详情即标记已读。全部已读作用于所有可见消息。管理员可发布平台和项目公告，拥有 `announcement.manage` 权限的成员可发布对应项目公告。工具栏支持标题、粗体、斜体、列表、引用、代码和链接。预览与详情使用同一 Markdown 子集，原始 HTML 按文字显示。撤回后公告对接收人隐藏。

在「系统管理 → 审计日志」按操作、当前显示名称、用户编号、请求编号或状态码搜索，支持组合筛选方法、状态和时间范围。显示名称可能变化，追溯时请使用稳定的用户编号。已通过令牌认证但被 OpenAPI 白名单拦截的请求也记录为 403，包括读取请求。


个人访问令牌默认有效 90 天，可设置 1 至 999999 天，仅创建时显示明文。列表可按名称和状态查找多条令牌。编辑只修改名称，到期时间固定。删除立即撤销访问并保留记录。管理员可在「系统管理 → OpenAPI白名单」按 HTTP 方法和路径设置允许与拒绝规则。路径输入框已固定 `/openapi/`，只需填写后缀。`*` 匹配单段，末尾 `/**` 匹配路径本身及子路径。拒绝优先，未命中允许规则的外部请求被拒绝。规则无法授予账号原本没有的权限。控制台会话走 `/api/`，Bearer 令牌走 `/openapi/`。

```sh
make status
kubectl --context docker-desktop -n devops get events --sort-by=.lastTimestamp
kubectl --context docker-desktop -n devops logs deployment/api --tail=50
kubectl --context docker-desktop -n devops logs deployment/worker --tail=50
curl -fsS http://127.0.0.1:18180/readyz
```

构建排队时检查 Worker、来源快照及构建 Job。迁移失败时检查对应 Job 日志和 PVC，再修复后重试。若部署上报中断，先核对实际 Pod 镜像和项目审计记录。切换网关 Pod 时回环转发可能重连。恢复转发后用原账号重试相同计划，保留操作机的执行记录。校验同时核对节点镜像索引和容器运行时映射。同一平台镜像有多个仓库摘要时，仅接受运行时明确列出的等价摘要。

## 本机数据库备份与恢复

`python3 scripts/backup.py` 默认仅导出本机 PostgreSQL 和关联角色。`roles.sql` 只创建依赖的 NOLOGIN 角色，不含数据库角色密码、成员关系或全局授权。`database.dump` 包含业务数据，可能有敏感信息。备份目录位于 `.local/k8s/backups/devops-*`，仅当导出、读取数据库归档、角色依赖检查和文件校验清单生成全部成功后才会发布目录。将备份加密保存至独立存储，禁止提交 Git。外部数据库请使用供应方的快照和时间点恢复能力。

### 同时备份交付文件

单节点 Docker Desktop 可使用 `--include-delivery`。先暂停构建入口、Git 接收器、发布与清理任务，等待构建、仓库同步和待清理编译包处理完毕。保持数据库与交付卷可读。脚本会尝试获取本机操作锁，并在复制前后核对构建、发布回执、源码绑定、编译包清理等状态。发现活动任务、锁冲突或状态变化时，排查写入方后重新备份。检查无法替代停写或存储层的一致性快照。

```sh
BACKUP_DIR=$(python3 scripts/backup.py --include-delivery) || exit 1
python3 scripts/verify_backup.py "$BACKUP_DIR" --require-delivery
```

| 文件 | 内容 | 恢复位置 |
| --- | --- | --- |
| `delivery.tar` | Worker 的源码、构建日志和输出。脚本通过一次性非特权 Pod 只读挂载 PVC，结束后删除 Pod | 新的 `devops-delivery` 卷根目录 |
| `operator.tar` | 本机绑定快照、预发布记录和回退文件 | 操作机的 `.local/delivery/` |
| `claims.tar` | 本机生产发布的随机操作标识和 Helm 恢复日志 | 原操作机的 `.local/production/claims/` |

上述文件与数据库使用同一份 `SHA256SUMS`。独立备份应用密钥、操作机私钥、生产目标配置、Helm 包及 Values 文件、集群内 Helm 修订历史与 Kubernetes 操作注解、镜像仓库、对象存储和其他操作机数据。恢复前停用原操作机，同一份生产操作记录只允许一台在线操作机使用。

### 验证备份

使用生成备份时对应的源码和可信的原始目录。确认 Docker 引擎指向本机且已有 `postgres:16-alpine` 镜像。校验和用于发现文件损坏，不能证明备份来源可信。

```sh
python3 scripts/verify_backup.py "${BACKUP_DIR:?}"
```

命令核对文件及其摘要，在关闭网络的临时容器中恢复角色和数据库，逐项比对迁移文件与摘要，再以 API 和 Worker 的数据库角色读取业务表并输出数量。成功或报错时均清理临时数据库。只含数据库的备份会明确标注，添加 `--require-delivery` 可拒绝此类备份。

包含交付文件时，验证程序会临时展开归档，比对当前绑定的源码摘要、成功构建的 ZIP 和构建记录、归档内清单指向的保留编译包，以及尚未成功回退的生产操作标识。对各项目和环境最近成功部署且未回退的预发布，检查操作机回退记录、应用镜像与已保存 Pod 模板的一致性、站点适配器与目标环境的绑定。更早的无环境记录只核对当前目标最新一次操作。站点专用的回退内容由适配器另行演练。支持早期单独保存 `VOLUME.sha256`、`delivery.tar`、`operator.tar` 的恢复点，早期构建可从操作机记录校验。若其他操作机持有未回退的生产操作，请从原机核实和恢复标识，不要生成新标识替代。验证不会拉取镜像、验证集群密钥或执行真实发布。

要保留已校验的文件，指定一个尚不存在、位于私有目录下的目标。确保有足够的空间展开交付文件。失败时不会发布暂存目录。

```sh
python3 scripts/verify_backup.py "${BACKUP_DIR:?}" --stage-to .local/recovered-delivery
```

恢复演练应在隔离环境进行。仅在核对恢复点后，将暂存目录下的 `delivery/`、`operator/`、`claims/` 分别复制到上表的空目标，旧备份可能没有 `claims/`。为 Worker 恢复卷内文件的读写权限（本机 UID/GID 65532），操作机文件保持私有。数据库需按下一节单独恢复。暂存操作不会修改现有卷、现有数据库或运行中的服务。

### 恢复到空数据库

在隔离网络中准备新的空数据库，指定 RESTORE_HOST 和 BACKUP_DIR。以下步骤只用于可信备份和空的恢复目标，禁止指向运行中的实例。使用与源库匹配的 PostgreSQL 工具和管理账号。

```bash
set -euo pipefail
cd "${BACKUP_DIR:?}"
shasum -a 256 -c SHA256SUMS
psql -X -v ON_ERROR_STOP=1 -h "${RESTORE_HOST:?}" -U postgres -d devops -f roles.sql
pg_restore --exit-on-error --single-transaction -h "$RESTORE_HOST" -U postgres -d devops database.dump
```

对照源库恢复点的迁移版本、项目、构建、发布、部署和审计记录数。以应用角色验证读写范围，核对构建摘要与卷内文件，使用独立凭据验证登录、构建及回退。恢复服务前通过密钥管理系统分别配置登录权限和凭据，检查回滚时间窗内已撤销的会话与令牌，避免旧凭据重新生效。单独恢复数据库无法证明整套系统可恢复。
