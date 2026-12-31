# Git 仓库绑定与 GitHub 推送触发构建

项目配置决定哪些推送可以构建。操作机运行 GitHub 接收器，验证签名、读取可信仓库并绑定源码。API 用操作机的个人访问令牌创建构建，Worker 继续按现有流程调度 Kubernetes Job。触发构建不自动发布，也不跳过复检和审批。

## 在控制台同步远程仓库

项目管理中的仓库页可登记最多 64 个 HTTPS 仓库。`pipeline.view` 或 `project.manage` 可查看，只有 `project.manage` 可变更、探测和同步。接口仅限控制台会话。一次选定一个主仓库和最多 8 个附加仓库。项目默认绑定供默认流水线和所有未设置独立来源的流水线使用。为命名流水线设置独立绑定后，切换项目默认绑定不会改变它的源码。

先完成[数据库迁移](migrations.zh-CN.md)并更新数据库授权。升级期间暂停仓库同步，先更新 Worker 和 Git 容器，再启用新版控制台和 API。

为受信仓库安装 Worker 的可选 Git 容器。将下列 JSON 保存在仓库外的权限为 0600 的文件中，把绝对路径赋给 `GIT_RULES`。每个主仓库和附加仓库都需要单独授权，项目编号和完整 URL 必须逐字匹配。私有仓库可在同一对象中加 `username` 和最小只读权限的 `token`。使用内部 CA 时在创建 Secret 的命令上加 `--from-file=ca.crt=/path/to/ca-bundle.pem`，证书包应覆盖所有获准主机。

```json
[{"project":1,"url":"https://github.com/eason2865/devops.git"}]
```

在本机安装后执行以下命令，已有 Secret 时由运维更新，避免覆盖其他项目。其他集群请将补丁中的镜像改为仓库中固定摘要的镜像并核对命名空间。

```sh
docker build -t devops-git:local deploy/git
PYTHONPATH=scripts python3 -c 'import kube; kube.check_local(); kube.import_images(["devops-git:local"])'
kubectl --context docker-desktop -n devops create secret generic devops-git --from-file=repositories.json="$GIT_RULES"
kubectl --context docker-desktop -n devops patch deployment/worker --type=strategic --patch-file deploy/git/worker-patch.yaml
kubectl --context docker-desktop -n devops rollout status deployment/worker
```

### 临时构建

需要验证多个仓库中的改动时，进入「流水线 → 执行记录」，点击运行按钮，选择 CI 并勾选「临时选择分支或标签」。此功能要求已同步的远程仓库、可用的 Git 连接器，以及同一账号的 `pipeline.view`、`pipeline.run`、`project.manage` 权限。仅有操作机本地绑定时没有此选项。请选择可信提交，任务会执行选定版本的代码，并读取该流水线的非敏感参数。

1. 为主仓和各附加仓库搜索分支、标签或提交号。需要最新列表时，点击对应仓库的「重新探测」。引用指向新提交后须重新选择，不能直接沿用旧选择。
2. 确认构建后，执行记录先显示「正在拉取源码」。Worker 按已授权的地址取回源码，逐仓核实提交。拉取阶段不占构建执行名额。失败或取消不会切换默认绑定或回退到其他版本。可以在「执行记录」用分支或标签搜索，展开核对各仓库的引用、提交和本次实际归档摘要。
3. 临时构建仅供 CI 验证，允许下载和复检，禁止登记发布镜像、提交发布和直接重跑。再次执行时重新选择。需要发布时，先将审核通过的版本同步为正式绑定，再发起常规构建。

`POST /api/projects/{id}/runs` 中的 `source_ref`、`archive_sha` 仍使用当前绑定，`pipeline_version` 必填。另传 `runtime_sources`，包含主仓的 `repository_id`、`ref`、`commit` 及完整 `extra_sources` 数组。附仓逐条传原编号、原别名和新的引用及提交，单仓传 `[]`。不能改仓库、增删附仓或更换别名。PAT 和推送事件不能指定临时来源。

