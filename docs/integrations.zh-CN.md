# 外部服务与凭据

默认本机部署使用 Kubernetes、PostgreSQL、持久卷与离线构建工具镜像。下列集成按项目需要启用。不要把管理凭据、集群配置或令牌提交到 Git 或放入构建包。

## 登录

本地账号继续可用。独立集群的回调必须严格匹配 https://配置域名/api/auth/oidc/callback，下文的回环地址仅供本机安装。接入一个支持发现端点、授权码和 PKCE S256 的 HTTPS OIDC 服务后，登录页会显示统一登录入口。先创建本地用户，在身份提供方登记回调地址，确保浏览器访问地址和端口与回调一致。API Pod 必须能访问发现端点、令牌端点和公钥端点。

在仓库之外创建仅运维人员可读的目录，保存 PEM 格式的信任根 `ca.crt` 和 `client.json`。示例中的 subject 和本地用户数字 ID 必须逐一核实后替换，不能按邮箱或显示名绑定。

```json
{
  "issuer": "https://login.example.org",
  "client_id": "devops",
  "client_secret": "<replace>",
  "redirect_uri": "http://127.0.0.1:18180/api/auth/oidc/callback",
  "subjects": { "idp-stable-subject": 42 }
}
```

```sh
kubectl -n devops create secret generic devops-oidc \
  --from-file=client.json="$OIDC_DIR/client.json" --from-file=ca.crt="$OIDC_DIR/ca.crt" \
  --dry-run=client -o yaml | kubectl -n devops apply -f -
kubectl -n devops rollout restart deployment/api
kubectl -n devops rollout status deployment/api
```

仅接受回环回调。挑战有效期五分钟，一次性消费。未映射或停用的账号无法登录。权限始终取自本地账号。轮换配置后重启 API，删除 Secret 后重启可隐藏入口。删除映射不会注销已有会话，离职时还应停用本地账号。

## 构建

可在 Worker 安装[远程 Git 容器](git.zh-CN.md)，按项目授权 HTTPS 源和只读凭据。在控制台手动选择分支或标签，不需要配置推送触发器。[项目变量](variables.zh-CN.md)在新建运行时固定。

[GitHub 接收器](git.zh-CN.md)单独验证签名并使用操作机上的 Git 凭据和项目 PAT。接收器需要可达的回调入口。控制台只存仓库标识与触发规则。[步骤和非敏感参数](pipeline.zh-CN.md)随提交版本化。不要在参数或日志中放入密钥。只运行已审核的受信任仓库。

## 镜像仓库

选择已通过最新质量复检的 stack 构建。操作机安装 Docker 和 crane，使用凭据助手或受保护的 Docker 配置登录可写的 OCI 仓库。令牌文件只包含发布人的 PAT。以下命令将项目 1 的构建 12 发布至指定前缀。

```sh
python3 scripts/publish.py 1 12 registry.example.org/team/app < "$PUBLISHER_TOKEN_FILE"
```

发布工具核对构建、ZIP 与本地镜像，分别推送 backend 和 frontend，比较远端清单摘要，最后逐个登记不可变引用。需要制品下载、发布申请和部署上报权限。中断后核实仓库状态并重试，已登记的同一引用会复用。仓库写入与数据库登记无法组成一个事务。

在制品列表查看镜像摘要。API 记录发布者声明，不持有仓库密码，也不会替审批人验证来源。生产集群须能通过受信任的地址拉取镜像，并单独配置拉取权限。按[生产发布流程](production.zh-CN.md)选择一个摘要审批和灰度。仓库保留策略须保护当前与回退版本，Worker 的[编译包保留策略](jobs.zh-CN.md)只管理本机 PVC 上的编译包。
