# 可选的制品校验、归档与镜像构建

标准交付流程不依赖这些外部服务。操作机从 DevOps 获取已成功且最新复检通过的构建 ZIP，独立核对 SHA-256，再按需提交固定的 Jenkins 任务、归档至 S3 或用独立 BuildKit 构建器打包镜像。PostgreSQL 仍保存业务状态和审批记录，Redis 只在要求时提供短期提交锁。

## 操作机

准备 Python 3.10 以上和指向本机回环端口的受信任转发。也可以用 `DEVOPS_PORT`、`DEVOPS_JENKINS_PORT`、`DEVOPS_REDIS_PORT`、`DEVOPS_S3_PORT` 覆盖端口。下表中的凭据文件应放在仅操作员可访问的目录，默认使用 `.local/tools/secrets/`，可用 `DEVOPS_TOOLS_SECRETS` 指定其他目录。每个文件只保存一项凭据，权限设为 0600。禁止写入 Git 或构建上下文。

| 服务 | 默认回环端口 | 账号和配置 |
| --- | --- | --- |
| DevOps | 18180 | 从标准输入读取个人访问令牌，需要 `pipeline.view`、`release.create`、`artifact.download` 和外部接口规则放行 |
| Jenkins | 18480 | `devops-bot` 的 API 令牌文件 `jenkins-token`，仅允许读取和触发固定任务 |
| Redis | 18379 | 用户 `devops`，密码文件 `redis-password`，只允许在 `devops:jenkins:*` 范围执行短期去重操作 |
| S3 | 18333 | 访问密钥文件 `s3-access` 和 `s3-secret`，只授权 `devops-artifacts` 桶 |

Jenkins 校验和 BuildKit 操作脚本只依赖 Python 标准库。Redis 与 S3 分别需要 redis-py 和 boto3。以下命令在仓库根目录执行，将项目号和构建号替换为实际值。

```sh
python3 -m venv .local/tools/env
.local/tools/env/bin/python3 -m pip install 'redis>=5,<9' 'boto3>=1.36,<2'
.local/tools/env/bin/python3 scripts/jenkins.py 1 12 --redis < "$PUBLISHER_TOKEN_FILE"
.local/tools/env/bin/python3 scripts/archive.py 1 12 < "$PUBLISHER_TOKEN_FILE"
.local/tools/env/bin/python3 scripts/archive.py 1 12 --restore .local/restored.zip < "$PUBLISHER_TOKEN_FILE"
```

## 用一条命令处理已审批的预发布

[组合命令](../scripts/toolchain.py)接收项目号和预发布申请号。独立执行上面的 Jenkins、S3 或 BuildKit 脚本时，第二个参数才是构建号。组合命令还需要 `release.view`、`release.download` 和对应的 OpenAPI 访问规则。先准备上面的 Python 环境及凭据，stack 项目还需按下节准备独立的本机 BuildKit、离线 Nginx 基础镜像和私有 Harbor。

```sh
.local/tools/env/bin/python3 scripts/toolchain.py "$PROJECT_ID" "$RELEASE_ID" < "$PUBLISHER_TOKEN_FILE"
```

1. 校验计划属于本项目，目标为 staging，由另一位成员批准，CD 配置仍有效，最近一次复检通过。依据计划确定构建号，核对计划下载、构建下载及 SHA-256。
2. 提交固定 Jenkins 校验任务。启用 Redis 保护首次提交，队列或历史中已有匹配任务时复用同一次执行。Jenkins 未返回成功时停止。
3. 重新检查授权和审批，条件写入并回读 S3 对象。site 到此结束。
4. stack 从 Worker 获取一次已核对的编译包，在独立目录中构建两个组件。两个镜像均生成后才开始推送。每个组件上传前重新核对门禁，上传后逐字节比对 Harbor 清单和摘要。临时镜像包随命令结束清理。