若收到 `409 ref_changed`，请重新探测并确认提交。若为 `409 source_changed`，重新打开构建弹窗核对绑定。提交后发生引用移动、撤权或连接失败，可在本次运行中查看失败原因。Worker 中断后，未完成的拉取可在 100 秒租约到期后重新领取。排队总时限为 20 分钟。每种源码组合可能新增一份不超过 32 MiB 的归档，需监控交付卷容量。编译包清理不会删除源码归档。

### 同步一条流水线的源码

先在仓库页逐一测试连接，再从已探测的分支和标签中选择引用。同一组合中的仓库必须在同一项目中启用，主仓库与各附加仓库编号不能重复。命名流水线的构建类型必须与主仓库一致，通用归档流水线可以使用任意类型的主仓库，仍然只产出归档。附加仓库没有模板类型限制。工作区目录和别名规则与下节操作机绑定一致。

新建 CI 时，拥有 `pipeline.view`、`pipeline.edit` 和 `project.manage` 的用户可在画布的「源码」节点选定主仓库及附加仓库，分别设置分支或标签。「应用到画布」只更新草稿。首次保存时 `POST /api/projects/{id}/pipelines` 可携带以下 `source` 对象，`version` 取自主仓库行，`ref` 和 `commit` 取自最近一次探测。以下为字段示例，请换成已确认的仓库和提交。

```json
{
  "repository_id": "12",
  "version": "4",
  "ref": "refs/heads/main",
  "commit": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "extra_sources": [
    {
      "repository_id": "15",
      "alias": "shared",
      "ref": "refs/tags/v3.2.0",
      "commit": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
  ]
}
```

- `source` 仅限控制台新建时提交，PAT 不能绑定仓库。省略 `source` 表示继承项目来源，需要项目已有源码。省略 `extra_sources` 表示只选主仓库。
- `201` 表示编排和同步请求在同一事务中保存成功，若校验或入队失败则都不保存。首次独立绑定成功前 `source_required` 为 `true`，构建选项为空，运行返回 `409 source_required`。此期间不会回退到项目默认来源。
- 打开该 CI 的「源码」节点查看进度。`GET /api/projects/{id}/repositories?pipeline_id={pipeline_id}` 在首次绑定完成前返回 `source_required`、`source_pending` 和本次请求的附加仓库别名 `source_aliases`。项目管理者还能查看 `source_request` 和 `source_error`。
- 首次同步或重试进行中，编辑编排返回 `409 source_busy`。同步失败后，拥有 `pipeline.edit` 的用户可以修改并保存任务，任务只能引用主仓库或 `source_aliases` 中的别名。移除某个附加仓库前，先更新引用它的任务。
- 保存编排不会重新拉取源码。拥有 `project.manage` 的用户应在「源码」节点核对各仓库版本并点击「重新同步」。分支已移动时，先重新测试连接再选择版本。无需重新创建 CI。

控制台使用 `GET /api/projects/{id}/repositories?summary=true` 轮询仓库状态和引用数量。用 `?repository_id=仓库编号` 加载单个仓库的分支和标签，版本与列表不一致时须刷新再确认。请求追加 `pipeline_id` 后，响应中的 `binding` 返回该流水线的独立绑定，含主仓库编号、引用、提交、附加仓库清单和 `archive_sha`。未独立绑定时返回 `null`。省略流水线编号或传 `default` 时读取项目默认远程绑定，操作机绑定不关联远程仓库编号。列表行的 `active`、`ref` 和 `commit` 始终表示项目默认主仓库。

同步窗口打开时保存同一目标的 `data.binding_sha`，提交时用双引号包围后放入 `If-Match` 请求头。项目默认目标包含操作机绑定的摘要。命名流水线只检查自己的独立绑定，继承项目源码时发送 `If-Match: ""`。若其他人已切换绑定，服务返回 `409 source_changed`，请重新打开窗口确认。旧客户端可省略此请求头，此时只检查仓库版本及入队后的绑定变化。

例如，向 `POST /api/projects/12/repositories/4/sync` 提交以下请求，可为流水线 7 固定主仓库 4 和附加仓库 9。请使用实际探测结果替换示例版本和提交号。

