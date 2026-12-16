# 部署、GHCR 与回滚

CertFlow 的 CI 与生产运行分离：GitHub Actions 只测试并发布 Docker 镜像到 GHCR；生产服务器由运维人员手动拉取已验证镜像并重建容器，不需要拉取业务源代码。

从 v1.1.2 升级前请阅读 [2.0 兼容范围、备份和回退演练](./upgrade-v2.md)。

## 发布链路

```text
push main
  -> GitHub Actions: Control Plane CI、Console CI（质量检查）
推送正式版或预发布版标签
  -> GitHub Actions: Control Plane test / vet、Console lint / build、Compose 校验
  -> GitHub Actions: 构建 Control Plane 与 Console 镜像
  -> GitHub Container Registry
  -> 人工在生产服务器 docker compose pull && up -d
```

工作流位于 `.github/workflows/docker-build.yml`。GitHub 仓库应在 `Settings -> Actions -> General` 开启 `Read and write permissions`，工作流使用自动提供的 `GITHUB_TOKEN` 写入 GHCR，不需要生产服务器 SSH 凭据。

推送版本 Tag（例如 `v0.2.0`）后，两个镜像会使用同一个版本标签：

```text
ghcr.io/jaysonwu524/certflow-control-plane:v0.2.0
ghcr.io/jaysonwu524/certflow-console:v0.2.0
```

候选版使用 `v2.0.0-rc.1` 这样的标签，预发布后缀支持 `alpha.N`、`beta.N` 和 `rc.N`。预发布只写入完整版本号，保持现有 `latest`。正式版使用 `vX.Y.Z`。发布工作流按摘要检查两个镜像的 linux/amd64 和 linux/arm64 清单，均通过后才依次更新正式版的两个 `latest`。这两次更新独立执行，部署前应核对 Actions 摘要并将两个镜像固定到同一版本。

提交 PR 时通过缓存构建验证镜像。修改发布脚本时同时测试预发布规则与两套 Compose 配置。只有已经位于 `main` 历史中的提交才能通过发布校验。以下为正式版示例。

```bash
git checkout main
git pull origin main
git tag -a v0.2.0 -m "CertFlow v0.2.0"
git push origin v0.2.0
```

普通推送 `main` 不会发布 Docker 镜像。

镜像以多架构 manifest 发布，支持 `linux/amd64` 与 `linux/arm64`。Docker 会在 x86 服务器、Apple Silicon 开发机或 ARM 云主机上自动选择匹配的镜像层，无需在 `.env.production` 中区分镜像名称。

## 自带 PostgreSQL 的首次部署

确认版本 Tag 的发布工作流已成功后，在生产服务器执行：

```bash
sudo mkdir -p /opt/certflow
sudo chown "$USER":"$USER" /opt/certflow
cd /opt/certflow

mkdir -p deploy/compose
curl -fsSL https://raw.githubusercontent.com/jaysonwu524/certflow/main/deploy/compose/docker-compose.prod.yml -o deploy/compose/docker-compose.prod.yml
curl -fsSL https://raw.githubusercontent.com/jaysonwu524/certflow/main/.env.production.example -o .env.production.example
cp .env.production.example .env.production
chmod 600 .env.production
```

编辑 `.env.production`，替换 PostgreSQL 密码、加密密钥与管理员密码。生成加密密钥：

```bash
openssl rand -base64 32
```

启动：

```bash
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml up -d
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml ps
```

## 使用阿里云 RDS PostgreSQL

将以下三个文件放在 `/opt/certflow`：

```text
deploy/compose/docker-compose.prod.yml
deploy/compose/docker-compose.external-db.yml
.env.production.external-db.example
```

它们可从同一 Git 标签或 release 制品中取得；不要在生产服务器检出业务源代码。

创建生产配置：

```bash
cp .env.production.external-db.example .env.production
chmod 600 .env.production
```

编辑 `DATABASE_URL`、`CERTFLOW_ENCRYPTION_KEY` 和管理员账号后启动：

```bash
docker compose --env-file .env.production \
  -f deploy/compose/docker-compose.prod.yml \
  -f deploy/compose/docker-compose.external-db.yml \
  up -d
```

覆盖文件会禁用本地 PostgreSQL，并移除 Control Plane 对本地数据库健康检查的依赖。RDS 创建数据库、用户和网络白名单的要求见 [数据库文档](./database.md#外部-postgresql-与阿里云-rds)。

## 手动发布

普通 Control Plane 与 Console 代码更新后，生产服务器只需拉取新镜像：

```bash
cd /opt/certflow
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml pull
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml up -d --remove-orphans
docker image prune -f
```

外部数据库部署请在每条命令中额外使用：

```bash
-f deploy/compose/docker-compose.external-db.yml
```

只有 Compose 文件发生变化时，才需要人工替换服务器上的 Compose 文件；正常业务代码发布不需要同步源代码。

## GHCR 可见性

公开镜像可被服务器直接拉取。私有镜像需要在服务器使用仅具备 `read:packages` 权限的 GitHub Classic PAT 登录：

```bash
echo '<PAT>' | docker login ghcr.io -u <github-user> --password-stdin
```

不要把 PAT 写入 `.env.production`、GitHub Actions 日志或镜像层。

## 回滚

从 GHCR 选择上一版 `sha-<commit>` 镜像标签，将 `.env.production` 中的镜像地址固定到该版本：

```env
CERTFLOW_CONTROL_PLANE_IMAGE=ghcr.io/jaysonwu524/certflow-control-plane:sha-<commit>
CERTFLOW_CONSOLE_IMAGE=ghcr.io/jaysonwu524/certflow-console:sha-<commit>
```

再执行 `docker compose pull` 和 `docker compose up -d`。如果当前版本包含数据库迁移，回滚应用镜像前应先确认旧版本与新 schema 的兼容性；数据库恢复需要遵循 [数据库文档](./database.md#备份与恢复)。

## 网络边界

- 仅通过 Caddy、Nginx 或 Traefik 对外暴露 80/443，并代理到 `127.0.0.1:3000`。
- 不公开 5432 或 Control Plane 的 8080 端口。
- Prometheus 通过私有 Docker 网络访问 `control-plane:8080/metrics`；不得在公网反向代理中转发 `/metrics`，除非已限制到 Prometheus 的固定私网来源。
- 启用 Docker 日志轮转、磁盘用量告警和数据库备份。
