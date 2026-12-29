# 在独立 Kubernetes 集群部署

[清单生成命令](../scripts/cluster.py)只读取配置并输出清单。它与本机安装共用工作负载模板、权限、探针和数据库迁移。不要在已有本机安装的命名空间内叠加两种配置。

## 前提

- 独立命名空间，支持原生 sidecar、生命周期 sleep、NetworkPolicy 和动态卷的集群。至少两个可调度节点才能分散副本。构建仅面向受信任仓库。限制命名空间的工作负载写入者，调度账号拥有创建 Job 的权限。
- 外部 PostgreSQL 16，独立数据库、证书链和建库授权要求见[迁移手册](migrations.zh-CN.md)。由数据库运维方管理备份、时间点恢复和主备切换。Worker 持久卷默认为 10 GiB、ReadWriteOnce，升级采用 Recreate。请按构建量配置存储类型、容量预警和快照策略。
- 由集群网络提供到 web Service 的四层 TCP 转发，端口 443，保持 TLS 透传。证书需覆盖配置域名。API 和 Worker 只允许集群内部访问。网关到 API 和任务回调在集群内使用 HTTP，跨不可信网络前需另行配置传输保护。
- 将前端、后端和任务镜像推送到节点可拉取的仓库。使用不可变清单摘要，确认镜像架构及来源。私有仓库按集群策略为默认账号、devops-dispatcher、devops-observer 配置拉取凭据。更新镜像时使用对应版本源码生成清单。

## 操作机配置

在仓库外创建权限为 0700 的独立目录，每套安装单独使用。将下列字段写入该目录的 cluster.json。尖括号内容须替换为完整摘要，项目地址只用小写 DNS 名。

```json
{
  "context": "delivery",
  "namespace": "devops",
  "host": "ci.example.org",
  "database": "pg.example.org",
  "backend": "registry.example.org/devops/backend@sha256:<64 hex>",
  "frontend": "registry.example.org/devops/frontend@sha256:<64 hex>",
  "job": "registry.example.org/devops/job@sha256:<64 hex>"
}
```

在目录内准备 gateway-ca.crt 供操作机验证网关、db-ca.crt 供数据库连接使用。首次安装生成独立凭据。以下命令使用 Bash 和 Python 3.10 以上，在仓库根目录执行。密钥文件从受控目录加载，勿在终端输出。已有安装请恢复原凭据，禁止重复生成。

```bash
set -euo pipefail
umask 077
D="$HOME/.config/devops/delivery"
C="$D/cluster.json"
K=(kubectl --context delivery -n devops)
mkdir "$D/secrets"
for role in api worker runner admin maintainer developer tester; do
  openssl rand -hex 32 > "$D/secrets/$role"
done
openssl genrsa -out "$D/secrets/deployment.pem" 3072
openssl rsa -in "$D/secrets/deployment.pem" -pubout -out "$D/public.pem"
```

通过密钥管理系统将外部 postgres 账号密码放到 secrets/db，网关证书和私钥放到 tls.crt、tls.key。提前创建目标命名空间。检查 K 中的上下文与命名空间和 cluster.json 一致，确认后运行一次。

```bash
"${K[@]}" create secret generic devops-credentials \
  --from-file="$D/secrets/db" --from-file="$D/secrets/api" --from-file="$D/secrets/worker" \
  --from-file="$D/secrets/admin" --from-file="$D/secrets/maintainer" \
  --from-file="$D/secrets/developer" --from-file="$D/secrets/tester"
"${K[@]}" create secret generic devops-runner --from-file="$D/secrets/runner"
"${K[@]}" create secret tls devops-tls --cert="$D/tls.crt" --key="$D/tls.key"
"${K[@]}" create configmap devops-db-ca --from-file=ca.crt="$D/db-ca.crt"
"${K[@]}" create configmap devops-deployment-key --from-file="$D/public.pem"
```

## 安装和升级

先核对迁移兼容性，备份数据库、卷和操作机状态。需要停写的版本先停写。使用固定版本源码完成以下全部步骤。迁移任务会校验历史迁移，失败后必须停止更新。

```bash
python3 scripts/cluster.py "$C" schema | "${K[@]}" apply -f -
job=$(python3 scripts/cluster.py "$C" migrate | "${K[@]}" create -f - -o name)
"${K[@]}" wait --for=condition=complete "$job" --timeout=135s
python3 scripts/cluster.py "$C" app | "${K[@]}" apply --dry-run=server -f - >/dev/null
python3 scripts/cluster.py "$C" app | "${K[@]}" apply -f -
for app in api worker web; do
  "${K[@]}" rollout status deployment/"$app" --timeout=200s
done
curl --fail --cacert "$D/gateway-ca.crt" https://ci.example.org/readyz
```

Web 与 API 各两个副本，分别保留至少一个副本的主动驱逐预算。检查实际节点分布和可用副本数。首次发布和更新证书后检查真实 HTTPS 域名与登录。网关证书更换后执行 web 滚动重启。OIDC 回调必须为同一 HTTPS 域名下的 /api/auth/oidc/callback。外部令牌调用使用相同域名的 /openapi/ 路径。旧的配置摘要在确认不再需要回退后再清理。

## 绑定仓库与发布

仅在受控操作机为目标命令指定绝对路径。Worker 通过指定上下文和命名空间短暂转发到本机回环端口，操作机需要对应的 port-forward 权限。控制台接口使用配置域名与 gateway-ca.crt。生产目标凭据解密私钥只保留在 secrets/deployment.pem。

```bash
DEVOPS_CLUSTER_CONFIG="$C" python3 scripts/runner.py bind 1 stack
DEVOPS_CLUSTER_CONFIG="$C" python3 scripts/runner.py wait 1 42
```

使用[生产发布命令](production.zh-CN.md)时同样给命令加上 DEVOPS_CLUSTER_CONFIG。目标集群由独立受信任的发布文件指定。make up、make init 和本机预发布驱动只用于 Docker Desktop。不要把本机凭据和生产安装共用。

工作负载回退应使用上一份已验证的完整安装配置及对应源码重新生成 app 清单，先确认迁移向后兼容。保留版本镜像、之前的配置和数据库恢复点。单独验证节点故障、数据库切换、卷恢复和身份提供方故障后再据此确定可用性目标。