```json
{
  "version": "4",
  "pipeline_id": "7",
  "ref": "refs/heads/main",
  "commit": "1234567890abcdef1234567890abcdef12345678",
  "extra_sources": [
    {
      "repository_id": "9",
      "alias": "shared",
      "ref": "refs/tags/release",
      "commit": "abcdef1234567890abcdef1234567890abcdef12"
    }
  ]
}
```

- 每次同步都提交需要保留的完整附加仓库列表，传 `[]` 可改回单仓。已有附加仓库时省略列表会返回 `409 extra_sources`。命名流水线的任务仍在引用某个别名时，请先修改任务。恢复继承项目默认绑定时，调用 `DELETE /api/projects/{id}/pipelines/{pipeline_id}/source`，请求头 `If-Match` 填当前独立绑定的 `archive_sha`。
- `202` 表示已入队，请继续查询主仓库的 `state` 和 `error`。每个项目一次只能执行一个同步。使用目标绑定的构建正在排队或执行时无法切换该绑定。同步失败保留上一份绑定，已冻结的构建记录不变。
- Worker 在同一个 75 秒拉取时限内逐仓核实提交，合并后校验归档摘要和附加仓库清单，再一次性更新绑定。任一引用移动时重新探测相关仓库。含软链接、特殊文件或主仓库占用保留路径 `.sources` 的多仓归档将返回 `invalid_archive`。

Git 容器仅监听 Pod 回环地址，Worker 的 Kubernetes 令牌单独挂载。重新创建 Worker 时请重新应用补丁。Worker 在写入前复核操作权限和源版本。探测最多接受 2000 条分支和标签，原始列表上限为 1 MiB。只列出完整名称不超过 240 字节的 UTF-8 引用。探测失败、引用已移动或权限撤销时清除旧列表，重新探测后再同步。每份原始归档和合并后的源码包上限均为 32 MiB。操作机更换绑定时，排队或拉取中的旧同步会失效，即使只更换了构建模板。停用仓库会阻止新的远程操作，已绑定的快照仍可使用。修改当前仓库地址、类型或删除前须先切换来源。

远程同步与 GitHub 接收器均可更新主源码，请为同一项目选定一个写入方。手动切换前先暂停接收器。本机预发布另需在操作机审核相同仓库并检出对应提交，再按下节绑定相同来源，交付驱动会独立核对本地记录。不要给不可信仓库授予构建权限。


## 在操作机绑定主仓库和附加仓库

先完成[数据库迁移](migrations.zh-CN.md)，再由可信操作机按确定的提交准备每个仓库。主仓库提供流水线执行入口。允许额外绑定最多 8 个 Git 仓库，单仓用法不变。以下命令将项目 12 的站点、共享代码和接口定义打成一份可追溯的源码包。

```sh
python3 scripts/runner.py bind 12 site \
  --repository /srv/git/web \
  --extra-source shared=/srv/git/shared \
  --extra-source contracts=/srv/git/contracts
```

| 工作区位置 | 来源 | 版本 |
| --- | --- | --- |
| `./` | 主仓库 `web` | 主仓库 HEAD，推送触发时为签名事件对应的提交 |
| `.sources/shared/` | 别名 `shared` | 绑定时的提交 |
| `.sources/contracts/` | 别名 `contracts` | 绑定时的提交 |

- 操作机只归档已提交的文件。附加仓库参数应指向可信本地 Git 工作区根目录。别名由小写英文字母开头，可包含小写字母、数字、短横线和下划线，长度为 1 至 32，不能重名。主仓库根目录的 `.sources` 保留给多仓构建。合并后 tar 最多 32 MiB，只接受普通文件和目录，不递归检出子模块。
- 对每个附加仓库按别名固定完整提交号。主仓库提交、附加仓库清单和源码一起计入归档 SHA-256。操作机不向平台上传本机路径、Git URL 或凭据。工作区内的构建代码可读取所有附加仓库内容，请仅绑定同一信任范围内的源码。
- 在**仓库管理**查看绑定的别名、工作路径、提交和组合摘要。打开**运行记录**查看某次执行保存的版本。控制台发起多仓构建时自动带上摘要。API 客户端先读取 `GET /openapi/projects/{id}/build_options?pipeline_id=流水线编号` 的 `sources[0]`，再向 `POST /openapi/projects/{id}/runs` 提交同一 `pipeline_id` 以及 `source_ref`、`template_ref` 和 `archive_sha`（取该条目的 `sha`）。若收到 `409 source_changed`，请重新读取并确认版本。
- 附加仓库的提交不会单独触发 GitHub 接收器。主仓库收到推送时，接收器复用上次成功绑定的附加源码和版本。请保管好操作机的 `.local/delivery/sources`。修改附加仓库版本前，暂停接收器，等待当前构建结束，再重新绑定并列出所有要保留的附加仓库。省略所有 `--extra-source` 会恢复单仓。重绑后原记录仍可查看，原源码摘要与当前绑定不一致时不能重跑。
- `python3 scripts/runner.py sync 12` 从操作机已保存的归档重传原绑定，不读取新的 HEAD。

