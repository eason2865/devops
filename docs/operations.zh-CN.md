# DevOps 本机准生产环境

使用项目根目录内的 [Compose](../compose.yaml)、[部署入口](../scripts/stack.sh) 和 [站点发布入口](../scripts/site.sh)。本环境是单机验证，不连接外部生产系统。服务由 Docker Compose 项目 devops 统一管理。数据库数据在 devops_data 命名卷内，静态页面及上一版保存在 devops_content 命名卷，现场配置和个人访问令牌在项目内的 .local 目录，均不提交。

[返回中文说明](../README.zh-CN.md)

## 部署与访问

1. 在 devops 目录执行 `./scripts/stack.sh up`。需要 Docker Compose、Go、Node、pnpm、OpenSSL 和 curl。脚本根据 Docker 服务端架构交叉编译 Linux 二进制，构建 Vue 生产包。镜像构建上下文只含编译产物与网关配置。
2. 使用 [DevOps 控制台](http://127.0.0.1:18180/)。首次初始化生成四个独立令牌。按角色从 `.local/secrets/admin`、`maintainer`、`developer` 或 `tester` 文件取值。macOS 可在项目根执行 `pbcopy < .local/secrets/developer`，登录后清空剪贴板。管理员负责建项目，维护者添加开发者，开发者运行构建。管理员默认看不到项目内容。
3. 运行 `./scripts/stack.sh status` 查看服务。初始化任务成功退出属于正常状态。查看日志使用 `./scripts/stack.sh compose logs --tail 60 api worker`。控制台的 /livez 与 /readyz 分别用于进程和存储探测。
4. 应用再次部署时保留上一组镜像标签，使用 `./scripts/stack.sh rollback` 切回。只适用于同一数据库修订。运行 `./scripts/stack.sh down` 停止本组服务，保留命名卷和密钥。迁移前同时备份数据库及密钥，勿将密钥复制到代码、工单或聊天。
5. 仅在隔离验收环境执行 `python3 checks/staging.py`。脚本创建新项目、临时停止本项目 Worker、排队与重放、恢复 Worker、核验下载、发布到[独立 Nginx](http://127.0.0.1:18181/)、回滚及再次发布。初始页面应与样例不同。已发布样例后，可在确认上一版为预期基线时先执行 `./scripts/site.sh rollback`。站点回退与控制台镜像回退相互独立。

## 边界

控制台和站点仅绑定宿主机回环，站点使用独立容器网络。此环境采用本机 HTTP、文件令牌、固定构建源和单库单实例。控制台与站点共享宿主机地址，站点仅用于可信静态样例。站点发布是本机运维脚本，尚未接入平台 CD 审批、自动灰度或正式制品仓库。不得接收不受信任的上传或生产数据。生产前需接入 OIDC、TLS、独立密钥服务、真实 Git 和受控执行器，验证外部告警、备份恢复及生产写入门禁。
