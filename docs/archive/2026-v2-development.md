# CertFlow 2.0 阶段记录 · 2026-12-15 至 16

各段保留当时的验证范围和后续计划。部分待办已在后续阶段完成。请从[当前验收进度](../product/v2/delivery.md#remaining)查看结果。早期表名和接口示例仅用于追溯设计，集成请使用[控制面契约](../../contracts/control-plane/README.md)。

## 本地联调与设计验证

### 已完成 · 设计验证

- [x] 将一级导航收敛为证书托管、活动记录、设置，完成[交互原型](../product/v2/prototype.html)。
- [x] 使用示例数据验证申请、接管、关联、暂停与复查，覆盖 375、390、768、1280、1440px。

### 第一阶段 · 用真实数据替换原型（P0，现有读取接口优先）

- [x] **01 前端**　建立新工作台入口和切回旧版的开关。映射旧概览、证书、网站和通知深链接，保留账户管理、手动 DNS、版本与回滚入口。
- [x] **02 前后端**　对照证书、版本、关联关系、部署目标和自动化接口核对字段。缺失的跨页搜索与统计由服务端补齐，避免逐条查询证书详情。
- [x] **03 前端**　实现证书与网站联合搜索、需处理和临期筛选、桌面双栏、手机列表与详情。刷新、返回和切换资源时保留选中项与筛选条件。
- [x] **04 前端**　展示实际有效期、续期窗口、下次检查和逐站部署结果。高级策略标明来源。未配置验证时显示「未验证」，隐藏没有证据的节点数字。

**验收**　用普通用户与管理员分别核对新旧页面。同一证书的有效期、策略与网站一致，打开详情不触发签发、部署或配置更新。旧链接仍可定位目标（U01、U02）。

#### 2026-12-15 · 第一阶段本地联调

- 在 `codex/v2-workspace` 分支打开 `/workspace`。保留原概览和管理页面，可在工作台与旧版证书详情之间切换。申请、手动 DNS、版本和回滚沿用旧页面。当前没有更改生产入口。
- [只读工作台接口](../../contracts/control-plane/README.md)在一次数据库查询内返回搜索结果、筛选计数与站点证据。按当前用户权限隔离，管理员可切换到个人范围。单页 20 张，带选中 ID 的链接会定位到对应页。
- 本地 PostgreSQL 19 隔离库跑通 Go 全量测试和 vet。测试覆盖 22 张证书跨页定位、旧策略和直接关联、双站部分失败及恢复。Next.js lint、类型检查、生产构建通过。
- 用测试数据在本机 Chrome 验证中英文、深浅色、普通用户及管理员、375/768/1280px、长域名、斜线搜索、按网站过滤、展开后刷新、返回和旧版版本历史。浏览工作台前后任务表均为 0 行。
- 发布前仍需在 PostgreSQL 16 复测、完整键盘与 SSE 断线回归，以及专用测试环境联调。未接入生产数据或执行云端写入。第二阶段从 05 开始。

### 第二阶段 · 在一个页面完成申请和网站管理（P0，依赖 01–04）

- [x] **05 前端**　接入真实 ACME、DNS 和 ALB 账户。空账户提供内联引导，支持根域、通配符和多域名，逐域核对 DNS 授权。
- [x] **06 前后端**　复用现有证书创建接口，支持仅续期和多网站自动部署。确认前列出域名、续期策略、监听器和影响范围，提交时校验冲突，防止重复订单。
- [x] **07 前后端**　接入追加网站、调整续期、单站重试和回滚。逐站暂停与恢复先核对直绑和高级策略的作用范围，缺少单站能力时补接口，禁止误停整条策略。
- [x] **08 前端**　按证书与网站组织活动记录，显示运行中、等待用户、退避重试、失败和恢复。接入 SSE，断线重连或刷新后查询真实任务状态。

**验收**　测试环境一次申请、两站自动部署、第三站手动。一个站点失败后可单独恢复，无重复签发。能连续申请第二张证书，能区分暂停续期与暂停部署（D03、D05–D07）。

#### 2026-12-15 · 第二阶段本地联调

- 新申请页 `/workspace/new` 读取本人已验证账户，按域名显示 DNS 授权。自动验证沿用单一 DNS 账户，需要覆盖全部域名。手动 DNS 沿用旧入口。复核页显示自动部署涉及的监听器，允许仅续期或逐站选择手动部署。
- 工作台可调整续期窗口、追加网站、单站暂停和恢复、重试及回滚。暂停保留绑定并停止该站自动部署与巡检。恢复后遵循原策略。活动页 `/workspace/activity` 展示最近 100 个任务，支持证书、网站和任务链接。
- 本地 PostgreSQL 19 通过 Go 全量测试与 vet。使用模拟 ACME 和云接口运行实际 worker，覆盖两站自动、一站手动、部分失败、单站恢复、回滚、同键并发申请和跨账户隔离。迁移 028 补齐旧迁移漏建的 ACME 错误码列。
- Next.js lint、类型检查和生产构建通过。Chrome 连接本地 API 和隔离库，关闭浏览器联调用的后台调度和执行器。连续申请两张证书，各创建一个签发任务。验证账户刷新、追加手动网站、续期启停、部署启停、任务定位、模拟 SSE 断线后重查和退避时间。复查中英文、深浅色与 375、768、1280px 布局。
- 尚未发布。发布前仍需 PostgreSQL 16 和专用测试域名、非生产 ALB 联调。未使用生产数据或云账户。下一阶段从 09 开始。

### 第三阶段 · 验证实际生效并发现自动化故障（P0，建议纳入 v1.2）

- [x] **09 本地实现**　记录分阶段扫描、任务逾期和 worker 进度，实现独立停机监测与未确认提示。跨主机接入单列于[外部验收](../product/v2/delivery.md#remaining)（12A）。
- [x] **10 前后端**　给故障和恢复通知去重，将告警定位到具体证书、网站或系统组件（12B）。
- [x] **11 后端**　实现独立只读验证任务，分别记录云端绑定、ALB 直连及公网证据，防止旧检查覆盖新版本（12C）。
- [x] **12 前端**　网站行展开地址明细，区分部分生效、超时、独立 CDN 证书和证据过期，分开「重新验证」与「同步证书」（12D）。

**验收**　模拟停机、扫描延迟和 6/7 地址匹配。复查不产生云写入，恢复至 7/7 后只通知一次（H01–H04、V01–V05）。09 和 11 可与第一、二阶段并行。

#### 2026-12-15 · 第三阶段本地联调

- 09 的控制面监测和[独立检查器](../operations/watchdog.md)已实现。测试使用隔离库、可控时钟、本地 HTTP 服务和接收端。停机 3 分钟只告警一次，连续恢复两次后通知。独立主机和实际接收端尚未接入。
- 10 已接入调度告警、恢复、停用、通知渠道故障及工作台定位。单条策略入队失败后同批其余两条仍可入队。测试覆盖同一告警重复扫描、跨所有者隔离、退避和等待 TXT。管理员在活动页查看各阶段最近成功时间。
- 11–12 采用逐站显式启用。仅核对绑定、ALB 直连与公网 HTTPS。每轮最多检查 32 个地址，结果超过 12 小时标记过期。独立证书与托管版本分开显示。旧版自动同步和巡检仍按原策略执行，复查没有修改云资源的入口。
- PostgreSQL 19 跑通 Go 全量测试和 vet。监测、存储、HTTP API 及验证模块通过并发检测。Next.js lint、类型检查和构建通过。Chrome 与隔离 API 核对 375、768、1280px 中英文深浅色页面。地址和云端证据使用测试数据，6/7 显示部分生效，7/7 恢复只通知一次。10 次重验共享同一活动检查，过期租约和过时配置无法更新当前结果。
- 发布前仍需 PostgreSQL 16、专用非生产 ALB、公网独立握手与真实通知演练。未验证跨主机告警投递或真实地址覆盖率。尚未部署。

### 第四阶段 · 接管已有证书（P0，建议纳入 v1.3）

- [x] **13 后端**　实现云资源分页发现、快照与缺失权限报告，支持跨凭证识别同一监听器（13A）。
- [x] **14 前后端**　实现服务端计划预览与确认，展示共用域名、原绑定、预计切换时间和冲突原因。计划过期或绑定变化时重新核对（13B）。
- [x] **15 前后端**　开放仅观察、到期前接管和取消等待。等待期间零云写入，首次签发失败保留原绑定（13C）。
- [x] **16 测试**　用旧版数据演练迁移、并发确认、凭证轮换和失败恢复。核对旧计划的周期、停用状态与目标归属（13D）。

**验收**　未确认不接管，重复确认只创建一个计划，外部人为变更后暂停首次切换（D01–D07）。

#### 2026-12-15 · 第四阶段本地联调

- 接管向导位于 `/workspace/takeover`。按云凭证与地域保存完整扫描时间及快照，失败提示读取环节。沿用旧版监听器 ID 全局排他规则，跨凭证可识别占用，同名 ID 在不同云账户或地域也会受限。尚未合并多凭证的资源目录。
- 支持仅观察、提前 30 天、立即签发及精确指纹复用。默认证书需具备完整 SAN、到期时间与 SHA-256 才能接管。限运行中的 HTTPS 443，同一批次使用一个共同业务域名。签发时一个已验证 DNS 账户须覆盖全部域名。确认后每个监听器新建专属目标，开启只读检查。定期纠偏默认关闭。
- 确认前重新核对，预览 10 分钟有效。观察和等待期间每 6 小时复核，进入窗口时再次复核。首次切换前检测到人工换证或写后读回不符，会记录差异并阻止继续部署。解除关联后可重新接管。云端更新缺少条件写入能力，读取与写入之间仍存在竞争窗口。
- PostgreSQL 16 和 19 通过 Go 全量测试与旧版迁移演练。Go vet 与 ALB、HTTP API、存储和部署模块的并发检测通过。覆盖跨用户并发占用、整批回滚、凭证轮换、过期预览、延后启动、首次签发失败重试、人工换证、接口响应丢失和旧策略周期与停用状态。
- 前端 lint、类型检查及生产构建通过。Chrome 连接隔离 API，模拟云接口并关闭后台执行器。核对 375、768、1280px、中文浅色和英文深色，跑通等待计划的预览、确认与停止。
- 尚未发布。需在非生产环境验证真实 CAS 元数据可用性、ALB 变更与公网握手，以及独立监测与真实通知。发布继续使用原 GitHub Actions 流程。

### 2026-12-15 · 14C 本地联调

- [设置 → 服务器](../operations/configuration.md)位于 `/settings/servers`。迁移 035 保存个人连接、加密 API Key 和最近完整清单。已核对 1Panel v2.6.1 的接口结构及官方签名文档。首版仅支持可验证的公网 HTTPS 面板、本机节点、HMAC-SHA256 与手动刷新。
- 使用模拟 1Panel、真实隔离数据库和 Chrome 完成添加、搜索、证书共用关系、读取失败、恢复、更换密钥、移除的验证。覆盖 PostgreSQL 16 并发检测、PostgreSQL 19 全量测试、前端检查与生产构建、375/768/1280px 中英文深浅色页面。单节点缺页保护已测试，P01 的多节点部分尚未验收。
- 尚未连接真实面板或生产服务器。未实现定时监测、接管、换证或重载。现有站点的自动续签仍由原系统负责。

### 2026-12-16 · 14D 本地联调

- `/workspace/panels` 可从证书工作台和服务器清单进入。迁移 036 保存接管快照、版本、核验和确认状态。只读复查，未启用定时任务、面板写入或自动部署。
- 模拟单节点完成共享阻断、独立绑定、续签责任确认、暂停、恢复与退出。测试了确认前共享关系变化、过期预览、密钥轮换、托管版本变化和 TLS 不匹配。通过 PostgreSQL 16 并发检测、19 全量测试、前端检查与生产构建，Chrome 验证 375、768、1280px 中英文深浅色页面。
- 仅对已独立手动绑定且面板自动续签关闭的网站核验同机 443。不同地址别名、跨节点互斥、Agent 协同、真实部署和回退仍待验证或实现。尚未使用真实面板或发布，P01–P05 外部验收继续保留。

### 2026-12-16 · 14E-1 本地联调

- 迁移 037 增加部署尝试、结果和独立跟随开关。控制面默认禁写，按连接 ID 授权。使用 1Panel v2.6.1 单网站 HTTPS 接口，创建独立绑定，保留原证书。恢复旧绑定需要单独确认。
- 隔离数据库与模拟面板覆盖共用证书、配置漂移、权限限制、续期跟随、回退、未知来源、并发占用、进程中断、响应丢失、重载后源站不匹配、只读回查及告警。Chrome 验证中英文、深浅色及 375、768、1280px 布局。通过 Go 全量测试、PG16 并发检测、PG19 回归、前端检查与生产构建。
- 未连接生产或真实测试面板。按[试点验收清单](../operations/configuration.md#1panel-网站部署试点)继续 14C-1 和 14E-2，P01–P05 外部验收继续保留。未发布。

### 2026-12-16 · 14C-1 / 14E-2 本地隔离验证

- [本地隔离复测](../operations/configuration.md#本地隔离复测)新增真实 OpenResty 进程。验证平滑重载时旧进程短暂提供旧证书，部署和恢复改为连续两轮核验。回查不重发，跨节点引用仅供观察。
- 通过 PostgreSQL 16 并发检测、19 全量测试、前端类型检查、lint、构建和 Chrome 操作验证。未使用真实面板、生产凭证或真实 ACME 签发。外部验收继续保留。

### 云产品与群通知 · 本地联调

- [x] **14A 本地联调**　分开适配 CDN 与 DCDN，验证部署、回读、取消、续期跟随和版本保留。
- [x] **14A OSS 本地联调**　迁移 034 将 Bucket 地域和名称写入独立计划。在「阿里云证书部署」中选择已绑定的自定义域名。模拟验证首次配置确认、条件换证、跟随续期、人工变更保护、复查和停止，Chrome 核对中英文和移动布局。
- [x] **14B 本地联调**　飞书、钉钉、企业微信独立配置、测试消息、投递历史与失败恢复。

#### 2026-12-15 · 14B 本地联调

- [群机器人通知](../operations/observability.md)位于 `/settings/bots`，使用 HeroUI。每位用户在每个平台可保存一个机器人，自动通知默认关闭。支持临期、异常、恢复、接管复核与可选续期成功通知。尚未提供按单张证书或严重度筛选。
- 迁移 032 独立保存群通知与投递记录，不会自动开启渠道。测试使用模拟平台，覆盖 HTTP 200 携带拒收码、重试耗尽、切换地址、旧租约、暂停恢复和跨用户隔离。Chrome 验证中英文、深浅色、键盘与 375、768、1280px 布局。未向真实群聊投递，尚未发布。

#### 2026-12-15 · 14A 本地联调

- [阿里云证书部署](../operations/configuration.md)位于 `/workspace/edges`。迁移 033 使用独立计划和版本记录。预览只读，确认后按云账号、产品、加速域名排他执行，跟随续期需显式开启。公网抽查与云端状态分开显示。
- PostgreSQL 16 全量并发检测、PostgreSQL 19 全量测试、lint、构建和 Chrome 联调通过。模拟两个产品和 CAS，覆盖复用、人工换证、过期预览、旧租约、响应丢失、续期、停止和回退。公网样本来自模拟数据，尚未验证真实边缘节点或发布。

## 早期存储与 API 提案（已由候选版实现取代）

### 存储与一致性

按以下顺序增量迁移，编号在实际合并时分配。所有独立资源表带 owner_user_id，子记录通过父资源校验归属，系统级记录使用明确的 system 范围。主键优先 UUID，时间用 timestamptz。外键按现有用户、目标与版本 ID 建立，删除保留审计摘要。

| 批次 / 拟新增表 | 核心字段 | 约束、查询与保留 |
| --- | --- | --- |
| A · component_health | instance_id, component, stage, heartbeat_at, started_at, succeeded_at, error_code, failures | 实例与阶段唯一。按阶段取最近成功值。过期实例留 7 天，阶段最后成功持久保留 |
| A · health_events | scope, resource_key, reason, severity, opened_at, acknowledged_at, resolved_at, resolution, revision | 未关闭行部分唯一索引 (scope, resource_key, reason)。转移与 outbox 同事务 |
| B · verification_profiles | target_id, revision, origin_sni, public_name, public_mode, cadence_minutes, enabled | 目标唯一，更新要求匹配修订号。旧配置缺省不写入 |
| B · check_jobs | kind, subject_id, input_revision, dedupe_key, state, due_at, lease_until, lease_token, attempt | 活动键唯一，(state,due_at) 索引。验证与发现专用，只读外部操作 |
| B · verification_runs | target_id, sequence, version_id, target_revision, profile_revision, layer, observed_at, total, matched, different, unreachable, unchecked, result | (target_id,layer,sequence) 唯一。每层保留最近结果，历史摘要 90 天 |
| B · verification_endpoints | run_id, address, family, result, fingerprint, not_after, latency_ms, error_code | (run_id,address) 唯一，14 天清理。只向授权用户返回地址 |
| C · inventory_scans / inventory_items | scan_id, credential_version_id, region, completeness, resource_key, kind, sanitized_metadata, last_seen_at | 每所有者与稳定资源键唯一。保留最近完整快照，未完整项附时间。原始云响应不入库 |
| C · management_plans | id, owner_user_id, revision, snapshot, digest, expires_at, state, request_key, result_id | (owner_user_id,request_key) 唯一。未确认预览 24 小时清理，已确认保留结果引用和审计 |
| C · target_claims | canonical_target, plan_id, certificate_id, generation, state, released_at | 活跃键唯一，跨凭证别名互斥。覆盖所有旧、新写入口 |
| C · takeover_schedules | plan_id, source_asset, expected_remote_id, observed_expiry, issue_after, next_check_at, state, reason | 每计划及源资产唯一。按 next_check_at 领取，首次签发幂等 |
| C · delivery_intents | job_id, target_id, version_id, generation, credential_version_id, config_revision, expected_remote_id, mode | job_id 唯一，旧任务按原规则执行；新计划缺失快照时禁止云写入 |

表 B 与现有 site_deployment_results 并存。原表继续回答「最后部署版本」，新表回答「当前配置的握手证据」。读接口必须按目标、当前版本、配置修订号过滤。统计表只放汇总，节点过期后仍保留计数。

**并发边界**　检查队列按到期时间使用 FOR UPDATE SKIP LOCKED 领取，租约 90 秒，每 30 秒续租。提交按租约令牌比较，超时回收，重复请求只返回同一活动记录。检查池与签发池隔离，每账户同时运行 2 个检查任务。资源发现按页执行，限流时按提供商建议退避并保存游标。新扫描不可清除另一扫描较新的结果。检查频率和保留期上线前以真实目标规模压测确认。

**旧绑定占用**　先通过 certificate_site_links 组合所有活跃来源，重复指向同一证书时合并占用，保留策略来源。映射多个证书或无法确定稳定账户键时标记冲突并阻止新增占用。服务端所有写路径共用同一校验与加锁顺序，包含旧版绑定、启用高级策略、编辑目标和接管。不可静默删除旧任务或自动改换默认证书。

### API 草案

以 `/api/v1` 为前缀，Console 仍通过 BFF。实现前在 [Control Plane 契约](../../contracts/control-plane/README.md) 落 OpenAPI，生成客户端。现有 create、lifecycle、run 接口保留。页面不得调用云端写 API。

| 方法与路径 | 用途及返回 |
| --- | --- |
| GET /health/summary | 当前主体的健康摘要、事件计数、证据时间。系统明细复用 GET /admin/observability 扩展 |
| GET /health/events?state=open&cursor=… | 返回按严重级别、时间、ID 排序的事件与 nextCursor |
| POST /health/events/{id}/ack | 记录已读，返回 204，保留未恢复状态 |
| GET /deployment-targets/{id}/verification | 获取策略、三层摘要、最近有效结果与过期时间 |
| PUT /deployment-targets/{id}/verification | 以 If-Match 更新策略，只允许授权目标。202 返回验证任务 |
| POST /deployment-targets/{id}/checks | 重新验证，202 返回 checkId、是否复用。无策略返回 422 |
| GET /checks/{id} | 按层返回进度和分页节点证据，检查被取代时返回 superseded |
| POST /inventory/scans | 提交 credentialId、regions 与 kind 白名单，202 返回 scanId |
| GET /inventory/scans/{id} | 分页返回候选、匹配依据、时间、权限缺口和完整性 |
| POST /management-plans | 从快照生成预览，201 返回影响范围、阻断项、摘要和有效期 |
| POST /management-plans/{id}/confirm | If-Match 与 Idempotency-Key 必填。首次 202，重放 200 返回同一结果 |
| GET /management-plans/{id} | 查询签发、目标、验证及首签计划，含允许的下一步 |
| POST /management-plans/{id}/cancel | 取消尚未执行的接管，已发生外部变更时 409 并指向解除托管 |

### 计划示例

```json
{
  "mode": "takeover_at_window",
  "domains": ["shop.example.com"],
  "scanId": "scan-demo",
  "dnsAccountId": "dns-demo",
  "acmeAccountId": "acme-demo",
  "renewBeforeDays": 30,
  "targets": [{
    "itemId": "listener-demo",
    "autoDeploy": true,
    "repairDrift": false,
    "originSni": "shop.example.com",
    "publicMode": "independent"
  }]
}
```

```json
{
  "id": "plan-demo",
  "revision": 1,
  "digest": "sha256:EXAMPLE",
  "expiresAt": "2026-12-15T07:30:00Z",
  "effects": {
    "now": ["reserve_target", "observe"],
    "after": ["dns_challenge", "issue", "deploy_default", "verify"],
    "issueAfter": "2027-02-13T01:59:20Z",
    "affectedTargets": 1
  },
  "blockers": [],
  "warnings": ["external_rollback_only"]
}
```

示例使用简写 ID。实际请求引用服务端资源，确认 body 只含 digest，If-Match 为 revision 对应 ETag。幂等键按用户和操作隔离，相同键不同输入返回 409。已接受请求的重放优先于过期判断，但仍须重新校验访问权限。预览过期、云端变更、绑定占用与凭证轮换分别返回 plan_expired、source_changed、target_claimed、credential_changed。修订不同返回 412。422 返回字段级原因，429 附重试时间。跨所有者查询不暴露资源存在性。所有错误携带 code、message、fieldErrors、requestId，禁止向前端返回云端原始异常。

**实时与审计**　复用 GET /events，增加 health.changed、verification.completed、inventory.updated、management.changed。事件只含归属可见的资源引用、修订和状态。客户端精确失效查询，断线恢复重新拉取。审计记录操作者、来源、计划摘要、旧新版本、配置变更、请求 ID、云请求引用及结果。站内通知沿用现有投递机制，按事件 ID、状态修订与渠道去重。