## 设置项目

1. 在 **仓库管理 → GitHub → 配置推送触发** 填写 `owner/repository`，例如 `example/service`。仓库名统一转为小写，不能填写 URL、密钥或本地路径。修改需要 `project.manage`，同时编辑时以先保存的版本为准。
2. 分支填 `main, release/*`，标签填 `v*`。每类最多 16 项，留空即忽略该类。名称区分大小写，支持英文、数字、点、下划线、短横和斜线，长度不超过 200。只支持精确匹配或末尾的 `*`，它能匹配多层路径。建议只选受保护的分支和标签。
3. 勾选自动构建并保存。首次使用默认关闭。暂停项目新构建时也会停止接收新的推送构建。仓库管理卡片可刷新查看最近由该仓库触发的构建编号和完整引用。

## 准备可信操作机

沿用[运维指南](operations.zh-CN.md)的操作机、集群上下文、Worker 凭据和源码目录。需要支持 `fcntl` 和 SQLite 的 Python 3、Git 以及 kubectl。先通过独立终端保持 `make forward` 运行。默认 API 地址为 `127.0.0.1:18180`，改端口时为两边设置相同的 `DEVOPS_PORT`。

操作机必须预先有可信 Git 克隆，`origin` 只接受 `https://github.com/owner/repository.git`、`git@github.com:owner/repository.git` 或 `ssh://git@github.com/owner/repository.git` 等标准地址。私有仓库请预设只读的 Git credential helper 或 SSH agent 和已核验的主机密钥。使用受控的 Git 配置和独立目录，避免其他任务修改其远端。

在控制台为专用低权限账号创建 DevOps PAT。需要项目可见、`pipeline.view` 和 `pipeline.run`，OpenAPI白名单须允许以下调用。令牌只代表该账号，不能用来改 Git 设置。

| 方法 | 路径 |
| --- | --- |
| GET | `/openapi/projects/{id}` |
| GET | `/openapi/projects/{id}/git` |
| GET、POST | `/openapi/projects/{id}/runs` |
| GET | `/openapi/projects/{id}/pipelines`（指定命名 CI 时） |
| GET | `/openapi/projects/{id}/build_options`（默认和命名 CI 都需要） |

以下命令以项目 1 构建当前项目为例。在项目根目录运行，首次安装时生成独立的 Webhook 密钥。将 PAT 通过密钥管理工具写入 `.local/github-1/pat`，文件仅包含令牌本身。请勿将密钥或 PAT 放入命令行、项目配置或 Git。

```sh
umask 077
mkdir -p .local/github-1
test -e .local/github-1/secret || openssl rand -hex 32 > .local/github-1/secret
chmod 600 .local/github-1/pat .local/github-1/secret
python3 scripts/runner.py bind 1 stack --repository "$PWD"
python3 scripts/github.py 1 --repository "$PWD" \
  --token-file .local/github-1/pat --secret-file .local/github-1/secret \
  --port 19189
```

首次绑定会将当前 HEAD 设为项目源码。已经正确绑定时可跳过 `bind`。对于站点项目，两条命令都要指定站点克隆的绝对路径，绑定类型改成 `site`。启动接收器时传入 `--pipeline-id 42` 可选择现有命名 CI，省略则使用默认 CI。每个项目只运行一个接收器，分别设置端口、凭据和项目编号。服务进程退出后用相同参数重新启动，生产环境应配置进程托管、磁盘监控和日志保留。PAT 文件可直接轮换，Webhook 密钥轮换需同步更新 GitHub 并重启接收器。

