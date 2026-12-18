# 从 v1.1.2 或 rc.1 升级到 CertFlow 2.0 rc.2

截至 2026-12-16，已完成本地与 GitHub Actions 隔离验证。实际接入范围见[候选版验收清单](../product/v2/delivery.md#remaining)。正式镜像及生产观察结果另行记录。

| 项目 | 已验证 | 使用限制 |
| --- | --- | --- |
| PostgreSQL | 16 和 19 分别从 027 和 045 升级至 046，重复启动迁移幂等。16 另做逻辑备份恢复 | Compose 使用 16。升级应用时保持数据库主版本与加密密钥一致 |
| 站点和策略 | 自动直绑、手动直绑、旧部署任务和停用任务各一个。兼容报告保留四条，三个有效绑定。没有新增任务 | 旧策略继续生效。检查不同证书争用同一监听器的情况，逐项处理冲突 |
| 证书及云凭证 | 升级和回退后使用原密钥解密测试证书、私钥、证书链和云凭证，核对版本与归属 | 使用合成数据，未导入生产快照 |
| Console | Chrome 375、768、1280px，中文与英文、深浅主题、键盘展开、普通账号权限、旧入口和 SSE 续传 | 控制面和前端使用同一发行版本。运营数据从首次采样积累，日内短暂变化可能漏采 |
| 续期与部署 | 本地 CA、模拟 DNS、ACME、阿里云和 1Panel 接口，真实本地 OpenResty 1.27.1.2 和 Nginx 1.31.11 | ALB、CDN、DCDN、OSS 和面板实际版本、授权与传播仍需非生产试点 |
| 独立工具与通知 | 双架构 Watchdog 与 Agent 隔离演练，amd64 Ubuntu 虚拟机重启，Linux 本地 Nginx 回归 | 远程 Agent 只读。实际跨主机私网、真实群回执和真实面板仍待试点 |

## rc.2 的运营统计迁移

v2.0.0-rc.1 使用 045，v2.0.0-rc.2 使用 046。046 增加首次接入来源和按项标注成本来源的能力。来源从升级后开始记录，升级前的注册、金额与复盘不会自动获得来源标记。升级后核对上月成本、历史复盘及[分组定义](../../contracts/control-plane/README.md#7-日接入与计价试算)。

## 候选版之后的运营统计迁移

已发布的 v2.0.0-rc.1 仍使用 045，以下镜像演练与升级步骤中的 045 对应该版本。包含 046 的新构建需要核对迁移版本 46 且 dirty 为 false。046 增加首次接入来源和按项标注成本来源的能力。来源从升级后开始记录，升级前的注册、金额与复盘不会自动获得来源标记。升级后核对上月成本、历史复盘及[分组定义](../../contracts/control-plane/README.md#7-日接入与计价试算)。

## 在隔离库复现升级和回退

将 `CERTFLOW_TEST_DATABASE_URL` 指向可创建临时 schema 的独立测试库。安装与服务端匹配的 PostgreSQL 客户端。测试只备份随机测试 schema，保留升级后副本至测试结束，再将备份恢复到原名并核对 027 数据和台账。

```bash
cd apps/control-plane
CERTFLOW_TEST_PG_BACKUP=1 go test -v -count=1 ./internal/store -run '^TestUpgrade(V112|OperationsSources)$'
```

常规测试覆盖两次升级和兼容报告。开启上述开关后还会执行 pg_dump、pg_restore 和单事务导入。本地使用 18.4 客户端恢复至 16 时，仅从导出脚本中去除了 16 不支持的会话参数 `SET transaction_timeout = 0`。任何数据或建表错误均中止恢复。跨目标检查见[测试说明](../development/testing.md#跨目标续期回归)。

## 用已发布镜像做隔离演练

在仓库根目录用 Docker Compose 2.24.4 及以上版本、Bash、OpenSSL 和 jq 执行 `bash deploy/pilot/run.sh`。也可通过 [GitHub Actions](../../.github/workflows/image-pilot.yml) 执行同一脚本。脚本按 GHCR 摘要固定 v1.1.2、v2.0.0-rc.1 和 v2.0.0-rc.2，创建随机项目、私有网络和临时卷，使用合成账号、待签发证书和四种绑定。测试结束时清理该项目。无需生产配置。

1. 在 v1.1.2 完成首次登录和改密，检查证书页，停写后导出 027 数据库。
2. 将副本升级到 rc.1，录入上月成本并保存复盘，停写后备份 045。再升级到 rc.2，确认来源为空、成本为 260 元。补录来源并修订成本至 270.25 元，确认原复盘仍为 260 元，普通用户写入返回 403，重复修订返回 409。
3. 将 045 备份恢复到新库，使用 rc.1 登录，核对成本、复盘和四条绑定。
4. 将原始 027 库直接升级至 rc.2，检查 046 台账、工作台、运营权限和接管清单。重启控制面后复核，确认没有意外任务。
5. 将 027 备份恢复到另一空库，用 v1.1.2 登录并核对原绑定和台账。

该演练不触发真实签发、云同步或群通知。加密材料校验由上面的存储层测试覆盖。

使用 Go 1.26 和支持 `req -addext` 的 OpenSSL，可运行与双架构 CI 相同的完整演练。

```bash
PILOT_WATCHDOG=1 PILOT_AGENT=1 bash deploy/pilot/run.sh
```

`PILOT_WATCHDOG` 启用[控制面停机与告警恢复](./watchdog.md)。`PILOT_AGENT` 在候选库中加入一张独立、无绑定的合成证书。独立容器使用两张临时证书分别提供站点 TLS 和控制台 HTTPS 代理，非特权 Agent 通过真实控制台完成注册和轮换。仅关闭设备访问控制台的代理，等待 90 秒离线后重复提交同一核验，恢复连接并核对原任务与站点指纹。再用同一身份重启进程，核验新任务，最后检查停用撤销与待办取消。数据库最终应有两条核验成功、一条取消，部署任务仍为零。此流程覆盖容器内的 Linux 进程重启。

Linux 主机需要后台常驻时，参阅[只读 Agent 的 systemd 用户服务](../../deploy/systemd/README.md)。[服务工作流](../../.github/workflows/agent-service.yml)验证双架构无人登录启动、异常退出恢复和停用。另有 amd64 虚拟机完整重启测试，使用隔离网段和模拟接收端。

## 发布和试点升级

1. 按[发布链路](./deployment.md#发布链路)核对 main 提交、标签和 Actions 结果。记录控制面和控制台两个 GHCR 镜像的摘要，确认均含 linux/amd64 和 linux/arm64。记录旧镜像摘要与配置以便回退。
2. 核对基础台账与原版本一致（v1.1.2 为 27，rc.1 为 45）且 dirty 为 false。留存证书版本、指纹、旧策略间隔、停用状态、目标绑定和在途订单清单。等待在途任务结束，暂停入口和所有控制面写入。
3. 按[数据库手册](./database.md#备份与恢复)备份数据库并单独保管原加密密钥。先将备份恢复至隔离库验证。自带 PostgreSQL 可用下方命令生成自定义格式备份。使用 RDS 时记录可恢复时间点和快照标识。
4. 在试点配置中同时固定两个新镜像。检查 `CERTFLOW_1PANEL_WRITE_IDS`，未授权写入时保持为空。按部署手册重建服务，从 v1.1.2 升级到 rc.2 时，控制面自动执行 028 至 046。从 rc.1 升级时只执行 046。
5. 确认 `/healthz`、`/readyz` 返回 200，rc.2 的迁移台账为 46且 dirty 为 false。用对应账号查看 `GET /api/v1/takeovers` 的存量绑定。核对停用任务、手动站点、续期间隔、订单数和监听器指纹。检查普通用户无权访问运营统计。
6. 至少观察一个续期检查周期和两次巡检。记录签发订单、部署回执、各层 TLS 指纹、失败和恢复事件。对实际接入的产品分别记录结果。

```bash
umask 077
docker compose --env-file .env.production -f deploy/compose/docker-compose.prod.yml exec -T postgres \
  sh -c 'pg_dump -Fc -U "$POSTGRES_USER" -d "$POSTGRES_DB"' > certflow-pre-upgrade.dump
pg_restore --list certflow-pre-upgrade.dump
```

## 回退

遇到 dirty 迁移、密文无法解密、绑定改变、重复订单或非预期换证时，先停入口和所有控制面实例。保留故障库与日志，列出备份后已执行的操作。将完整备份恢复到新建空库，以原应用角色执行下列命令，连接信息通过本地 PostgreSQL 服务配置提供。

```bash
pg_restore --exit-on-error --single-transaction --no-owner --no-privileges \
  --dbname="service=certflow_restore" certflow-pre-upgrade.dump
psql "service=certflow_restore" -X -c 'SELECT version, dirty FROM schema_migrations'
```

确认台账与备份版本一致（v1.1.2 为 27，rc.1 为 45）且 dirty 为 false。将旧版双镜像指向恢复库并沿用原加密密钥。先核对备份后已发生的签发、云配置和面板变更，避免重新派发已完成的操作。数据库回退无法自动恢复外部证书。确认旧绑定、指纹和可用性后再恢复流量。
