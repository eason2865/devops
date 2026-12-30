# 自由编排与文件归档（Archive CI）

选择 `archive` 模板（`local-archive@1`），从受信 Git 提交执行检查、构建或测试，成功后生成可下载的 ZIP。只选通用任务时，Job 自动归档一份 JSON 执行回执。添加 `build` 或 `test` 时，由对应脚本提供输出文件。两种方式都支持制品复检和下载。此模板仅用于 CI，复检通过也不能用于登记发布镜像或创建发布申请。

## 接入仓库

先完成[数据库迁移](migrations.zh-CN.md)至 053，同步更新控制台、API、Worker、Job 工具链和已启用的 Git 连接器。已有 Kubernetes CI 或 Site 项目可在「流水线 → CI 流水线」点击「新建流水线」，选择「空白自建」「Go 测试」或「Node.js 测试」创建 Archive CI。项目默认模板及发布流程不变。

新建或编辑 CI 时可在画布的「源码」中选择一个主仓库和最多 8 个附加仓库。若项目已有默认来源，也可直接继承。Archive CI 接受任意类型的主仓库。请先按[仓库管理说明](git.zh-CN.md)测试各仓库的连接，再选择分支或标签并同步。

若整个项目使用 Archive CI，可将 Archive CI 类型的远程仓库绑定为项目默认来源，或按[操作机绑定流程](jobs.zh-CN.md)使用本地 Git 仓库。以下命令更新项目 3 的默认来源。

```sh
python3 scripts/runner.py bind 3 archive --repository /path/to/repository
```

## 只执行检查并获取回执

从空白画布开始，点击「添加任务」，选择「文件检查」，使用主仓库中的非空文件，例如 `README.md`。点击「应用到画布」，保存并运行。仅用这一项就可以完成一次构建。还可按[原子任务说明](pipeline.zh-CN.md#通用原子任务)添加脚本、Go 或 Node.js 测试。每个通用任务仅使用所选仓库的独立副本。要检查附加仓库中的文件，先选择对应别名，再填写该仓库内的相对路径。

只要编排中没有 `build` 或 `test`，就无需准备 `.devops/build.*` 或 `.devops/test.*`，也无需写入 `DEVOPS_ARTIFACT`。从「流水线 → 构建制品」下载 ZIP 后，可直接读取回执。

```sh
unzip -p artifact.zip artifact.bin | python3 -m json.tool
```

将 `artifact.zip` 替换为实际下载路径。回执包含主仓库提交 `commit`、源码包摘要 `sha`、状态 `status` 和按编排顺序排列的 `tasks`。每个任务记录实例 `id`、耗时 `seconds` 和 `status`。回执不包含任务参数、项目变量或日志。各仓库提交及失败原因可在执行记录中查看。

## 使用脚本生成自定义文件

Archive CI 的默认流水线预置 `build`。Archive 项目新建命名流水线时，选择「脚本构建与测试」会依次加入 `build` 和 `test`。可以只保留 `test`，也可将两者并行、串行编排，并加入通用任务。对于选中的 `build` 和 `test`，须在主仓库的 `.devops/` 下各提供一个同名脚本，扩展名从 `.sh`（Bash）、`.py`（Python 3 隔离模式）和 `.mjs`（Node.js）中选一个。例如 `.devops/build.sh` 与 `.devops/build.py` 同时存在会导致准备阶段失败。未选中的任务无需提供脚本。

这两种脚本从主仓库根目录启动，可以通过 `.sources/<别名>/` 读取附加仓库。下面是将仓库中的 `src/tool.py` 打包为单文件 Python 应用的 `.devops/build.sh` 示例，入口函数为 `tool.main`。

```bash
set -euo pipefail
python3 -m zipapp src -m tool:main -o "$DEVOPS_ARTIFACT"
```

如果编排包含 `test` 且没有 `build`，则 `test` 脚本负责生成制品。例如 `.devops/test.sh` 可以保存测试报告，同时把输出写入本次任务的日志。

```bash
set -euo pipefail
python3 -m unittest discover -s tests -v 2>&1 | tee "$DEVOPS_ARTIFACT"
```

## 输出与执行规则

- 每个任务在独立的源码副本内执行。只要编排包含 `build`，归档就使用无后缀 `build` 的输出。否则，若包含 `test`，使用无后缀 `test` 的输出。任务顺序、完成时间和显示名称不改变选择。需要归档通用脚本的输出时，给主归档任务[添加上游产物](pipeline.zh-CN.md#在任务之间传递文件)，在归档脚本中将选定的文件复制到 `$DEVOPS_ARTIFACT`。
- 可以添加 `build.2` 至 `build.99` 或 `test.2` 至 `test.99`，须同时保留对应无后缀任务。每阶段最多 3 条并行分支，分支内可串联多个任务，整条流水线最多 24 个任务。副本运行同一脚本，可用不同的 `CI_` 参数。所有任务都必须成功，非主任务只有被下游引用时才需要生成文件。用于传递的中间文件限 8 MiB，仅在当次执行中保留。
- 负责输出的脚本必须向环境变量 `DEVOPS_ARTIFACT` 指定的绝对路径写入一个非空普通文件，最大 1 MiB，禁止链接。目录、空文件、超限或缺失的文件会导致归档失败。Worker 按运行快照核对 ZIP 摘要、长度和 CRC。ZIP 上限 2 MiB，唯一成员固定为 `artifact.bin`，下载后按实际格式重命名。
- 支持[项目变量](variables.zh-CN.md)、任务参数与[仓库前置检查](pipeline.zh-CN.md)。前置检查使用独立目录。请勿在脚本、变量、日志或制品中保存密钥。
- 运行节点需要 Linux x86_64 或 arm64，并支持 Landlock ABI 4。脚本只能写入自己的工作区，无法通过 TCP 连接依赖仓库或 Job 中继。依赖应随源码提供或预装到工具链可读路径。多个任务共享 Pod 的 CPU、内存与磁盘配额，只能使用可信仓库。若隔离初始化失败，任务会停止，请检查节点内核和 Job 镜像。