项目级推送只更新继承项目仓库的 CI。命名 CI 可使用项目模板或自由编排。已单独绑定仓库的 CI 会跳过项目推送，操作机不会用该事件更新默认主仓。需要更新独立绑定时，在该 CI 的源码节点同步，再触发构建。

## 接入 GitHub

接收器仅监听本机。使用已有的 HTTPS 反向代理将精确路径 `POST /github/1` 转到 `http://127.0.0.1:19189/github/1`。保留原始请求体和 GitHub 事件、投递 ID、签名头，缓冲请求并转发 `Content-Length`，设置限流和超时。不要对外暴露控制台转发端口、Worker 或整个操作机。

在对应仓库添加 Webhook。Payload URL 填外部 HTTPS 地址加上述路径，内容类型选 `application/json`，Secret 填入刚生成的密钥字符串，选择 push 事件，保持证书验证开启。仅处理不超过 4 MiB 的 JSON 请求。接收器使用原始请求体校验 `X-Hub-Signature-256`，将仓库名与本机 `origin` 和项目配置核对。不会使用载荷中的克隆链接或凭据。

| 状态码 | 含义 |
| --- | --- |
| 202 | 已写入操作机持久队列，构建编号在绑定和入队成功后生成 |
| 200 | 已保存过相同投递 ID 或请求体 |
| 204 | 忽略 ping、删除、未匹配的引用、已停用或已暂停的构建 |
| 400、401、403 | 请求格式不符、签名无效或仓库与操作机不符 |
| 413、415 | 请求体过大、媒体类型或传输编码不支持 |
| 503 | 本地队列满、配置读取失败或操作机不可用，恢复后从 GitHub 重新投递 |

## 运行语义和排查

- 设置[运行名单](pipeline.zh-CN.md#运行权限)后，将接收器 PAT 所属的项目成员加入对应 CI。接收器在抓取前和更新绑定前读取 `build_options`，缺少 `can_run: true` 会跳过事件。检查 `skipped: no permission to run this pipeline` 时，核对 API 版本和账号的项目权限、运行名单。授权恢复后可手动构建，已跳过的事件不会自动重放。
- 撤销运行权限不能撤销已经开始的源码绑定。若最后一次检查后才撤权，项目绑定可能更新，但新构建仍须通过服务端权限检查。

- 每个项目最多 128 条待处理事件，存储在 `.local/delivery/github-<项目编号>.sqlite3`。有进行中的构建时等待。处理异常 30 秒后重试，其他可执行事件可以先处理。超出 24 小时停止尝试，检查项目构建历史再决定是否手动构建。进程日志打印投递 ID、构建编号、跳过原因或错误类型。
- 接收器抓取指定引用到本机私有的 `refs/devops/github/<项目编号>`，不切换工作树、不执行仓库钩子、不递归抓取子模块。只构建抓取时仍指向该次推送的最新提交。连续推送时过时事件会跳过，带注解标签会解析到提交。源码 tar 上限为 32 MiB。
- 绑定和创建构建是两个步骤。若 API 暂时不可用，绑定可能已更新，恢复后接收器会先查回执。API 对当前绑定、归档摘要、仓库、规则、配置版本、暂停状态及账号权限重新检查，使用同一事务保存构建与投递回执。字段 `github` 为操作机提供的追踪信息，签名验证发生在接收器。项目级投递 ID 和请求体摘要都不能重复入队。
- 修改配置后，队列内旧版本事件会跳过。更换仓库时先停用自动构建，停止接收器，更新本机可信克隆和源码绑定，再配置新仓库与独立密钥。已入队的构建需要在流水线页另行取消。
- 若只有 202 没有构建，按接收器日志核对 API 转发、PAT 权限、Git 只读访问、Worker 连通性和已有绑定。可用下列只读查询检查最近的处理结果。

```sh
sqlite3 -readonly .local/delivery/github-1.sqlite3 \
  'SELECT delivery, ref, outcome FROM queue ORDER BY rowid DESC LIMIT 20;'
```
