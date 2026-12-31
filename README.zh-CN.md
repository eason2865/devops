# DevOps

[English](README.md) · [系统架构](#系统架构) · [CI 构建流程](#ci-构建流程) · [CD 生产发布流程](#cd-生产发布流程) · [快速开始](#快速开始) · [接口契约](backend/api/README.md)

DevOps 是一款支持自托管的开源 CI/CD 控制台，运行在 Kubernetes 上，支持中文和英文。团队可以从一次发布查到部署的镜像、审批人、构建制品和对应的 Git 提交，也可以从失败的构建定位到具体任务的日志。

每个项目可以有多条 CI 和 CD 流水线。**CI 定义如何构建，CD 编排环境顺序，发布申请固定每次部署的版本。** 新建流水线时，可从内置模板或空白开始。多环境 CD 按阶段分别申请和审批，前序环境必须已按顺序成功部署同一构建。单阶段生产 CD 也可使用已获许可的外部 OCI 镜像。

| 使用场景 | 在控制台中可以做什么 |
| --- | --- |
| 开发与构建 | 选择多仓库源码，拖拽编排串并行任务，查看阶段状态、日志和制品 |
| 复检与发布 | 复检制品，登记镜像摘要，提交和审批发布申请，追踪部署与回退结果 |
| 资源探测 | [接入 Kubernetes 集群或 Linux 虚拟机](docs/operations.zh-CN.md#集群与虚拟机探测)，查看节点就绪状态、资源容量和连接错误 |
| 运行排查 | 查看近 24 小时的构建结果和排队情况，从服务或节点下钻到 Pod 和告警事件 |
| 项目管控 | 配置成员角色、项目变量、个人访问令牌和 OpenAPI 白名单，查询审计记录 |

新建或复制 CI 时，可继承项目源码，或选择一个主仓库和最多八个附加仓库。独立源码同步成功后才允许构建。离开编排时可在当前标签页保留草稿，刷新、关闭或退出登录会清空草稿。

需要联调两个分支时，在「执行记录 → 运行项目构建」勾选「临时选择分支或标签」，可为已绑定的远程仓库分别选版本。构建记录会保存每个仓库的实际提交，下一次常规构建继续使用原绑定。临时制品可下载和复检，不能发布。详见[临时构建](docs/git.zh-CN.md#临时构建)。

在执行记录、构建制品和质量报告中输入 `#19` 可精确查找构建 19。在发布申请和部署记录中，`#` 分别按申请号和部署号定位。点击制品、复检或部署中的构建号可查看当次任务参数。点击节点旁的日志图标可查看输出。

## 系统架构

默认安装将应用部署到 Kubernetes 的 `devops` 命名空间。浏览器和外部工具都经 Nginx 访问 API。构建在集群内执行，发布由受信操作机发起。

```mermaid
flowchart TB
    UI["浏览器 · Vue 控制台"] -->|/api/| Web["Nginx 网关"]
    Client["外部工具 · PAT"] -->|/openapi/| Web
    Operator["受信操作机"] -->|/openapi/| Web
    Operator -->|探测、部署与回退| Target["目标环境"]
    Web --> API["Go API"]
    API <--> DB[("PostgreSQL")]
    Git["Git 连接器（可选）"] <--> Worker["Go Worker"]
    Worker <--> DB
    Worker <--> Job["临时构建 Job"]
    Worker <--> PVC[("交付文件卷")]
    classDef core fill:#e4f6fc,stroke:#1987a7,color:#0b425a
    class API,Worker core
```

- **API 和 Worker** 共用一个 Go 镜像，分别以 `server` 和 `worker` 启动，使用独立的数据库凭据。API 校验权限并记录请求，Worker 从 PostgreSQL 领取构建任务。可选的 Git 连接器负责从已授权的远程仓库同步源码。
- **构建 Job** 每次尝试独立创建。Job 内的辅助容器从 Worker 获取源码，回传进度、日志和结果。PostgreSQL 保存运行记录、阶段日志摘要和可下载的 ZIP，Worker 的持久卷保存源码归档、构建包与日志文件。
- **操作机** 读取已批准的申请，操作目标环境并向 API 上报结果。构建 Job 无需持有目标环境的发布凭据。审批本身不会触发部署。

## CI 构建流程

以本仓库的 Kubernetes CI 为例，可以在画布上把三项检查放在同一个阶段，再将前后端构建放在下一阶段并行执行。每个阶段的任务全部成功后才会进入下一阶段。

```mermaid
flowchart LR
    Source["准备源码"] --> Verify["编译与类型检查"]
    Source --> Contract["API 契约检查"]
    Source --> Guards["脚本语法检查"]
    Verify --> Gate{"全部通过？"}
    Contract --> Gate
    Guards --> Gate
    Gate -->|是| Backend["构建后端"]
    Gate -->|是| Frontend["构建前端"]
    Gate -->|否| Failed["停止并记录失败"]
    Backend --> Archive["归档制品"]
    Frontend --> Archive
    classDef task fill:#e4f6fc,stroke:#1987a7,color:#0b425a
    class Verify,Contract,Guards,Backend,Frontend task
```

运行时固定 Git 提交、源码归档摘要和流水线版本。已保存的命名 CI 可以继承项目源码，或独立绑定一个主仓库和最多八个附加仓库。每个阶段最多有三条并行分支，每条分支可以串联多个任务。分支独立推进，全部成功后进入下一阶段。双击任务卡可编辑超时和非敏感参数，通用任务还可以选择仓库和路径。

| 模板 | 适用场景 | 构建输出 |
| --- | --- | --- |
| Kubernetes CI（`stack`） | 构建 DevOps 自身的 Go 后端和 Vue 前端 | 应用构建包和 ZIP 清单 |
| Site（`site`） | 测试、构建并验证单页站点 | 包含 `index.html` 的 ZIP |
| [自由编排](docs/archive.zh-CN.md)（`archive`） | 组合 Shell、Python、Node.js 脚本，Go 或 Node.js 测试及文件检查 | 包含执行回执或单个文件的 ZIP，仅供复检和下载 |

三种模板均可添加上述六种通用任务。每个通用任务使用所选仓库的独立副本。脚本可以将[输出文件传给下游任务](docs/pipeline.zh-CN.md#在任务之间传递文件)，同一分支和后续阶段均可跨仓库传递，每个下游任务收到独立副本。详见[流水线编排](docs/pipeline.zh-CN.md)和[构建执行与排查](docs/jobs.zh-CN.md)。

在 CI 流水线列表中选择 **更多 → 运行权限**，可[指定谁能运行和重跑这条 CI](docs/pipeline.zh-CN.md#运行权限)。个人令牌和 Git 触发账号也受名单限制。通过 [**更多 → 编辑权限**](docs/pipeline.zh-CN.md#编辑权限) 单独限制谁能修改编排、改名或归档。新建和复制的流水线默认沿用项目权限。

### 测试结果

在「流水线 → 质量报告 → 测试结果」按流水线、构建或任务查找用例。点击构建编号可定位到对应任务，再点节点旁的日志图标查看输出。构建失败且没有生成 ZIP 时，已收集的用例仍可查看。发布前仍需单独完成制品复检。

Go 测试、Node.js 测试和 Site 单元测试会自动上报。Shell、Python 和 Node.js 脚本可将 [JUnit XML](docs/jobs.zh-CN.md#收集测试结果) 写入 `$DEVOPS_JUNIT`。显式报告无效或包含失败、错误用例时，即使脚本返回零也会阻断任务。

### 覆盖率门禁

双击测试或脚本任务，勾选「检查覆盖率」，填写 0 到 100 的整数。即使设为 0 也要有有效报告。Go 测试自动统计语句覆盖率，Node.js 测试和 Site 单元测试自动统计行覆盖率。脚本可以将 Go、LCOV、Cobertura 或 JaCoCo 报告写入 `$DEVOPS_COVERAGE`。详见[报告格式与限制](docs/jobs.zh-CN.md#覆盖率门禁)。

在「质量报告 → 覆盖率」查看每个任务的结果和当次阈值。缺少报告、格式无效或未达标都会导致任务失败。没有报告时，可按构建号查找并打开日志。覆盖率达标后，测试或命令失败仍会阻断构建。

## CD 生产发布流程

Kubernetes 生产阶段支持三种策略。一个 Deployment 选择「滚动升级」，稳定组与金丝雀组共用一个 Service 时选择「金丝雀发布」。已有 Helm Release 且仅管理一个单容器 Deployment 和一个 Service 时，可用[「Helm 升级」](docs/production.zh-CN.md#helm-升级)。内部构建需要通过制品复检并登记镜像，外部镜像需要有效许可。两条路径都固定镜像摘要，申请人不能审批自己的发布。

每个发布阶段使用目标环境的[审批方式](docs/operations.zh-CN.md#环境审批)。可沿用项目审批人，或指定人员或签、会签。也可设置[多级审批](docs/operations.zh-CN.md#多级审批)，例如由任一测试人员先批准，再由两位服务负责人会签。当前级任一人驳回即结束。

申请时可以设置[审批时限](docs/operations.zh-CN.md#审批时限与撤回)和[部署窗口](docs/operations.zh-CN.md#部署窗口)。可提前审批，发布人须在窗口内领取预发布制品或占用生产申请，仍需手动发起部署。需要修改申请时，原申请人可在「审批中心 → 我的申请」填写理由，撤回待审批申请后重新提交。审批记录保留新旧申请。

```mermaid
sequenceDiagram
    participant P as 发布人
    participant A as DevOps API
    participant R as 审批人
    participant D as 操作机
    participant K as Kubernetes
    P->>A: 提交目标环境、发布策略和镜像摘要
    break 最终批准前驳回、撤回或超时
        A-->>P: 关闭申请，保留记录
    end
    loop 逐级完成目标环境的审批
        R->>A: 确认策略并批准
        A-->>R: 返回待审批或已批准
    end
    D->>A: 核对目标并领取已批准的申请
    alt 滚动升级
        D->>K: 更新单个 Deployment 的镜像
    else Helm 升级
        D->>K: 核对 Chart、Values 和修订号，执行升级
    else 金丝雀发布
        D->>K: 启动并观察金丝雀副本
        opt 金丝雀检查通过
            D->>K: 更新稳定副本，验证后缩容金丝雀组
        end
    end
    K-->>D: 返回 Pod 就绪状态和服务端点
    opt 健康检查失败
        D->>K: 尝试恢复原版本并复核
    end
    D->>A: 上报操作结果
```

操作机配置须与审批记录的发布策略一致。驱动检查 Pod 就绪状态和服务端点，失败时尝试恢复原版本。操作中断后，使用原发布账号重试原命令，先核对现场状态和已有回执。详见[生产发布与回退](docs/production.zh-CN.md)。

预发布另有两条内置路径。`stack` 用于本机 Docker Desktop 上的 DevOps 自身，`site` 可通过 Ansible 发布到单台 VM。其他站点目标需要自行接入受信适配器。

### 多服务分批发布

在「发布中心 → CD 流水线」的「权限」列[分别指定编辑和申请成员](docs/operations.zh-CN.md#cd-流水线权限)。名单只对当前具名 CD 生效。需要跨流水线保护同一目标时，请配置环境发布人。

在「发布中心 → 发布计划」为同一项目的 2 至 20 个服务[创建计划](docs/operations.zh-CN.md#多服务发布计划)，每项使用不同的 CD 和环境。全部申请获批后，由操作员分别启动部署并上报结果。例如，门户可以等 API 与后台任务都部署成功后再上线。

```mermaid
flowchart LR
    A[全部申请获批] --> B[部署 API]
    A --> C[部署后台任务]
    B --> D{两项部署是否仍然成功}
    C --> D
    D -->|是| E[部署门户]
    D -->|否| F[暂停并核对回执]
```

## 快速开始

以下步骤用于本机 Docker Desktop。部署到独立集群时，请使用 [HTTPS 网关与外部 PostgreSQL 安装指南](docs/cluster.zh-CN.md)。

### 启动控制台

准备支持原生 sidecar 的单节点 Docker Desktop Kubernetes、默认存储类、Git、Bash、Make、OpenSSL、Python 3.10 以上、[go.mod](backend/go.mod) 对应的 Go、Node.js 24、pnpm 11 和带 Kustomize 的 kubectl。脚本在 macOS 或 Linux 上执行，指定 `docker-desktop` 上下文和 `desktop-control-plane` 节点。

```sh
git clone https://github.com/eason2865/devops.git
cd devops
make verify contract guards manifests
make up
make status
make forward
```

保持端口转发运行，打开[控制台](http://127.0.0.1:18180)。首次安装没有预置项目。登录时使用 `.local/k8s/secrets/` 下对应文件中的令牌。

| 控制台显示名 | 令牌文件名 | 首个项目的建议配置 |
| --- | --- | --- |
| `admin` | `admin` | 创建项目，选择 `ops01` 作为首位维护者 |
| `ops01` | `maintainer` | 添加下面两名成员并分配角色 |
| `dev01` | `developer` | 开发者、发布者 |
| `qa01` | `tester` | 测试人员、审批人 |

内置管理员拥有所有项目的全部权限。普通账号需要加入项目才能访问交付数据。所有账号均禁止自审。环境可分别指定审批人和[发布人](docs/operations.zh-CN.md#环境发布人)。管理员也须加入项目并列入相应名单。申请和部署可由不同成员承担，具体操作仍由项目角色授权。

### 运行第一条流水线

在另一个终端进入仓库根目录，绑定当前 Git 提交。将 `1` 替换为实际项目编号。只绑定受信任的仓库。提交新代码后需要重新绑定。

```sh
python3 scripts/runner.py bind 1 stack
```

1. 使用 `dev01` 打开「流水线 → CI 流水线」，运行默认的 Kubernetes CI。展开「执行记录」中的构建，选择节点查看当次配置和生效参数。点击构建行的「日志」或节点旁的日志图标打开日志。控制台默认显示每个任务最后 16 KiB 日志，已回传的扩展日志最多可读 128 KiB。
2. 使用 `qa01` 在「流水线 → 质量报告」复检 ZIP 摘要、归档结构和 HTML。
3. 使用 `dev01` 为该构建提交预发布申请，再由 `qa01` 审批。申请、批准、下载预发布制品和上报新部署成功都要求同一制品的最新复检通过。

**只做构建检查**时，可新建「自由编排 · Archive CI」，添加「文件检查」并填写 `README.md`。运行成功后下载 ZIP，解压并查看 `artifact.bin` 中的 JSON 回执。脚本也可生成一个最大 1 MiB 的文件。

### 发布本仓库到本机

保持端口转发。在侧栏底部点击账号，打开「个人访问令牌」，用发布账号创建 PAT。将令牌保存到权限受限的文件，用环境变量 `PUBLISHER_TOKEN_FILE` 指向该文件。下面两个数字分别代表项目编号和已批准的单项发布申请编号。分批发布时，各服务分别使用自己的申请编号。

```sh
python3 scripts/deliver.py 1 1 < "$PUBLISHER_TOKEN_FILE"
```

如需回退，保留原镜像和操作机回执，用同一账号执行以下命令。回退只恢复工作负载，数据库迁移需独立处理。

```sh
python3 scripts/deliver.py 1 1 --rollback < "$PUBLISHER_TOKEN_FILE"
```

点击侧栏分组名称进入第一个有权访问的页面。点击右侧箭头展开或收起子菜单，当前页面保持不变。旧版控制台升级后，请先保存草稿，再刷新已打开的标签页。

## 使用指南

| 任务 | 相关文档 |
| --- | --- |
| 接入项目 | [远程仓库与 GitHub 推送](docs/git.zh-CN.md) · [项目变量](docs/variables.zh-CN.md) · [流水线编排](docs/pipeline.zh-CN.md) |
| 构建和发布 | [Job 执行与排查](docs/jobs.zh-CN.md) · [本机部署与运维](docs/operations.zh-CN.md) · [生产发布与 VM 预发布](docs/production.zh-CN.md) |
| 扩展集成 | [OIDC 与 OCI 仓库](docs/integrations.zh-CN.md) · [Jenkins、Redis、S3、BuildKit、Harbor 与 Grafana](docs/tools.zh-CN.md) · [OpenAPI 与 MCP](backend/api/README.md) |

在项目列表编辑项目可暂停新构建和重跑，已有任务继续执行。在「资源管理」登记集群和 VM，再到「发布中心 → 环境配置」绑定环境。导入 Kubeconfig 默认仅保存上下文名称，也可在浏览器中加密所选凭据。操作机私钥 `.local/k8s/secrets/deployment.pem` 应与数据库分开备份。

「服务状态」展示授权命名空间内的工作负载，节点列表依据观测到的 Pod 汇总。项目概览可携带项目和时间范围跳转 Grafana。点击铃铛可搜索消息、查看富文本公告和管理已读状态。

管理员可在「系统管理 → 用户」创建普通账号或重置登录令牌。重置会撤销该用户的会话及个人访问令牌。

## 版本与升级

使用附注标签固定发布版本。1.20.0 需要数据库迁移 001 至 057。先排空构建，完成迁移和授权，再更新 Worker 和 Job 镜像。生产环境仅支持 Kubernetes，已有不兼容的 CD 需要重新配置。启用 CD 编辑或申请名单、CI 编辑或运行名单、多服务发布计划、发布人限制或部署窗口前须停用旧 API 副本、Worker 和 Git 接收器。保留兼容迁移 057 的 API、前端和操作机脚本，旧版 API 可能放行受限下载。详见[迁移与回退](docs/migrations.zh-CN.md#升级到-057)。

升级期间暂停仓库同步和生产发布，统一更新控制台、全部 API 副本、Worker、构建 Job 镜像、已启用的 Git 连接器和操作机发布驱动。备份各操作机的生产发布领取记录。升级前先[备份并演练恢复](docs/operations.zh-CN.md#验证备份)，再按[迁移手册](docs/migrations.zh-CN.md)的顺序升级。内置流程面向受信任的仓库与操作机。Docker Desktop 可[同时备份交付文件](docs/operations.zh-CN.md#同时备份交付文件)。密钥、镜像和外部存储另行备份。独立集群需自行提供数据库、证书、密钥和持久卷保障。

本机安装采用单节点配置。公网入口、外部身份服务、高可用数据库和远程构建隔离需另外配置。

[贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [安全说明](SECURITY.md) · [Apache License 2.0](LICENSE)
