# DevOps

[English](README.md) · [部署手册](docs/operations.zh-CN.md) · [贡献指南](CONTRIBUTING.md) · [安全反馈](SECURITY.md)

在本机运行一套小型 CI/CD 系统，验证项目授权、构建排队、制品校验、静态站点发布与回退。后端使用 Go 和 PostgreSQL，前端使用 Vue 和 TypeScript。

![构建结果与制品下载](docs/build.png)

## 首次运行

准备 Docker、Go 1.27.2、Node.js 24、pnpm 11.25.0、Bash、curl 和 OpenSSL。建议使用 Linux 或 macOS。

```sh
git clone https://github.com/eason2865/devops.git
cd devops
./local.sh demo
```

打开[演示控制台](http://127.0.0.1:5173/)，确保端口 8080 也可用。演示使用临时数据库，按 Ctrl+C 后清理。

1. 选择平台管理员，新建项目，指定林澈为首位维护者。管理员不会自动获得项目内容访问权。
2. 在侧栏切换至林澈，打开项目成员，添加周宁并勾选开发者。
3. 切换至周宁，在构建记录中运行样例。展开成功记录，下载 ZIP 并核对摘要。
4. 切回林澈移除周宁，再以周宁身份访问原项目与下载地址，验证撤权生效。

## 持久化部署

另需 Docker Compose 和 Python 3.10 或更高版本。执行 `./scripts/stack.sh up`，打开[控制台](http://127.0.0.1:18180/)。登录使用项目目录下生成的个人令牌。数据库与站点使用独立命名卷，控制台和 Worker 分开运行。发布脚本校验 ZIP 摘要，在目标卷内原子替换页面，并保留上一版。具体命令见[部署手册](docs/operations.zh-CN.md)。

## 验证与限制

安装 Chrome 后执行 `./local.sh verify`，覆盖数据库并发、重放、权限、前端构建和浏览器主流程。容器验收另见 [checks/staging.py](checks/staging.py)，会临时停用本组 Worker 并修改验证站点，仅在隔离环境运行。

当前仅支持内置静态站点样例，源码摘要是样例文件的 SHA-256。真实 Git、Jenkins、OIDC、生产审批和集群部署尚未接入。请仅在本机回环地址使用，不要上传真实密钥、业务数据或不可信制品。

采用 [Apache-2.0](LICENSE) 许可证。