命令标准输出只有一行 JSON，包含项目、计划、构建、ZIP 摘要、Jenkins 编号、S3 地址和两个组件的不可变镜像引用。site 的 `images` 为空对象。进度发往标准错误。该命令不会登记生产镜像，不会改写门禁、执行部署或切换默认仓库。

重试时使用相同的计划号。Jenkins 历史、S3 对象和同摘要的 Harbor 标签均可复用。若同名标签已有不同摘要，命令会失败。各系统无法一起回滚，部分失败可能已留下 S3 对象或单个镜像，修复问题后重试即可。应在 Harbor 服务端同时启用不可变标签，防止其他发布者并发覆盖。

## Jenkins 和 Redis

预先建立自由风格任务 `devops-verify`，启用字符串参数 `PROJECT_ID`、`RUN_ID`、`ARTIFACT_SHA256` 和文件参数 `ARTIFACT`。任务应在受限执行器上验证 ZIP 的摘要、结构和完整性，拒绝超限文件和意外条目，禁止执行制品内容。限制文件参数及工作区的保留时间与读权限。自动化账号只需 Jenkins 读取权限和该任务的读取、构建权限，不授予配置、脚本或管理权限。

脚本只上传数字编号、摘要和 ZIP，不会将 DevOps PAT 发送给 Jenkins。它查询队列及最近 50 次构建，复用项目、运行和摘要相同的任务，最多等待五分钟。非成功结果返回非零退出码。Jenkins 的结果供外部验证使用，不会改写 DevOps 质量门禁。未在 Jenkins 历史中保留的任务可能重新提交。

默认使用同一操作机的文件锁。跨操作机执行时可启用 `--redis`，在提交前用 `SET NX EX` 占用五分钟。Redis 不可用或提交锁已存在时阻止新的提交，已找到的任务仍可查询。请求中断后先查 Jenkins，确认状态后再重试。该锁不保证跨系统的严格单次执行。

## S3 兼容归档

预建私有桶 `devops-artifacts`，提供路径形式的 S3 API 和 SigV4 签名，支持带 `If-None-Match: *` 的条件写入。对象路径为 `projects/<项目>/runs/<运行>/<SHA-256>.zip`。写入后会完整回读核对摘要，重试时只复核已有对象。恢复命令将 S3 副本写入新文件，拒绝覆盖现有路径。

恢复仍需 DevOps 可用、原制品可下载和当前授权有效。该命令用于在线核验和导出，离线灾难恢复还需独立的数据库与存储备份。归档只包含构建 ZIP，stack 构建的 ZIP 是交付清单，完整编译包、OCI 镜像和数据库需另行备份。

## BuildKit 与 Harbor

对已保留编译包的 stack 构建，操作机可以通过专用的 Docker Buildx 构建器生成单组件镜像。操作机需要 Docker、Buildx、当前项目的 Worker 操作凭据和 Kubernetes 端口转发权限。构建器只接收对应组件的二进制或静态文件和受信任的操作机打包配置。DevOps PAT、Worker 凭据以及项目源码不会传入构建器。

以下命令只需创建一次构建器，不改变 Docker 的默认选择。生产环境应在创建时通过 `--driver-opt image=...` 固定已审核的 BuildKit 镜像摘要。

```sh
docker buildx create --name devops-buildkit --driver docker-container --bootstrap
docker buildx inspect devops-buildkit
python3 scripts/buildkit.py 1 12 backend .local/backend.tar < "$PUBLISHER_TOKEN_FILE"
python3 scripts/buildkit.py 1 12 frontend .local/frontend.tar < "$PUBLISHER_TOKEN_FILE"
```

脚本校验构建号、ZIP、交付清单及 Worker 编译包的摘要，使用仓库内对应的 Dockerfile，并拒绝覆盖已有输出文件。可用 `--builder` 指定另一个受信任的 `docker-container` 构建器。目标架构应与编译包架构一致。构建时禁用 RUN 指令的网络，前端解析基础镜像仍可能需要访问仓库。离线使用时，额外传入 `--nginx-layout <OCI 布局目录>`，目录中必须包含与 `frontend/Dockerfile` 固定摘要一致的 Nginx 索引和目标架构的层。

