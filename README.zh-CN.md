# DevOps

[English](README.md) · [部署与运维](docs/operations.zh-CN.md) · [接口契约](backend/api/README.md)

DevOps 是面向 Kubernetes 的中英文 CI/CD 控制台。每个项目把 Git 提交、流水线版本、阶段执行、制品、质量报告、审批与部署记录串在一起。菜单和按钮随当前项目角色变化，服务端独立校验权限。

独立集群请使用[HTTPS 网关和外部 PostgreSQL 部署手册](docs/cluster.zh-CN.md)。下方命令用于本机 Docker Desktop。

## 本机运行

准备支持原生 sidecar 的单节点 Docker Desktop Kubernetes、默认存储类、Git、Bash、Make、OpenSSL、Python 3.10 以上、[go.mod](backend/go.mod) 对应的 Go、Node.js 24、pnpm 11 和带 Kustomize 的 kubectl。脚本在 macOS 或 Linux 上执行，指定 `docker-desktop` 上下文和 `desktop-control-plane` 节点。

```sh
make verify contract guards manifests
make up
make status
make forward
```

打开[控制台](http://127.0.0.1:18180)，用 `.local/k8s/secrets/admin` 文件中的登录令牌进入。首次启动没有示例数据。内置平台管理员拥有所有项目的全部权限，创建项目时指定首位维护者。可以在「系统管理 → 用户」创建普通账号或重置其登录令牌。重置会撤销该用户的会话及个人访问令牌。普通账号需要加入项目才能访问交付数据。所有账号均禁止自审。建议将开发、发布权限分配给开发者，将质量检查、审批权限分配给另一位成员。

在另一个终端绑定当前仓库的 Git 提交。请将数字替换为实际项目编号。

```sh
python3 scripts/runner.py bind 1 stack
```

维护者可以在「项目管理」列表点击「编辑」，修改项目名称、暂停或恢复新构建。暂停期间，已有任务继续执行。

在「流水线 → CI 流水线」选择适合当前目标的流程。修改代码后须重新绑定已提交版本。

- 发布本仓库时，运行默认的 Kubernetes CI。查看分阶段日志，在「流水线 → 质量报告」复检制品。申请、审批通过、下载预发布制品和上报新部署成功都要求最新一次复检通过。由另一位审批人审核，发布人按[运维手册](docs/operations.zh-CN.md)部署或回退。Kubernetes CI 和 Site 都保留各自的必选构建与校验任务。
- 只做检查时，新建命名流水线，选择「自由编排 · Archive CI」。添加「文件检查」，路径填 `README.md`，保存后运行。成功后下载 ZIP，解压并以 JSON 格式查看 `artifact.bin` 中的执行回执。[Archive CI](docs/archive.zh-CN.md) 也支持通过构建或测试脚本生成最大 1 MiB 的单个文件。该模板的制品不能用于发布。

项目列表可直接进入 CI、CD 和服务状态。未选择项目时，侧栏入口会按权限列出可选项目。每个项目支持多条 CI 和独立的 CD 流水线。执行记录、构建制品、质量报告可按 CI 筛选。在「资源管理」登记 Kubernetes 集群或 VM，在「发布中心 → 环境配置」创建环境，CD 绑定环境，在申请发布时选择本项目复检通过的可发布构建。可按 CI、CD 组合筛选发布和部署记录。同一构建可向不同环境分别申请发布。

集群支持粘贴或导入 Kubeconfig，默认只保存上下文名称。可选择在浏览器中加密所选凭据，供[生产发布](docs/production.zh-CN.md)使用。请将操作机私钥 `.local/k8s/secrets/deployment.pem` 与数据库分开备份。

## 版本与升级

使用附注标签固定发布版本。1.3.0 对应数据库迁移 001 至 038。迁移 038 增加流水线独立源码绑定，现有流水线默认继承项目源码。

升级期间暂停仓库同步和生产发布，统一更新控制台、全部 API 副本、Worker、构建 Job 镜像、已启用的 Git 连接器和操作机发布驱动。备份各操作机的生产发布领取记录。升级前先[备份并演练恢复](docs/operations.zh-CN.md#验证备份)，再按[迁移手册](docs/migrations.zh-CN.md)的顺序升级。内置流程面向受信任的仓库与操作机。Docker Desktop 可[同时备份交付文件](docs/operations.zh-CN.md#同时备份交付文件)。密钥、镜像和外部存储另行备份。独立集群需自行提供数据库、证书、密钥和持久卷保障。

## 功能边界

- 前端网关、API、Worker、数据库和迁移任务运行在 Kubernetes。API 和 Worker 共用一个后端镜像，独立运行。Worker 从 PostgreSQL 领取任务，创建临时 [Kubernetes Job](docs/jobs.zh-CN.md)。源码绑定与发布命令由受信任的操作机执行。
- 支持本机预发布与[生产灰度发布](docs/production.zh-CN.md)。生产审批绑定 OCI 镜像摘要，由操作员执行。
- 命名流水线保存后可继承项目源码，也可在[编排画布](docs/pipeline.zh-CN.md)的「源码」中独立绑定一个主仓库和最多八个附加仓库。选择分支或标签，同步后在运行弹窗核对提交号和合并源码摘要。
- 所有模板支持 Shell、Python、Node.js 脚本，Go、Node.js 测试和文件检查。这六种任务各自在所选仓库的独立副本中执行。可拖动阶段、复制任务配置，每个阶段最多并行三个任务。双击任务卡配置路径、超时和非敏感参数。
- 支持[远程 Git 仓库](docs/git.zh-CN.md)与[项目变量](docs/variables.zh-CN.md)。命名生产 CD 可独立发布运维核验并授权的外部 OCI 镜像，无需关联 CI 记录。
- 可接入[统一登录与镜像仓库](docs/integrations.zh-CN.md)、[GitHub 推送](docs/git.zh-CN.md)和[自定义流水线步骤](docs/pipeline.zh-CN.md)。「项目管理 → 概览」展示 24 小时构建结果、耗时和当前队列，可选跳转 Grafana。
- 点击铃铛进入消息列表，支持搜索、分类、已读管理和富文本公告预览。管理员可按操作者、请求、状态和时间筛选审计日志。点击侧栏底部的头像或用户名，可进入「个人访问令牌」管理多条令牌。外部集成通过 `/openapi/`，可导出 MCP 适配器所需的接口描述。
- 「资源管理 → 服务状态」查看授权命名空间内的工作负载、节点、Pod 和告警事件。可选接入 [Jenkins、Redis、S3、BuildKit 和 Harbor](docs/tools.zh-CN.md)。
- 单节点配置适合本机使用。公网接入、企业身份认证、远程构建隔离和数据库高可用需要额外建设。

[贡献指南](CONTRIBUTING.md) · [安全说明](SECURITY.md) · [Apache License 2.0](LICENSE)
