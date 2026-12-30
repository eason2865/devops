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
2. 运行 `python3 scripts/runner.py bind 1 stack`，将项目 1 绑定到当前 Git HEAD。绑定会保存 Git 归档和 SHA-256。未提交的工作区修改不会进入流水线。有未结束构建时禁止切换来源。
3. API 与 Worker 分别以 `/devops server` 和 `/devops worker` 运行，独立配置数据库凭据和资源限制。Worker 创建临时 Job 执行构建。集群无需宿主机常驻代理。只绑定经过审核的代码。详见[流水线执行与排查](jobs.zh-CN.md)。
4. 维护者拖动调整阶段顺序，开发者触发执行。每次运行固定来源、模板及阶段顺序。Job 生成后端程序和前端静态资源，保留 ZIP 清单和构建日志。用 `python3 scripts/runner.py logs 1 1` 查看项目 1、构建 1 的日志。发布命令在操作机验证产物并封装应用镜像。
5. 检查人员在流水线的质量报告中校验摘要、归档结构和 HTML。发布人申请预发布，另一名审批人独立审核。申请、通过审批、领取预发布制品及新部署的成功上报都要求同一构建和制品摘要的最近一次复检通过。旧申请缺复检时需补检原制品。驳回、失败上报与回退不受新复检失败影响。生产目标需先[发布并登记镜像](integrations.zh-CN.md)，再按[生产灰度发布](production.zh-CN.md)执行。
6. 发布驱动需要允许访问 `GET /openapi/me` 以核对操作人。发布人点击侧栏底部头像或用户名，进入「个人访问令牌」创建 PAT，将其放入权限受限的文件。将下列项目号、发布计划号和文件路径替换为实际值。执行发布后，按需执行第二条命令回退。

```sh
python3 scripts/deliver.py 1 1 < "$PUBLISHER_TOKEN_FILE"
python3 scripts/deliver.py 1 1 --rollback < "$PUBLISHER_TOKEN_FILE"
```

发布驱动从集群读取旧版本并保存回退点。新镜像导入本机节点后，驱动逐一核对 Deployment 滚动结果、运行镜像、网关及项目访问。验证失败会尝试恢复原工作负载模板。回退需要仍保留的原镜像及相应的本地回执。回退仅影响工作负载，数据库变更要保持向后兼容。变更数据库结构时先备份，再执行 `make init`，确认旧版仍可用后再发布。不要在仍需回退时清理本地镜像或交付目录。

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

在「发布中心 → 环境配置」选择已启用的资源。命名 CD 关联环境，发布申请独立选择本项目符合条件的构建。停用资源前先停用关联的 CD 和环境。变更部署目标时新建资源或环境，原记录用于追溯。

### 服务状态与命名空间授权

「项目管理 → 服务状态」需要 `monitor.view`。管理员在「系统管理 → 平台服务」查看全部已映射的命名空间。API 在当前集群使用 `devops-observer` 账号只读采集工作负载、Pod、服务和事件。每 15 秒采集一次。节点名来自 Pod 调度信息。

运维人员在 `devops` 命名空间创建或更新 `devops-runtime` ConfigMap，键 `targets.json` 保存 JSON 映射，例如 `{"1":["app-staging"],"admin":["monitoring"]}`。把示例数字替换为项目 ID。仅将该项目可读取的完整命名空间列入映射，避免多个项目共用命名空间。没有映射的项目不显示运行数据。配置卷更新需要等待 Kubernetes 同步。

在每个目标命名空间应用 [observer.yaml](../deploy/k8s/observer.yaml) 中的 Role 和 RoleBinding，跨命名空间时将 RoleBinding 的 `subjects[0].namespace` 指向安装命名空间 `devops`。无需分配集群管理员权限。登记集群和导入上下文均不会扩展采集范围。

## 概览与 Grafana

在「项目管理 → 概览」查看交付数据。最近 24 小时以构建创建时间为准。成功率分母为成功与失败之和。平均用时统计有有效结束时间的成功与失败构建，从创建计时，包含排队。没有样本显示「—」。当前排队和运行中的任务不限创建时间。最近五次构建单独读取。交付统计需要 `monitor.view`，构建记录需要 `pipeline.view`，原有 `/monitor` API 保持兼容。旧的监控页面链接转到对应项目的概览。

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

运行 `python3 scripts/backup.py` 生成私有备份目录。脚本在 Docker Desktop 上以自定义归档格式导出 PostgreSQL，核对导出前后的角色依赖，读取归档并生成 SHA-256 校验清单。只有成功的归档才会出现在 `.local/k8s/backups/devops-*` 下。将目录加密备份至独立存储。不得将备份或登录文件加入 Git。外部数据库请使用供应方的快照和时间点恢复能力。

`roles.sql` 只列出当前数据库对象依赖的角色，使用 NOLOGIN。已接入 Grafana 的实例可能额外依赖只读角色。文件不含密码、成员关系和全局授权。先核对清单，已有角色不要重建。脚本不包含持久卷、操作机和密钥备份。恢复整套安装时应先暂停写入和清理任务、排空构建，同期备份 devops-delivery 卷、操作机交付记录及密钥，分别保存恢复点和版本。生产驱动的随机操作标识保存在 `.local/production/claims/`，应加密备份并与集群中的操作注解一起核对。恢复前先停用原操作机，同一份操作记录只允许一台在线操作机使用。

### 验证备份

用生成备份时对应的源码执行恢复演练。先确认当前 Docker 引擎为本机受信环境且已有 `postgres:16-alpine` 镜像，必要时先运行 `docker pull postgres:16-alpine`。使用可信的原始备份目录，校验和不能证明来源可信。

```sh
python3 scripts/verify_backup.py "${BACKUP_DIR:?}"
```

验证命令会比对校验清单，在关闭网络的临时容器中恢复角色与数据库，逐项比对迁移文件与摘要，再以 API 和 Worker 的数据库角色读取业务表并输出数量。请与备份时间点的业务记录核对。正常运行结束或恢复报错后删除临时容器和匿名数据卷。该命令不连接当前应用数据库，不验证集群密钥、对象存储或构建持久卷。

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