### 组合命令的本机配置

- 构建器默认为 `devops-buildkit`。使用 `--builder` 选择其他已启动的构建器时，需要单节点 `docker-container` 驱动及绑定本机 Unix 套接字的 Docker 上下文。组合命令不自动拉取基础镜像。
- Nginx OCI 布局默认在 `.local/harbor/nginx-layout`，可用 `--nginx-layout` 指定。已有本机镜像时，可用支持 OCI 导出的 Docker 将指定镜像保存到新建的空目录。仅对本机受信任镜像执行下方命令。
- 通过 TLS 回环转发访问 Harbor 的 `127.0.0.1:18443`，可用 `DEVOPS_HARBOR_PORT` 覆盖端口。证书须包含该 IP 地址。预建私有项目 `devops` 或用 `--harbor-project` 选择其他项目。预建仅可在目标项目拉取和推送镜像的机器人。将 `ca.crt`、`robot-name`、`robot-token` 分别放入 `.local/harbor/secrets/` 或 `DEVOPS_HARBOR_SECRETS` 指定的目录，凭据文件权限设为 0600。
- 组合命令要求 Buildx 的 Docker 导出包含单镜像 OCI 清单和 `index.json`。仅支持单架构镜像，单个 OCI 层上限 256 MiB。标签格式为 `p<项目号>-r<计划号>-<构建标签>`。保留历史构建对应的工具链与打包配方，升级配方后重新构建并审批。

```sh
base=$(sed -n 's/^ARG NGINX_BASE=//p' frontend/Dockerfile)
mkdir -p .local/harbor
mkdir .local/harbor/nginx-layout && docker image save "$base" | tar -xf - -C .local/harbor/nginx-layout
```

### 独立发布

在 Harbor 预建私有项目，配置只允许目标仓库推送和拉取的机器人。操作机需信任仓库的 TLS 证书并事先配置独立登录凭据。建议开启不可变标签。用 `crane` 发布单镜像的 Docker 归档时，应按同一工具转换后的清单摘要做对比。以下命令要求使用尚未占用的标签。

```sh
set -eu
target="registry.example.org/devops/backend:$UNIQUE_TAG"
expected=$(crane digest --tarball .local/backend.tar)
crane push .local/backend.tar "$target"
test "$(crane digest "$target")" = "$expected"
printf '%s@%s\n' "${target%:*}" "$expected"
```

导出和推送均不会登记生产候选或触发部署。需登记时，由具有 `deployments.report` 权限的发布者用构建号、原 ZIP 摘要及已验证的仓库引用调用 `POST /openapi/projects/{project}/runs/{run}/images`，再走[生产发布](production.zh-CN.md)。也可直接使用原有 `scripts/publish.py` 完成标准双镜像打包、推送和登记。生产集群必须可以通过受信任的 TLS 地址拉取镜像，操作机的回环转发地址仅用于本机验证。

## 外部监控与日志

推荐让 Prometheus 定期探测 Web、API 与 Worker 的就绪端点，以及 Jenkins、Redis、镜像仓库和 Grafana 的可用性。区分目标不可用和采集失败，可对 `probe_success == 0 or up == 0` 连续两分钟触发告警，在 Grafana 中通过 Prometheus 数据源检查规则及 `ALERTS` 时间序列。需要外部通知时再配置接收人、路由和静默策略。探测通过只代表端点可达，制品上传下载及完整发布仍需独立验证。

通过 Alloy 向 Loki 采集日志时，限定命名空间、Pod 和容器，不要授予全局日志权限。优先保留固定的服务事件名称，丢弃查询参数、访问凭据、用户上传内容与构建输出。将写入端口和查询入口隔离，Grafana 使用只读查询凭据。若权限绑定具体 Pod 名称，滚动更新后要同步绑定并检查新日志时间。
