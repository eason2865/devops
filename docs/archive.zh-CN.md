# 通用文件构建（Archive CI）

选择 `archive` 模板（`local-archive@1`），从受信 Git 提交执行构建或测试脚本，生成一个可下载的 ZIP。它适合命令行工具、小型二进制文件或测试结果。此模板没有部署目标，质量复检通过也不能用于登记发布镜像或创建发布申请。

## 接入仓库

使用更新后的 API、Worker、Git 连接器和 Job 工具链镜像，并应用数据库迁移 036。在仓库管理中选择 Archive CI，绑定已审核的提交。也可按[操作机绑定流程](jobs.zh-CN.md)为现有项目指定本地 Git 仓库。

```sh
python3 scripts/runner.py bind 3 archive --repository /path/to/repository
```

默认流水线只执行 `build`。可以只保留 `test`，或将两者并行、串行编排。至少选择一个任务。每种选中的任务必须在主仓库的 `.devops/` 下提供一个同名脚本，扩展名从 `.sh`（Bash）、`.py`（Python 3 隔离模式）和 `.mjs`（Node.js）中选一个。例如 `.devops/build.sh` 与 `.devops/build.py` 同时存在会导致准备阶段失败。未选中的任务无需提供脚本。

脚本从仓库根目录启动。下面是将仓库中的 `src/tool.py` 打包为单文件 Python 应用的 `.devops/build.sh` 示例，入口函数为 `tool.main`。

```bash
set -euo pipefail
python3 -m zipapp src -m tool:main -o "$DEVOPS_ARTIFACT"
```

仅执行测试时也需要生成制品。例如 `.devops/test.sh` 可以保存测试报告，同时把输出写入本次任务的日志。

```bash
set -euo pipefail
python3 -m unittest discover -s tests -v 2>&1 | tee "$DEVOPS_ARTIFACT"
```

## 输出与执行规则

- 每个任务在独立的源码副本内执行，获得各自的 `DEVOPS_ARTIFACT` 绝对路径。只要编排包含 `build`，归档就使用无后缀 `build` 的输出。仅执行测试时使用无后缀 `test` 的输出。任务顺序、完成时间和显示名称不改变选择。
- 可以添加 `build.2` 至 `build.99` 或 `test.2` 至 `test.99`，须同时保留对应无后缀任务。每组最多并行 3 个任务，整条流水线最多 24 个。副本运行同一脚本，可用不同的 `CI_` 参数。所有任务都必须成功，非主任务的输出不会归档，也不会传给后续任务。
- 主任务必须向指定路径写入一个非空普通文件，最大 1 MiB，禁止链接。目录、空文件、超限或缺失的文件会导致归档失败。Worker 按运行快照核对 ZIP 摘要、长度和 CRC。ZIP 上限 2 MiB，唯一成员固定为 `artifact.bin`，下载后按实际格式重命名。
- 支持[项目变量](variables.zh-CN.md)、任务参数与[仓库前置检查](pipeline.zh-CN.md)。前置检查使用独立目录。请勿在脚本、变量、日志或制品中保存密钥。
- 运行节点需要 Linux x86_64 或 arm64，并支持 Landlock ABI 4。脚本只能写入自己的工作区，无法通过 TCP 连接依赖仓库或 Job 中继。依赖应随源码提供或预装到工具链可读路径。多个任务共享 Pod 的 CPU、内存与磁盘配额，只能使用可信仓库。若隔离初始化失败，任务会停止，请检查节点内核和 Job 镜像。
