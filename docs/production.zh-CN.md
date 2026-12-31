# Kubernetes 生产发布与 VM 站点预发布

[滚动和金丝雀命令](../scripts/production.py)及 [Helm 命令](#helm-升级)由有权限的操作员按需执行。每份申请只发布一个容器的一个 OCI 镜像，支持一次正式发布和一次回退。审批通过后仍需显式执行。原有 [预发布流程](operations.zh-CN.md) 继续使用 staging 制品下载和本机发布驱动。

## 上线准备

1. 先完成[数据库迁移](migrations.zh-CN.md)。使用内部构建时，在同一项目内选择已通过最新复检的成功构建，登记其完整镜像引用，如 `registry.example.org/shop/web@sha256:<64位十六进制摘要>`。登记是发布人对来源的声明。审批人应核对仓库、摘要与构建来源，按组织策略验证镜像签名。
2. 发起生产申请，选择该构建已登记的镜像或[已获许可的外部镜像](#独立发布外部-oci-镜像)，按[目标环境的审批方式](operations.zh-CN.md#环境审批)交由其他人审核。每位审批人都要核对镜像和发布策略。启用[多级审批](operations.zh-CN.md#多级审批)后，各级共用同一份镜像、策略和许可快照。只有最后一级批准、申请状态为 `approved` 后才能占用申请。操作机配置中须绑定正确的 `environment_id`，不允许用默认通道替代受保护的环境。可按阶段设置[审批时限](operations.zh-CN.md#审批时限与撤回)，已过期或撤回的申请无法领取，需重新申请。若来源是内部构建，镜像和 ZIP 摘要分别固定。旧生产申请没有镜像绑定，需重新申请。生产驱动不下载 ZIP，也不接受额外传入的镜像。
3. 在「发布中心 → CD 流水线」选择生产终点的发布策略。操作员须在目标命名空间预建 Service 和对应的 Deployment。Service 仅选择本次发布的 Pod，禁止发布未就绪地址。Deployment 应启用 RollingUpdate，目标容器应配置 HTTP readinessProbe，旧镜像须使用同一仓库并固定到可拉取的摘要。
   - **[Helm 升级](#helm-升级)** 在操作机核验 Chart 和 Values 后升级已有 Release，使用 Helm 修订历史回退。
   - **滚动升级**用于单个 Deployment，至少一个副本。无需配置 `track`。由 Kubernetes 根据现有 `maxSurge` 和 `maxUnavailable` 分批替换，预留新副本所需容量。
   - **金丝雀发布**用于稳定组和金丝雀组共用一个 Service。两个 Deployment 的 `spec.selector.matchLabels.track` 和 Pod 标签分别为 `stable` 和 `canary`，容器名称和应用端口相同。稳定组至少一个副本，金丝雀组初始为零副本。默认 CD 和历史生产申请沿用此策略。
4. 使用滚动升级或金丝雀发布时，授予操作员对目标 Deployment 的 get 和 patch、目标 Service 的 get，以及命名空间内 Pod 和 EndpointSlice 的 list。滚动升级还需 list ReplicaSet，以核对 Pod 归属。用独立操作账号和受控 kubeconfig，不要把集群凭据交给构建任务。操作期间暂停其他同步和扩缩容工具。为同一目标保留一个写入方。
5. 通过服务端口转发连接本机控制台。发布 PAT 要有 `release.view`、`deployments.view`、`deployments.report`，外部接口规则需允许本人、项目、申请和部署记录接口。命名 CD 流水线还需允许 `GET /openapi/projects/{id}/environments`。默认连接 `127.0.0.1:18180`，可用 `DEVOPS_PORT` 指定本机转发端口。

通过 API 创建命名生产 CD 时，`rollout_strategy` 取 `helm`（Helm 升级）、`rolling`（滚动升级）或 `canary`（金丝雀发布）。新建时省略默认使用金丝雀。编辑生产 CD 时省略则沿用原策略。变更策略产生新版本，须重走前序阶段或为新版本申请镜像许可。非生产 CD 和所有非生产阶段的申请都应省略此字段。

使用内部构建或外部镜像发起生产申请时传入对应策略。审批人核对申请快照，批准滚动升级或 Helm 升级时须显式传入对应策略，遗漏或不匹配返回 `409 strategy_mismatch`。驳回时省略该字段。升级后请刷新所有旧页面。操作机占用申请时也须传入相同策略，并在操作集群前核对响应。生产申请或占用省略策略均按金丝雀处理，滚动升级或 Helm 升级申请不匹配时返回 409。部署上报沿用审批快照，无需再传策略。

## 绑定环境

环境和命名 CD 的 `delivery_mode` 表示驱动支持的制品类型。资源的“启用”仅表示允许引用该配置。操作员仍需核对连接、权限和实际部署目标。

展开资源或环境名称，可查看配置和关联环境。具备 `deployments.view` 权限时，可按环境查看最近一次部署或回退回执，点击编号进入部署记录。回执保留上报时的环境版本，旧版本会单独标明。资源页可查看[操作机上报的探测结果](operations.zh-CN.md#集群与虚拟机探测)。部署回执和探测都有时间范围，发布驱动仍须独立检查目标及应用健康。

| 目标 | 环境的 `delivery_mode` | 执行要求 |
| --- | --- | --- |
| Kubernetes 生产 | `image` | 使用已登记的构建镜像，或单阶段命名 CD 的外部许可镜像 |
| 非生产 Kubernetes，且上下文与命名空间为 `docker-desktop/devops` | `stack` | 仅支持 `local-stack@1`，使用本地 DevOps 部署驱动 |
| 其他非生产 Kubernetes 或非生产 VM | `site` | 仅支持 `local-site@1`，需配置受信站点适配器或下文的 VM 站点驱动 |
| 旧 VM 生产环境 | `unsupported` | 停用原 CD 和环境，改用 Kubernetes 生产环境 |

同一条 CD 的所有非生产阶段必须使用同一类制品。末尾追加 Kubernetes 生产阶段后，仍按前序阶段的 `site` 或 `stack` 模式筛选构建，生产阶段另需该构建的镜像。单独的生产 CD 使用 `image` 模式。创建不兼容的环境、CD 或提交不匹配的制品时，接口返回 `422 unsupported_deployment`。旧的不兼容路径显示为 `unsupported`，保留记录、驳回、失败上报和回退能力，禁止继续批准、领取和上报部署成功。

使用命名 CD 流水线进行 Kubernetes 生产发布时，请先[登记集群和环境](operations.zh-CN.md#管理资源与环境)。集群地址填写操作机的 kubeconfig 上下文名称，命名空间填写实际工作负载所在的命名空间。CD 流水线按顺序绑定环境，申请时选择本项目符合条件的构建。命名 CD 的申请固定制品来源、摘要、生产镜像（如适用）、CD 版本及环境路径。使用内部构建的发布和部署记录保留构建发生时的 CI 名称和版本，支持同时按 `pipeline_id` 与 `cd_id` 筛选。按 CI 筛选时不包含外部镜像。

同一次构建可以分别申请互相独立的目标环境。若多条 CD 指向同一环境，按环境 ID 共享一个待审批名额。默认发布没有环境 ID，按非生产、生产通道分别防重，与命名环境互不阻塞。重复提交会返回 `409 duplicate_plan`。已有申请批准或驳回后，可再次申请。若审批前 CD 或环境版本发生变化，请先驳回过期申请再重新提交。

操作机的生产配置文件必须指定与审批记录一致的 `environment_id`。驱动逐项核对环境 ID、名称、版本、启用状态、生产通道、Kubernetes 上下文与命名空间。工作负载和服务由操作机的受信配置指定，驱动核对对象名称、命名空间、工作负载身份及 Service 选择器。环境记录不能替换本地目标文件。此生产驱动只支持 Kubernetes。

具备发布资格的内部构建也可使用默认发布。默认发布没有命名环境，配置文件须省略 `environment_id`，由操作员核实目标文件和部署权限。命名 CD 申请不能使用默认发布配置。Archive CI 只用于构建和归档。

## 分批发布时选择申请

在[发布计划](operations.zh-CN.md#多服务发布计划)中展开对应批次，核对每项的申请号、环境、镜像和放行情况。以下命令都使用单项申请号。每个服务仍有自己的占用记录与恢复日志。若前序服务回退或被其他部署替代，停止启动后续服务，先核对已开始操作的实际结果。补报和回退沿用原账号与操作标识。

## 部署窗口与恢复

发布申请可附带一次性[部署窗口](operations.zh-CN.md#部署窗口)。提前审批后，操作机在窗口内执行。每次生产占用，包括原请求重试和 Helm 渲染后的最终复核，都以数据库时间判定。到期后停止新的占用。操作已经写入工作负载时，使用原发布账号、操作标识和账本核对实际状态并补报或恢复。不要为补报而再次部署。

## 多环境晋级

以「测试 → 验收 → 生产」为例，在[创建 CD 流水线](operations.zh-CN.md#创建-cd-流水线)时将测试、验收放入非生产通道，生产放在最后。每个阶段都需要独立申请、审批、执行和上报。先确认各目标都有适配的执行器，新增环境类型不会扩展下文部署驱动的适用范围。

1. 选择同一条启用的 CD 和一个通过复检的内部构建。在测试环境申请，审批通过后执行部署，确认部署成功已上报。
2. 使用相同构建编号和 CD 版本为验收环境重新申请，完成审批、部署和上报。重新构建同一提交会得到新编号，新编号需要从第一阶段开始。
3. 在生产环境申请时选择同一构建的已登记镜像。另一人批准后，按下文操作机流程占用申请、发布和上报。

每次晋级时，服务端按环境检查最近一次成功操作。记录必须是同一构建在同一 CD 版本、同一环境版本上的成功部署，且按路径顺序上报。回退、其他版本覆盖或重新部署前序环境都可能使后续阶段失去晋级资格。例如验收成功后又重新部署了测试环境，需要重新部署验收，才能申请生产。缺少有效前序记录时，申请会返回 `409 promotion_required`。修改或重新启用 CD 会更新版本，需从第一阶段重新开始。

通过[外部接口](../backend/api/README.md)创建 CD 时，用 `prerequisite_ids` 依次填写最多 99 个非生产环境 ID，`environment_id` 填最终环境 ID。更新时省略前序列表会保留原路径，传 `[]` 表示移除所有前序环境。发布时从 CD 返回的 `destinations` 选择本阶段，填写对应的 `environment_id`、`environment_version` 和 `target`。省略环境 ID 会选择最终环境，仍需满足晋级条件。发布申请中的 `cd_path` 保存当时的完整路径。

## 独立发布外部 OCI 镜像

已有外部流水线的团队可将已获许可的镜像交给单阶段的命名 Kubernetes 生产 CD。需完成[迁移至 055](migrations.zh-CN.md#升级到-055)并升级全部 API 实例及操作机脚本。外部镜像没有内部构建编号，不能用于多阶段晋级。此入口不会创建 CI、构建记录、复检结果或 ZIP 文件，也不改变内部构建的门禁。

1. 由独立操作员核实仓库、发布者、镜像签名及扫描结果，确认精确摘要与生产配置允许的仓库匹配。平台只记录核验凭据的引用，不会自动验签或扫描。不得在核验说明中填写密钥、带签名的链接或敏感信息。
2. 通过[许可命令](../scripts/image_permit.py)登记一个镜像摘要。必填项目 ID、CD ID、完整镜像、CD 版本、环境版本和核验说明。限小写全限定域名、可选端口、精确仓库路径与 SHA-256 摘要，不接受标签或通配符。有效期 1 至 720 小时，默认 24 小时。示例中的摘要和 ID 需替换为真实值。

```bash
python3 scripts/image_permit.py grant 1 3 \
  registry.example.org/shop/web@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
  --cd-version 2 --environment-version 4 --evidence 'Verification ticket 302' --hours 24
```

命令输出许可 ID、CD ID、镜像及到期时间，并记录数据库账号和操作机用户名。默认使用 Docker Desktop 的 `devops/db-0`。外部数据库需安装 `psql`，在 `grant` 或 `revoke` 前加 `--host db.example.org --ca /secure/ca.crt --passfile /secure/pgpass --user operator`。连接使用 5432、devops 库和 `verify-full`。密码文件仅允许本人读写。使用独立管理账号，禁止把发放和撤销权限授予 API 或 Worker。

3. 在发布申请中选择命名生产 CD、外部 OCI 镜像和对应许可。外部调用需具备 `release.create`，并允许 `GET /openapi/projects/{id}/cd_pipelines/{cd_id}/images` 和原有发布申请接口。申请示例为以下 JSON。

```json
{
  "target": "production",
  "source": "external",
  "cd_id": "3",
  "cd_version": "2",
  "environment_version": "4",
  "permit_id": "7",
  "image": "registry.example.org/shop/web@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "reason": "上线已核验的外部版本"
}
```

4. 由另一人复核许可及对应证据后审批，按下文执行生产部署。提交、审批及部署成功上报均会检查许可。环境或 CD 版本变化、许可过期或撤销后，旧申请无法继续发布。可驳回旧申请，登记新许可后重新申请。撤销示例为 `python3 scripts/image_permit.py revoke 1 7`，参数依次为项目 ID 和许可 ID。撤销不会自动更改运行中的工作负载，已发布版本仍可按部署记录回退。

## 使用加密导入的集群凭据

只登记上下文时沿用操作机现有 kubeconfig。使用加密凭据时，在执行发布的操作机准备独立 Python 环境。

```sh
python3 -m venv .local/deploy-env
.local/deploy-env/bin/python -m pip install jwcrypto==1.6.4
```

用该解释器执行下文的生产命令。首次 `make init` 生成私钥 `.local/k8s/secrets/deployment.pem`，权限为 0600，集群 ConfigMap 只保存公钥。恢复操作机时先还原原私钥，丢失后已有密文无法解密。

向集群管理员独立核实集群身份，在下文目标 JSON 额外填写 `api_server`（HTTPS 地址，不含末尾斜杠）和 `ca_sha256`（对 `certificate-authority-data` 做 Base64 解码后，按原始字节计算 SHA-256，使用小写十六进制）。不要直接信任待导入文件提供的值。操作机校验项目、上下文、地址与 CA，再用权限为 0600 的临时文件运行 kubectl，结束后自动清理。

令牌需获准访问 `GET /openapi/projects/*/releases/*/kubeconfig/download`，持有人须有 `release.view`、`deployments.view` 和 `deployments.report`。仅已批准且关联有效集群环境的生产申请可下载密文。凭据续期也影响旧申请的回退，务必保留有效的部署权限。

启用[环境发布人](operations.zh-CN.md#环境发布人)限制后，部署账号须在申请快照内并持续具备项目部署权限，操作机的 PAT 还须获准访问 `GET /openapi/me`。领取密文前，未占用的申请要匹配当前 CD 和环境版本。占用后仅允许原操作人领取，以便停用 CD 后仍能恢复或回退。撤销账号权限会阻止领取、重试占用和新回执。发生中断时先恢复原账号的项目成员身份和角色，再用原操作日志重试。

## 生产申请占用

先按[迁移手册](migrations.zh-CN.md)升级到 055 并更新全部 API 实例和操作机脚本。升级前暂停新发布，尽量让旧操作结束。PAT 白名单须允许 `POST /openapi/projects/{id}/releases/{release_id}/claim`，调用账号需有 `deployments.report`。内置驱动会在第一次改动工作负载前占用申请。每份生产审批仅允许一个发布账号、一个操作 ID 和一个目标指纹。同一账号在另一台机器发起新操作也会冲突。

操作机在 `.local/production/claims/` 持久保存随机操作 ID。将该目录与目标文件一同私密备份。中断后使用原账号、相同目标文件和原操作机重试。更换操作机时先停止旧进程，再还原备份，切勿让两台机器共用活动日志。占用不会按时间自动转给其他人。遇到 `409 deployment_claim_conflict` 先检查原操作机、目标及部署记录，不能用新的随机 ID 重试。

自建驱动调用占用接口时，提交审批中的完整 `image`、随机生成且持久化的 `operation_id`（32 位小写十六进制）和 `target_fingerprint`（64 位小写十六进制，绑定配置、工作负载及服务身份、原镜像）。核对 201 响应的操作 ID 和指纹后再改集群。每次重新检查占用使用新的 HTTP 幂等键，业务操作 ID 保持不变。上报生产结果时，`Idempotency-Key` 必须为 `<operation_id>-<action>-<status>`。同一上报重试复用原键和内容。回退后只能重放已确认的回执，不能再追加上线成功。

升级前已批准且存在未完成操作的申请可按原日志补占用。驱动先将稳定 Deployment 注解中的原操作 ID 保存到本机，再申请占用。若本机已有不同标识，驱动会停止。请核实原操作机、备份和集群注解，不要删除冲突文件或重新生成标识。补占用成功后，驱动在注解中标记已占用，后续重试必须使用原机记录。

仅恢复旧版本时，`recovery_only=true` 允许在门禁已关闭时补占用，此类占用不能上报新的发布成功。已上报的历史部署沿用原操作 ID 和发布账号回退。若旧驱动已完成补占用却未保存本机标识，先在原操作机核实原注解与数据库占用记录。尚无回执且操作仍未完成时，使用升级后的驱动按原恢复意图重试，再重新备份。已有回执时不要重新发布来生成备份文件。

## Helm 升级

[Helm 操作机驱动](../scripts/helm_release.py)用于升级已有的命名 Kubernetes 生产 Release。使用 Helm 4 和 kubectl，已在 Helm 4.3.0 验证。首次安装、跨 Chart 迁移、Hook、CRD、额外资源和多容器不在此驱动范围内。

1. 使用独立命名空间，暂停其他发布、调谐和扩缩容工具。新旧 Chart 都应只管理一个同名的 RollingUpdate Deployment 和一个 Service。Deployment 只含一个应用容器，无初始化容器，具备 HTTP 就绪探针。Service 只选择此 Deployment。新旧镜像都固定到同一仓库的摘要。操作员需具备工作负载与服务的读取和更新权限、Pod、ReplicaSet 和 EndpointSlice 的读取权限，以及 Helm 读写该命名空间发布历史所需的 Secret 权限。
2. 准备受信、可重复渲染的本地 Chart 压缩包和完整 Values 文件。预先审核依赖和模板，避免随机值、时间函数和运行时查询。操作机使用 `--reset-values`，镜像键接收带摘要的完整引用。文件中不要包含明文密钥。多次服务端预览和实际写入分开执行，无法原子锁定整个集群。
3. 创建或编辑以生产环境为终点的 CD，选择「Helm 升级」。填写 Release、Chart、语义化版本和镜像键。选择文件时浏览器本地计算 SHA-256，仅提交摘要，也可粘贴 `sha256:` 加 64 位小写十六进制。Chart 最大 16 MiB，Values 最大 1 MiB。修改任一文件后须更新 CD、重新申请并审批。
4. 接口调用只在创建或变更 CD 时传入下例的 `rollout_strategy` 和 `helm`。生产申请、批准和占用均显式传 `"rollout_strategy": "helm"`，服务端从 CD 版本冻结配置。审批人核对镜像、Release、版本、镜像键与两份摘要。驳回及非生产阶段均省略策略。操作机私有文件 `.local/production/helm.json` 使用以下结构，替换示例中的标识、文件绝对路径、资源名和摘要。

```json
{
  "project": "12",
  "environment_id": "7",
  "context": "production-cluster",
  "namespace": "shop",
  "stable": "web",
  "container": "web",
  "service": "web",
  "repository": "registry.example.org/shop/web",
  "rollout_strategy": "helm",
  "chart_file": "/srv/releases/web-1.2.3.tgz",
  "values_file": "/srv/releases/production.yaml",
  "helm": {
    "release": "shop",
    "chart": "web",
    "version": "1.2.3",
    "image_key": "image.ref",
    "chart_digest": "sha256:<chart archive digest>",
    "values_digest": "sha256:<values file digest>"
  }
}
```

以下两条命令分别预览和执行申请 34。预览校验现场、审批、文件及服务端渲染，输出修订号、镜像与清单摘要，不占用申请。正式执行时在写入前重新校验门禁，核对 Helm 版本和记录的清单，并验证 Pod 的归属、就绪状态、实际镜像及 Service 端点。

```sh
python3 scripts/helm_release.py .local/production/helm.json 34 --preview < "$PUBLISHER_TOKEN_FILE"
python3 scripts/helm_release.py .local/production/helm.json 34 < "$PUBLISHER_TOKEN_FILE"
```

- **回退**。确认原进程已停止，使用同一账号和目标文件执行 `python3 scripts/helm_release.py .local/production/helm.json 34 --rollback < "$PUBLISHER_TOKEN_FILE"`。驱动根据发布前修订号恢复清单及配置，并核对旧镜像和端点。不会回退外部数据库或其他系统。
- **中断**。本机 `.local/production/claims/` 保存操作标识和 `helm-项目编号-申请编号.json`。备份时另行保留原文件、目标配置和集群中的 Helm 历史。上报中断后原样重试，已生效的修订只核验和补报。遇到 `pending-upgrade` 时先检查原操作机和 `helm history`，不要同时运行多个执行端。
- **失败**。已确认归属的失败修订、就绪超时或成功上报时门禁关闭会触发恢复尝试。若目标被替换、修订或清单摘要不符，驱动拒绝覆盖，请先核对现场并恢复原操作记录。恢复后重新上线需要新的发布申请。

## 执行

下文适用于滚动升级和金丝雀发布。执行 Helm 申请请使用上方的专用命令。

在操作机创建私有文件 `.local/production/shop.json`。配置文件应由操作员维护，禁止从构建产物中载入。把示例的项目、环境 ID、集群上下文、命名空间、工作负载名称和允许的仓库替换为实际值。仓库必须精确匹配，禁止标签和通配符。

```json
{
  "project": "12",
  "environment_id": "7",
  "context": "production-cluster",
  "namespace": "shop",
  "service": "web",
  "stable": "web",
  "canary": "web-canary",
  "container": "web",
  "repository": "registry.example.org/shop/web",
  "observe_seconds": 60,
  "timeout_seconds": 180
}
```

以上为金丝雀配置。滚动升级时删除 `"canary": "web-canary",` 这一行，在原位置填入 `"rollout_strategy": "rolling",`。`stable` 仍填唯一的 Deployment 名称，`environment_id` 为已批准的命名环境。旧申请重试或回退须保留原文件，给旧配置补上默认策略也会改变目标指纹。

以下示例发布项目 12 的生产申请 34。需要恢复原镜像时再执行第二条命令。PAT 仅从标准输入读取。

```sh
python3 scripts/production.py .local/production/shop.json 34 < "$PUBLISHER_TOKEN_FILE"
python3 scripts/production.py .local/production/shop.json 34 --rollback < "$PUBLISHER_TOKEN_FILE"
```

滚动升级时，驱动在占用前后核对原服务端点和 Pod 所属的 ReplicaSet、Deployment，在同一次写入中记录操作注解并替换镜像。待新副本就绪、服务端点匹配后持续观察，通过后上报结果。切换期间可能同时有新旧副本接收请求。

金丝雀发布时，驱动先启用一份金丝雀副本，等待 Deployment 观测到当前版本、全部副本就绪可用，并核对 Service 全部就绪端点。每个就绪端点都必须指向已核验的稳定组或金丝雀组 Pod，且镜像与当前阶段匹配。额外就绪端点或缺少 Pod 引用均无法通过检查。持续观察通过后，重新确认审批和质量状态，切换稳定组，待就绪后缩回金丝雀并再次观察。每次等待上限由 `timeout_seconds` 指定，每次观察时长由 `observe_seconds` 指定。

灰度比例由就绪副本数近似决定。例如 9 个稳定副本加 1 个金丝雀副本约占十分之一。长连接、会话亲和与负载策略会影响实际流量。HTTP 探针和真实端点判定不包含业务错误率或延迟指标。需要精确权重或 SLO 分析时，应另接流量治理和指标控制器。

## 故障和重试

- 若进程在 `canary` 或 `promoting` 阶段中断，需要立即停止上线时，确认原进程已退出，再执行同一命令并加 `--rollback`。驱动先记录中止决定并恢复原镜像，如有金丝雀则缩回，核验就绪后记录发布失败和回退成功。恢复中断时继续用相同命令重试。

- 稳定 Deployment 的 `delivery.devops.local/operation` 注解保存执行阶段、原镜像和操作标识。新申请记录 Service UID 和完整 spec 的摘要，旧操作记录仍按 Service UID 与选择器校验。驱动对工作负载 UID、配置摘要及资源版本进行校验，发现第三方修改时停止覆盖。不要删除注解或在运行期间更换目标配置。
- 健康检查超时、观察期失去就绪、质量门禁拒绝或发布目标变更时，驱动尝试恢复原镜像，并在金丝雀模式下将金丝雀副本数恢复为零。验证恢复后分别记录发布失败与回退成功。回退仍校验原环境 ID、上下文、命名空间和操作记录，允许原 CD 或环境已经停用。原镜像不可用、权限失效或集群故障可能阻止恢复。先恢复目标可用性与访问，再由原发布账号原样重试。命令在操作机运行，进程被终止后需要重新执行才能继续。
- 健康检查超时或观察期间失去就绪时，先看操作机输出和部署失败详情。若最后一次检查发现异常 Pod，摘要会给出组别、Pod 名和已知状态码，例如 `canary pod=web-canary-7d89b7d9-sqkj8 reason=ImagePullBackOff`。摘要在缩容前写入操作注解，恢复重试时沿用，不记录原始事件、拉取地址或认证错误正文。未识别到具体原因时仅记录健康检查结果。
- 遇到 `ErrImagePull` 或 `ImagePullBackOff`，核对该摘要是否仍存在、节点能否访问仓库并信任其证书，以及工作负载的镜像拉取凭据是否有效。操作机能访问仓库不能证明节点可拉取。若已自动恢复，请在修复后重新提交审批。若停在 `restoring`，先确认原镜像可拉取，再重试原命令。
- 上报时网络中断会保留当前阶段。使用相同账号、目标文件和申请号重试，驱动重新确认现场健康后再上报，服务端按持久化幂等键返回原记录。如果发布停在 `report` 且需要立即恢复旧镜像，可直接执行 `--rollback`。驱动只上报核实后的回退结果，并在详情中标记原上报结果未确认。回退记录中的 image 指原批准镜像，恢复目标写入详情。已完成回退或自动恢复后，重新上线须使用新的发布申请。
- 发布命令返回非零时先检查目标 Deployment、EndpointSlice 和发布记录。上报记录来自受信任的执行端，控制台不持有集群访问权限。此命令仅变更工作负载镜像、金丝雀副本数与执行注解，不回滚数据库或外部配置。

## 预发布驱动的目标范围

[本机预发布驱动](../scripts/deliver.py)只将 `stack` 构建部署到 Docker Desktop 的 `docker-desktop` 上下文和 `devops` 命名空间。命名 CD 指向其他集群、虚拟机或命名空间时，内置驱动拒绝执行。预发布部署成功上报收到明确的 `409 delivery_changed` 时，内置驱动按原记录核对现场并尝试恢复。

切换前逐个原子比对 Pod 模板。若预发布切换失败，驱动会先把恢复方向写入 `applying-*.json`，再恢复原 Pod 模板。若恢复中断，保留日志并以原账号重试原命令。每个模板都必须匹配该操作切换前或切换后的快照。发现其他变更时暂停，由操作员核对，避免覆盖他人的配置。确认原工作负载、网关和项目访问都已恢复后才上报失败。原命令仍返回非零，表示该次切换未完成。

对于 `site` 站点，VM 可使用下文的 Ansible 驱动。自行集成受信适配器时，请调用 `deliver.promote` 并同时传入 `site_handler` 和 `site_target`。目标字典从操作机配置读取，包含项目编号字符串 `project`、资源类型 `kind`（`kubernetes` 或 `vm`）、集群上下文或主机名 `address`、命名空间 `namespace`（VM 传空字符串）。命名 CD 还要求传入匹配的 `environment_id`。适配器必须使用相同的目标执行部署，自行验证就绪、处理部分成功和异常恢复。目标记录保存在操作机，回退要求原记录和目标一致。

## VM 站点预发布与回退

[Ansible 驱动](../scripts/ansible.py)从独立操作机执行[固定的 playbook](../deploy/ansible/site.yml)，每次只向一台 VM 发布一个 `site` 构建中的 `index.html`。仅支持命名 CD 的预发布环境。此方式不执行项目内的部署脚本，不支持多主机灰度、生产镜像或 `stack` 部署。

1. 在项目中登记 VM 主机名或 IPv4 地址，创建并启用关联的预发布环境，然后将 CD 指向该环境。选择通过复检的站点制品，提交申请并由另一名有权限的用户批准。
2. 操作机安装 `ansible-core` 并保证 `ansible-playbook` 在 PATH 内。配置 SSH 密钥或代理，预先核对并登记主机密钥。使用非 root 部署账号，不提权。目标机需有 Python 3、可写的站点目录和已上线的普通文件 `index.html`。原页面和新页面都应为不超过 1 MiB 的非空 UTF-8 HTML。站点必须通过本机回环地址上的 HTTP 端口直接提供 `/index.html`，不重定向、不改写内容。
3. 启动到控制台的本机端口转发。操作员应有 `pipeline.view`、`release.view`、`release.download`、`deployments.view`、`deployments.report`。PAT 规则要允许读取当前账号、项目、环境、构建、发布申请、批准的制品和部署记录，并允许上报部署记录。
4. 由操作员在控制台和源码仓库之外独立维护静态清单，例如将以下内容存入操作机受保护的 `.local/ansible/shop.json`。项目、环境和地址要与审批目标一致。仅支持单个 `devops_site` 条目和以下字段，不接受额外变量、插件或命令行主机参数。

```json
{
  "all": {
    "hosts": {
      "devops_site": {
        "project_id": "12",
        "environment_id": "7",
        "ansible_host": "shop-staging.example.org",
        "ansible_user": "deploy",
        "site_root": "/srv/shop",
        "probe_port": 8080
      }
    }
  }
}
```

以下示例执行申请 34。最后一条命令仅在成功发布后需要回退时执行。

```sh
chmod 600 .local/ansible/shop.json
python3 scripts/ansible.py .local/ansible/shop.json 34 < "$PUBLISHER_TOKEN_FILE"
python3 scripts/ansible.py .local/ansible/shop.json 34 --rollback < "$PUBLISHER_TOKEN_FILE"
```

驱动核对审批、目标和 ZIP 摘要，先备份原页面，再原子替换目标文件并比对 HTTP 响应和远端文件的 SHA-256。操作期间只允许一个操作机写入该站点。妥善保管 `.local/ansible/<项目编号>-<发布申请编号>/` 中的状态和新旧页面。目录丢失后不能直接用该驱动回退。

- 回执丢失或进程中断时，使用原操作账号、清单和命令重试。已验证的发布和回退沿用原幂等键补报，无需再次覆盖页面。
- 发布过程中校验失败或上报时服务端明确拒绝质量或环境门禁，驱动尝试恢复原页面并再次验证，确认恢复后上报发布失败。目标内容被第三方改动或恢复验证失败时停止，先人工核对站点和操作记录。
- 回退时仍需核对原项目、环境和主机。回退成功后要重新上线，需重新提交发布申请。
