# PostgreSQL 与数据库迁移

CertFlow 使用 PostgreSQL，并在 Control Plane 启动时通过 `golang-migrate` 自动应用数据库迁移。应用部署不需要手动执行业务 SQL。

## 初始化行为

使用 `deploy/compose/docker-compose.prod.yml` 的自带 PostgreSQL 时，`certflow-postgres` Docker Volume 首次为空，PostgreSQL 官方镜像会根据 `POSTGRES_DB`、`POSTGRES_USER` 与 `POSTGRES_PASSWORD` 创建数据库和用户。

Control Plane 连接成功后会：

1. 获取 PostgreSQL advisory lock，避免多实例同时迁移。
2. 创建或读取 `schema_migrations`。
3. 依版本顺序执行镜像内尚未应用的迁移。
4. 在数据库没有管理员时初始化首个管理员。

已有 Docker Volume 不会因为修改 `POSTGRES_*` 环境变量而重置或重建。

## 迁移规范

迁移文件位于：

```text
apps/control-plane/internal/store/migrations/
```

文件使用 `golang-migrate` 命名：

```text
024_add_example.up.sql
```

迁移被嵌入 Control Plane 二进制，因此生产服务器只需拉取镜像。发布新镜像并执行 `docker compose up -d` 后，Control Plane 会自动应用新版本。

不要修改已发布的迁移文件，也不要复用已使用的版本号。生产迁移默认只提供 `up` 文件；结构变更应采用向前兼容、可恢复的设计，而不是依赖自动 down migration。

迁移失败会被 `golang-migrate` 标记为 dirty，Control Plane 不会继续启动。此时应停止重复部署、确认数据库状态，从备份恢复或完成修复，再显式处理 dirty 状态。不要直接删除 `schema_migrations`。

## 外部 PostgreSQL 与阿里云 RDS

使用阿里云 RDS PostgreSQL 时，需要先在 RDS 创建数据库与应用用户。应用用户应拥有目标 schema 的创建表、修改表、创建索引及维护迁移台账的权限，并且应是自身创建对象的所有者。

推荐连接串：

```env
DATABASE_URL=postgres://certflow:<password>@pgm-xxxxxxxx.rds.aliyuncs.com:5432/certflow?sslmode=require
```

应用服务器应通过同一 VPC 的 RDS 内网地址访问数据库；配置 RDS 白名单或安全组允许应用服务器网段访问 PostgreSQL 端口。不要把生产数据库公开到互联网。

外部数据库 Compose 启动命令见 [部署文档](./deployment.md#使用阿里云-rds-postgresql)。

## 备份与恢复

每次生产数据库迁移前执行逻辑备份，并定期验证恢复流程：

```bash
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml exec -T postgres \
  sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB"' > certflow-$(date +%F).sql
```

使用 RDS 时优先启用自动备份、时间点恢复和跨可用区策略。备份必须与 `CERTFLOW_ENCRYPTION_KEY` 的受控副本共同纳入恢复演练，否则恢复后的凭证密文无法使用。

## 从 v1.0.0 升级证书与网站管理

v1.0.0 的迁移版本为 023。升级前备份数据库并保留加密密钥，记录关键监听器的当前默认证书。等正在执行的签发和部署完成后停止旧版 Control Plane，避免新旧 worker 同时消费任务。先启动新版 Control Plane，确认 `/readyz` 正常，再切换 Console。启动时调度器会立即扫描到期任务，已进入续期窗口的证书可能随即触发同步。

迁移 024 至 026 增加索引、错误码、网站绑定视图、部署结果和续期策略来源标记。原有手动部署和自动化策略保持各自的同步方式。迁移后可用以下只读查询检查同一监听器是否已有多张证书竞争默认证书。

```sql
SELECT t.config->>'listener_id' AS listener, count(DISTINCT l.certificate_id) AS certificates
FROM certificate_site_links l
JOIN deployment_targets t ON t.id = l.deployment_target_id
WHERE t.deleted_at IS NULL
GROUP BY t.config->>'listener_id'
HAVING count(DISTINCT l.certificate_id) > 1;
```

遇到冲突时，部署程序会停止向该监听器写入。确认相关域名的覆盖范围后，在证书详情解绑多余关联，再对保留的网站执行同步。核对每个网站的版本、上次同步时间和 HTTPS 验证结果。

迁移 027 添加到期提醒去重表 `certificate_expiry_alerts`、未恢复故障表 `certificate_incidents`、通知触发器和网站健康视图。启动时可能立即发送现有证书的临期提醒，并核对已启用自动部署的监听器。直接绑定的网站默认每 6 小时核对，原有 ALB 自动化任务沿用其配置周期。升级前请核实云端手动切换的默认证书是否需要保留，避免自动修复覆盖预期配置。

升级后可使用以下只读查询核对迁移版本与同步情况。预期版本为 27，`dirty` 为假。同步任务排队和远端部署之间会有短暂延迟。

```sql
SELECT version, dirty FROM schema_migrations;
SELECT deployment_target_id, certificate_name, sync_status, not_after,
       installed_until, verification, checked_at, error_code
FROM site_health
ORDER BY not_after NULLS LAST;
```

证书版本回滚使用控制台的[回滚证书](../product/certificate-lifecycle.md#回滚证书)功能，无需还原数据库。

需要回退时，先暂停新版服务并保存升级后的数据。旧版程序可能无法识别新版迁移台账。可将升级前的备份恢复到独立数据库，使用原密钥与匹配的旧版镜像检查后再切换。核对备份之后产生的订单、证书和云端监听器状态，数据库恢复不会撤销云端修改。v1.0.0 存在自动续期入队故障，回退期间需要人工跟踪到期时间。
