# Control Plane 契约

此目录用于保存 Console 与 Control Plane 之间的版本化 API 契约。引入 OpenAPI 后，规范文件命名为 `openapi.v1.yaml`，并由 CI 生成 Console 类型和客户端代码。

控制台用户 API 通过 Next.js BFF 代理到 `/api/v1`。独立的 [Agent v1](../agent/v1/README.md) 设备接口使用原始签名字节，不透传用户 Cookie。控制面内部数据库模型不得作为跨应用契约。

### GET /api/v1/events

登录后建立 SSE 流。管理员可见全部事件，普通用户限本人。首次连接返回当前游标。重连优先读取 `Last-Event-ID`，其次读取 `after`，从该非负游标之后每批补发 100 条，直到追上实时流。显式游标 0 从最早保留的事件开始。保留期为 30 天。慢连接队列满时断开，客户端按已收到的事件 ID 恢复。

### GET /api/v1/admin/operations

管理员只读运营汇总。Console 从 `/api/admin/operations` 代理。响应禁止缓存。普通用户返回 403，不支持的周期返回 400。仅返回本实例的计数和时间，不包含账号、站点或证书标识。

- `period` 支持 `7`、`30`（默认）、`90` 和 `month`（上个自然月）。按北京时间取已结束的自然日，`start` 与 `end` 含首尾。
- `asOf` 是实时统计时点。`enabled` 只含启用的普通账号，排除管理员和列入 `operations_exclusions` 的内部账号。`excluded` 为已排除的启用账号数。`loggedIn` 统计近 30 天登录的账号。
- `managed` 要求有效证书启用自动续期且存在跟随目标。仅续期计入 `renewalOnly`。`sites` 按所有者与具体域名去重，通配符与缺失域名计入 `unmapped`。`targets` 按自动绑定计数。`products[].aligned` 为该产品下已记录同步到当前版本的目标数，不代表公网验证或 24 小时交付成功率。
- `urgent` 为 7 天内到期且未启用自动续期、版本无效或有未恢复续期事件的证书数。`atRisk` 为涉及的账号数。按 `invalid`、`unscheduled`、`unresolved` 顺序归类，每张证书仅计一次。`incidents` 为未恢复的 ALB 部署事件数。
- 周期内的 `registered` 为新注册且当前仍启用的普通账号数。`renewed`、`owners` 分别统计调度任务成功签出的有效新版本数和涉及的账号数，含自动重试。`due` 是原到期日在周期内的已观测续期轮次，按原版本去重。`onTime` 要求在观测后、原到期时间内签出新版本。分母为零时不计算成功率。
- `days` 从周期开始前一天（净增基准）到期末，每日包含 `day`、`managed`、`sites`、`targets`。每 10 分钟采集，当日最后一次采集需在 23:45 或之后。缺样记为 null，已采集且无托管记录为 0。`firstDay` 为最早可用的已结束日期，无数据时为 null。日快照保留采集时口径，后续账号停用不追溯改写。采集前或停机期间的应续期轮次可能缺失。

- `openIncidents` 统计当前启用业务账号下未恢复的续期、ALB 部署与网站验证事件。`oldestIncidentMinutes` 为最早一条事件的持续分钟数，向下取整，无事件时为 null。
- `manualRenewals` 与 `onTime` 分别表示原证书到期前由人工任务、调度任务首次成功续期的轮次。仅认同一张证书和原版本的有效签出记录，重试不重复计算。无法关联的外部人工操作不推断为成功。

#### 24 小时交付质量

`delivery` 按 `product` 返回 `all` 和有样本的产品。统计本期和前一等长周期内签出的版本，只包含采集启用后、签出时已启用跟随的目标。当前已停用或排除的账号不参与。1Panel 只跟随续期。按版本、产品、目标去重，后续暂停或解绑不从基线删除。

- `pending` 为签出未满 24 小时的目标数。满 24 小时后计入 `mature`，即使提前收到回执也按同一时间点纳入。
- `automatic` 为 24 小时内自动完成的目标数。`manual` 为同期通过 ALB 手动同步或手动运行任务完成的目标数。`late` 为超过 24 小时才完成的目标数。三者之和与 `mature` 的差额为仍缺少成功回执的目标数。缺回执的目标中，`paused` 表示签出后曾暂停，`detached` 表示已观测到解绑、停止或取消。两者同时出现时只计入后者。暂停后恢复且仍缺回执的目标保留曾暂停标记。收到成功回执后按实际交付时间重新归类。升级前缺失的变更记录不回填。
- `versions` 为已满 24 小时的版本数，`complete` 为所选范围内全部目标都自动按时完成的版本数。合计行按版本重新去重。`previousAutomatic` 与 `previous` 为上期自动完成数和分母。任一期无分母时不显示变化量。
- ALB 取成功部署任务对应的版本记录，排除巡检。边缘产品取进入 active 状态的回执，1Panel 取续期应用并完成验证的回执。只认首次匹配回执，无法归因外部人工干预。采集异常写入数据库警告，可能造成缺样。公网 TLS 验证另查。

#### 留存、增长和上月成本

- `cohorts` 按首次观测到托管的周一分组。只统计首次观测后第 `horizon` 天（30 或 90）落入所选周期的账号。留存率为 `retained / (eligible - missing)`。观察日漏采单列，当日有快照但账号退出、停用或注销计入流失。采集之前的接入日期无法还原。
- `membership` 按北京时间倒序列出周期内有托管状态采样的日期。每项含 `day`、`complete`、首次观测进入 `first`、退出 `left`、回流 `returned` 和其中与上次退出在同一天的 `sameDay`。按次数统计，一个账号可多次回流。首批存量作为基线。排除名单中的账号不参与统计。迁移 045 前的快照不补推变更。
- 采样间隔目标为 10 分钟。第一天、相邻样本超过 15 分钟或缺少当日收盘快照时 `complete=false`。未采样日不返回，部分采样日仅列已观测次数。采样之间短暂退出又恢复可能无法观测。
- `growth` 比较期初和期末。缺任一快照返回 null。期末出现、期初缺席的账号按是否有更早托管记录区分 `returned` 和 `first`。网站净增等于 `addedSites - lostSites + existingSites`。两个端点间的短期变动不单列。
- `distribution` 按期末网站与目标用量分别分组，统计账号数及用量合计。缺期末快照返回 null。分布和留存中不足 5 人的细分组合并到各自的 `other`。
- `cost` 固定使用北京时间上个自然月。月总成本按分计算，由固定成本、变动成本、支持分钟数与时薪折算的支持费用相加得到，四舍五入到分。任一项缺失时 `total` 为空。仅在月内每天均有可信快照且 `accountDays` 大于 0 时计算 `perAccount`，即月总成本除以日均托管账号数。上月成本仅由管理员补录。

#### 7 日接入与计价试算

- `activation` 按所选周期内注册且当前启用的普通账号去重，使用注册后 168 小时的完整观察窗。未到期列入 `pending`，采集启用前注册且已到期的列入 `unknown`，其余计入 `eligible`。各阶段均以 eligible 为分母。
- `issued` 统计成功签发，`delivered` 统计对应签出版本的自动部署成功回执，`verified` 需要同一目标、同一版本在交付后有公网验证通过记录。`medianHours` 是注册到首次自动部署的中位小时数，缺样为 null。`renewalOnly` 为已签出且观察到仅续期、窗内无成功自动部署的账号。缺少验证证据不能推断公网失败。
- 迁移 046 开始采集首次接入方式。`activation.entryStartedAt` 为采集起点，`entries` 按首个动作对 `eligible` 互斥分组，只列有样本的组。每组返回 `entry`、`eligible`、`issued`、`delivered`、`verified`、`renewalOnly`。以组内账号数为分母，后续阶段统计同一账号在注册后 168 小时内的行为，不要求由首次动作直接触发。仅续期是行为结果，可以出现在任意组。总体中位耗时只在未筛选时显示。
- `application` 为新建证书。`observe` 为确认 ALB 或 1Panel 仅观察计划。`takeover` 为确认 ALB 接管（含等待窗口和复用），或确认 1Panel 手动或跟随计划。按事务开始时间取最早记录，同一接管事务生成的证书归入接管。预览、清单、只读检查不计入。后续暂停、删除计划不改变首次来源。复用证书和观察不要求新签发，未签出不表示流失。
- `history` 为已具备总体漏斗数据但在来源采集前注册的账号。`unrecorded` 为采集开始后注册但窗内没有上述记录的账号，可能包括未操作、其他操作或采集遗漏。历史来源不从当前绑定推算。采集失败写入数据库警告，统计响应不返回账号、证书或计划标识。
- `allowances` 固定取上个北京时间自然月。快照未覆盖全月返回 null，无托管账号返回空数组。按网站和目标分别统计 1、3、5 三种免费额度。月内有托管记录的账号计入 `accounts`，超过额度满 7 天计入 `candidates`，只超 1 至 6 天列为 `transient`。此前有托管记录的候选计入 `established`，有未映射目标的账号计入 `unmapped`。
- 试算在浏览器内完成。附加包按全体月内托管账号估算。预计付费账号等于候选数乘以转化率，月余额等于预计人数乘以单价扣除增量成本后的净贡献再减去月成本。缺成本不推算余额和盈亏平衡。试算参数不持久化，不生成订单或任务。

#### 多档价格和付费试点评估

- `allowances[].higher` 是第 7 高日用量超过 10 的候选数，其余候选归入基础档。`previous` 是前一个自然月按同样免费额度统计的候选数，缺任一天为 null。`topFive / volume` 按月累计网站日或目标日计算前五个账号用量占比。用量为零时不计算占比。
- 年付按每档月价乘 12 再减免，年费四舍五入到分，收入按 12 个月分摊。预计付费人数按两档共用转化率计算。盈亏平衡按候选档位占比加权，向上取整。移除一名最高价候选后保留全部基线成本，按同一转化率重新试算。
- `review` 独立于看板筛选周期。首次托管月末满 90 日后，才计入批数 `months` 和账号数 `eligible`。观察日缺样 `missing` 单列。近 90 个完整日按调度续期账号 `owners`、已观测到期轮次 `due`、按期完成数 `onTime`、快照天数 `days` 分别评估。日快照覆盖无法保证采集了全部续期轮次。访谈意愿和重大事故需另行核实。

### GET / POST /api/v1/admin/operations/reviews

仅管理员可访问，响应禁止缓存。GET 按月份、版本倒序返回 `items`，从 `offset` 开始最多取 13 条。控制台展示前 12 条，第 13 条用于判断能否翻页。

POST 追加上个北京时间自然月的复盘。传入 `month`、该月最新 `revision`（首次为 0）、报价版本 `offer` 和权益 `benefits`。计价参数为 `metric`（sites、targets 或 addon）、`free`（1、3、5，附加包用 0）、`annual`、月价 `price`、可空高档月价 `premium`、增量成本 `increment`、年付减免 `discount` 和假设转化率 `conversion`。金额用人民币分，百分比用基点。

每一版单独填写同一报价下去重受访账号数 `interviewed`、愿意试用数 `interested` 和主要拒绝原因 `objection`（none、price、benefits、need、trust、unknown）。不收集受访账号标识。严重事故核查 `incidents` 由管理员填报 unknown、clear 或 open。复盘结论 `decision` 可选 observe、revise 或 discuss，仅作内部记录。

服务端在同一事务读取保存时的月成本、候选规模及 90 日运营数据。保存成功返回 204，月份或版本冲突返回 409，填报不合法返回 422。旧版记录保持原样。查看历史时以已保存的参数和数据重算预估收入及余额。缺失的成本和用量不按零处理。

### PUT /api/v1/admin/operations/cost

管理员按月整体替换本实例承担的服务成本。请求包含 `month`（YYYY-MM，仅上个自然月）、`revision`（初次填 0，此后使用最近读到的版本）、`fixed`、`variable`、`minutes` 和 `hourly`。费用与时薪用人民币分，支持时长用分钟。未知值填 null，缺省字段也会清空。数值必须为非负整数。固定和变动费用各不超过 1000 亿分，时薪不超过 1 亿分，工时不超过 100 万分钟。

迁移 046 支持可选对象 `sources`。其中 `fixed` 和 `variable` 可填 `bill` 表示管理员已核对平台账单，`minutes` 可填 `timesheet` 表示核对过工时，`hourly` 可填 `rate` 表示核对过人工单价。每项也可用 `estimate` 表示估算，空字符串或缺省表示待核对。没有数值时不能标记来源，0 有效。整体提交时未传来源会清空旧标记。控制台修改数值时会重置对应标记。

来源由管理员填报，不上传账单或员工资料。已录入的估算和未核对数值仍计入试算，来源覆盖与金额完整度分开显示。历史复盘保留保存时的来源，旧记录默认待核对。

成功返回 204，重新读取看板获取新版本。非管理员返回 403，并发修改冲突返回 409，月份或数值越界返回 422。该接口只保存成本记录，不创建订单或改变账号权益。

### Linux Agent

`GET /api/v1/agents` 仅返回当前用户的 `agents` 和可选 `certificates`。每个设备含状态、最近心跳、观测指纹和最近一次 `check`（可为空）。`check.current` 标记该目标版本是否仍有效。列表不会返回注册码或密钥。

`POST /api/v1/agents` 接收以下 `action`。输入不合法返回 422，状态冲突或资源不属于当前用户返回 409。响应禁止缓存。

| action | 输入 | 效果 |
| --- | --- | --- |
| `invite` | `name`、`host`、`port` | 201 返回 `id`、`expires` 和一次性 `code` |
| `check` | 设备 `id`、证书 UUID `certificate`、幂等 UUID `request` | 204 表示请求已受理。重复请求须使用同一证书 |
| `cancel` | 设备 `id`、任务 UUID `check` | 204 取消指定未完成任务 |
| `disable` | 设备 `id` | 204 撤销注册或身份并取消未完成任务 |

### GET /api/v1/workspace

Authenticated read-only snapshot of the certificate workspace. Uses the certificate list's owner scope, including `scope=mine` for administrators. Search `q` matches literal substrings in certificate names, domains, linked site names and hostnames. Counts are computed after search and before `filter=all|attention|expiring`. Expiring means still valid and expiring within 30 days. Attention includes failures, expired or revoked certificates, pending manual DNS and failed site checks.

Pages start at 1 with 20 certificates per page. A matching `selected` certificate ID takes precedence over `page`. The response contains `asOf`, `page`, `pageSize`, `counts` and `data`. Each row includes current validity, renewal window, next scheduled check and deduplicated site results with policy source. Missing dates are null. No cloud APIs or jobs are invoked.

### Workspace changes

- POST /api/v1/certificates accepts optional `requestId` and `manualTargetIds`. Repeating the same request for one owner returns the original ID. Reusing its key with different inputs returns 409. Manual sites remain linked without automatic delivery. Each configured site hostname must match a SAN.
- POST /api/v1/certificates/{certificateID}/lifecycle accepts `pause`, `resume` and `attach_manual` with `targetId`. A pause keeps the binding and suppresses scheduled and new-version delivery for that site across policy sources. Active deployments must finish before pausing. Resuming restores the previous policy without a forced upload. Use `enable` with optional `renewBeforeDays` from 1 to 90 to adjust renewal independently.
- GET /api/v1/workspace/activity supports `certificateId`, `targetId`, `jobId` and `scope=mine`. It returns up to 100 recent jobs with the latest attempt, retry time and incident recovery status. No job payloads or secret material are returned.

### Automation monitoring

GET /api/v1/workspace/monitor returns up to 100 incidents, open first. Filters include `certificateId`, `incidentId` and `scope=mine`. Only the global admin view includes stage progress, worker polling, queue age and lease count. A null last success means no successful scan has been recorded. The monitor.incident event uses the incident ID and a status of failed, escalated, disabled or recovered. Service readiness remains independent of scheduling results.

### Read-only site verification

POST /api/v1/certificates/{certificateID}/checks accepts `targetId` and an optional `mode`. The owner can opt in with `direct`, `independent` or `unknown`. Omit mode to repeat a configured check. Use `off` to remove the plan. A 204 response acknowledges the request. It does not attest that the site passed. Unsupported, unbound, paused or uncovered sites cannot be manually queued.

GET /api/v1/workspace includes a nullable site `check` with mode, pending flag, checked/next times, expiry flag and the latest matching report. The report separates observed binding, ALB origin and public HTTPS. A missing, empty or ambiguous default certificate ID leaves the binding unavailable. TLS results are still reported independently. Address counts describe the current DNS sample. The first 32 unique addresses are eligible for verification. Only the managed fingerprint counts towards matched. An independently valid leaf is not a match. Once enabled, checks run after deployments and every six hours, with additional checks during propagation. A check cannot invoke a deployment or change a listener. Existing scheduled deployments retain their own behavior.

### Existing ALB certificates

GET /api/v1/takeovers returns the signed-in owner's confirmed plans in `data` and a read-only `legacy` report. The report includes disabled bindings and the original deployment policy interval. A plan's `accepted` state records submission. Check the certificate workspace for issuance, deployment and public verification. The optional `results` map holds the first switch outcome by listener ID.

POST /api/v1/takeovers accepts an `action` and the following fields.

- `discover` takes `credential` and `region`. STS identifies the account. ALB inventory follows all pages. A failed read returns the previous timestamped inventory with `complete=false` and `failedRead`, or 422 if none exists. Missing listeners stay visible and cannot be selected. No automatic detach occurs.
- `preview` takes the same fields plus `listeners` and `mode`. Use `observe` to inspect the current default without requesting key material. Replacement needs an unclaimed running HTTPS listener on port 443, SHA-256, expiry and the full SAN set. All selected certificates must cover the same `host`. Modes `now` and `window` require `name`, `acme` and `dns`. One verified DNS account must cover the combined names. The `window` starts 30 days before the earliest expiry and must be in the future. Mode `reuse` requires an exact fingerprint match to a current valid managed version. Periodic drift repair requires an explicit `repair=true`.
- `confirm` takes the preview `id` and `digest` within ten minutes. The server rechecks cloud evidence and local references. A competing binding aborts the whole transaction. A replay returns the saved state. Unconfirmed previews are removed after 24 hours. Observations do not reserve listeners. Waiting plans reserve listeners without issuing or deploying. Both are rechecked every six hours and waiting plans are also checked at the scheduled start. Changes or an unavailable baseline suspend the plan for review.
- `cancel` takes `id` and returns 204 for an observing, waiting or review plan. For accepted plans use the certificate lifecycle action `detach` with `targetId`. Neither operation restores or deletes a cloud certificate.

Each accepted listener gets a new target with read-only checks enabled. A changed default before first replacement or an unexpected readback blocks further deployment for that association. Review the observed ID, unlink the site and preview again. The provider update is unconditional, so a concurrent external edit between the last read and write remains possible.

### Personal chat notifications

GET /api/v1/profile/bots returns the caller's saved channels in `data`, including `provider` (feishu, dingtalk or wecom), `revision`, `enabled`, `paused`, `renewals`, `signed` and the ten most recent deliveries per provider. Neither URLs nor signing keys are returned. This also applies to administrators.

PUT /api/v1/profile/bots takes `provider`, `revision` (zero on creation), `enabled` and `renewals`. Supply `url` on creation or to replace the entire destination, including the optional `secret` for Feishu and DingTalk. Omit both to keep the current destination. A stale revision returns 409. Save does not send a test. New channels default to off. Enabled channels receive expiry, incidents, recovery and takeover review. Successful renewals are opt-in.

POST /api/v1/profile/bots takes `provider` and the saved `revision`. It queues one test even when automatic delivery is off. A 202 response acknowledges queueing only. An outstanding test, a test within 30 seconds or a stale revision returns 409. Check the history for provider acceptance. Tests never create certificate tasks, inbox events or email. Automatic delivery pauses after a permanent refusal or five failed attempts. A successful test clears the pause. Replacing the destination invalidates queued work. A request already in flight can still reach the old destination.

### Aliyun CDN, DCDN and OSS

GET /api/v1/edges returns the caller's issued certificate choices and confirmed plans, including the previous certificate, requested CAS ID, observed binding, cloud progress and separate public HTTPS sample. Administrators also get only their own resources. GET never contacts a provider.

POST /api/v1/edges accepts one action.

- `domains` takes `product` set to `oss`, `credential`, `region` such as `cn-shanghai` and `bucket`. Returns a sorted `domains` array of eligible exact hostnames on that bucket. Checks the STS account against the bucket owner. If OSS reports a display name, the server verifies the owner ID via GetBucketInfo. This action never creates a plan.
- `preview` takes `certificate`, `credential`, `product` (cdn, dcdn or oss), a concrete `host` and optional `follow`. OSS also requires `region` and `bucket`. Other products reject nonempty bucket fields. Reads the binding and returns a ten-minute plan. No upload or deployment occurs. CDN and DCDN require active HTTPS. OSS requires an enabled mapping with either no certificate (`baseline.kind` is `none`) or an enabled Hangzhou CAS certificate (`cas`). The API represents CAS IDs without the OSS region suffix.
- `confirm` takes the preview `id`. The first OSS installation also requires `acknowledgeFirstInstall` set to true. Revalidates the account, credential revision, leaf, coverage and current binding. The same account, product and hostname can have only one live plan. Repeating confirmation returns the existing plan. With follow enabled, a newer issued version can replace the last confirmed binding. Rollbacks and external changes require review.
- `check` takes an active plan `id` and requests readback and a new public TLS sample. Checking never resubmits the certificate. Provider acceptance and public matching are separate.
- `cancel` takes a plan `id`. Stops future work and releases the reservation without restoring or deleting a cloud certificate. A busy worker returns 409. Stop a plan in review before previewing a replacement.

The worker persists the desired CAS ID before issuing the product-specific update. After a lost response it only reads back the binding. Unresolved updates require review. OSS replacements pass the observed `PreviousCertId` and set `Force` to false. OSS requires `Force` for the first installation. CDN, DCDN and initial OSS installations can race with changes between the last read and write. CertFlow does not manage DNS or remove mappings.

### 1Panel v2 read-only inventory

GET /api/v1/panels returns `panels` scoped to the current user, including for administrators. Each entry contains `id`, `name`, `origin`, `revision`, `checked`, `attempted`, `failedStep` and a `snapshot` with `sites` and `certificates`. GET never contacts 1Panel. The snapshot contains selected metadata only. Website references on certificates identify shared bindings by ID. An absent expiry or renewal setting is unknown.

POST /api/v1/panels accepts `action` set to `create`, `name`, an HTTPS `origin` and `apiKey`. A successful complete read creates a connection and returns its `id`. Origins are unique per owner. The optional `nodes` array adds up to eight distinct remote names. The local node is implicit. Names are trimmed, nonempty, at most 128 UTF-8 bytes and exclude control characters, commas, `@` and the reserved name `local`. The selection is fixed on creation. Remote inventories appear under `snapshot.nodes[]` with `name`, `sites` and `certificates`. Top-level inventory IDs and all website plan IDs refer to the local node. Remote IDs are independent. Local certificates list detected downstream node names in `replicas` when a remote `masterSslId` references the local ID. These certificates support observation only.

POST /api/v1/panels/{id} requires the latest `revision` and one action.

- `refresh` reads websites, certificate metadata and site domains. On failure it advances the revision and records the failed step and attempt time, retaining the last complete snapshot and its timestamp. A failed remote read uses `step@node` in `failedStep`. A missing remote master reference field also fails the read. Reload the list after an error. A complete refresh or key rotation is required before preview, confirmation, handoff or delivery can proceed.
- `preflight` takes a local `siteId` and uses only the stored connection. A current, complete inventory is required. It re-reads all configured nodes and compares the selected site, shared bindings and source with that revision, then checks the local panel version and applicable HTTPS settings. It does not update inventory, create a plan, probe TLS or enable writes. A changed scope or revision returns 409. An incomplete live inventory returns 422. The uncached 200 response contains only `siteId`, `revision`, `checked`, `panelVersion` (or `unknown`), `supportedVersion` and `issue`. The latter reports the first blocker (`unknown`, `version`, `site`, `source`, `external` or `https`). An empty issue means configuration compatibility only. Check shared consumers, auto-renewal and domain warnings in the same inventory revision.
- `rotate` requires a replacement `apiKey`. Only a successful read replaces the stored key and snapshot. The origin is immutable.
- `remove` deletes the local connection and inventory and returns 204. No panel resources are changed.

Successful refresh and rotation return the connection ID. Duplicate, unavailable or stale connections return 409. Input or panel read errors return 422 with a stable code. No panel response bodies, API keys or private keys are returned.

### 1Panel website plans

Migration 036 adds connection key generations and website plans. All actions are scoped to the signed-in user, including administrators. Existing plans and new connections default to read-only. Preview, confirmation and handoff do not authorize deployment.

GET /api/v1/panel-plans reads local data only and returns `certificates` (choices with `id`, `name`, `domains`) and `plans` (including stopped plans, excluding previews). Each plan includes `id`, `revision`, `panel`, `origin`, `siteId`, `mode`, `certificate`, `version`, `scope`, `state`, `reason`, `updated`, `verified`, `expires` and `stale`. Expiry applies to previews. The scope captures the selected site, other sites sharing the binding, original certificate metadata and optional target. The original fingerprint is computed from the public leaf. A stale record needs a new check. Stored results do not imply continuous monitoring.

POST /api/v1/panel-plans accepts `action` set to `preview`, a connection UUID in `panel`, numeric `siteId` and `mode` set to `observe`, `manual` or `follow`. Supply a managed certificate UUID in `certificate` only for manual or follow mode. Returns a ten-minute preview after a complete inventory read. Manual and follow require an independent running HTTPS site with concrete names on port 443, a ready source with known distribution and renewal settings, and a valid current leaf covering every HTTPS name. Pending issuance or renewal jobs block manual and follow plans. Follow also requires enabled automatic renewal in CertFlow.

POST /api/v1/panel-plans/{id} requires the latest `revision` and one action. Success returns the updated plan.

- `confirm` revalidates the preview and saves an observing or pending plan. Manual and follow require `acknowledge` set to true. One live plan per connection and website is allowed. Manual and follow additionally reserve the normalized panel origin and website ID across accounts. Different aliases for a server are not correlated.
- `check` rereads the scope, including when resuming a paused plan. Shared bindings, panel renewal or non-manual ownership, and mismatched versions remain pending with reason `shared`, `authority` or `version`. Only eligible manual and follow checks require `sameOrigin` set to true. These verify the panel host on public port 443 with each website SNI. Failure returns pending with reason `origin`. Success records `verified` or retains an existing acknowledgment.
- `handoff` requires a verified follow plan within ten minutes of verification and both `sameOrigin` and `acknowledge` set to true. Repeats inventory and TLS checks before recording `acknowledged`. The user attests to a single renewal authority. This records responsibility only.
- `pause` keeps the reservation and clears verification. `stop` releases it and retains the snapshot until connection removal. Neither contacts the panel. Stop all live plans before removing a connection or deleting the referenced certificate.

A changed scope or failed read during check or handoff returns a plan in `review` with reason `changed` or `read`. Stop and preview again. Expired previews, stale revisions, invalid transitions and conflicting reservations return 409. Invalid input, missing acknowledgments and unsupported previews return 422.

### 1Panel website delivery

Migration 037 adds `writable` (computed per connection and captured HTTPS configuration), `following` and `delivery` to the plan response. The control plane reads a comma-separated list of approved connection UUIDs from `CERTFLOW_1PANEL_WRITE_IDS`. There is no wildcard. On approved connections a fresh non-observation preview reads the per-site HTTPS settings from 1Panel v2.6.1 and pins them to the scope. The client requests `POST /api/v2/core/settings/search/base` and retains only a normalized `scope.panelVersion` or `unknown`. Only version 2.6.1 and verified site HTTPS settings enable delivery. Missing or unsupported settings leave the plan read-only. Recreate plans that predate version checks before attempting writes. HTTP aliases on port 80 also require certificate coverage because the panel can serve them on the default HTTPS listener.

POST /api/v1/panel-plans/{id} supports these additional actions with the current `revision` and `sameOrigin` set to true. All except `readback` also require `acknowledge` set to true and an approved connection. Requests contain no key material or operator-supplied destination addresses.

- `deploy` accepts a pending manual or follow plan requiring a separate binding. Rechecks the original scope, HTTPS settings, current certificate version, trusted chain, private key match and origin. Sends one site-specific manual import. An independent matching binding only needs a check.
- `enableFollow` rechecks an acknowledged follow plan before enabling future delivery. A minute-based worker considers only newer versions from successful renewal executions for the same certificate. A rollback, failed preflight or external edit requires review. A changed binding or incomplete inventory also moves a first deployment into review before any write. Pause and stop clear authorization. Enabling delivery again requires a fresh check and handoff.
- `restore` explicitly requests the previous binding from the latest applied delivery. Requires the prior asset to be unexpired and intact, the current panel scope unchanged, and the origin to serve the current or previous leaf. It posts the old ID without any private key. On verified restoration the plan is paused and must be stopped before a new preview.
- `readback` is available for an uncertain attempt or a restoration with reason `restore_failed`. It reads the panel and samples HTTPS without replaying a write. Readback never re-enables automatic delivery.

Each mutation commits an attempt before dispatch. The plan revision changes at reservation and again at completion. Refresh the list after any client timeout. A pending attempt blocks competing actions. After three minutes a stranded attempt becomes unconfirmed. The `delivery` receipt includes the action, previous scope, observed panel certificate ID, whether a success response arrived, result, check time and per-host origin and public TLS layers. A positive response alone does not establish successful activation. Applied and restored bindings require two consecutive full origin matches. During graceful reload the client may repeat origin sampling up to five rounds at 200 ms intervals while only the previous or intended leaf is observed. Public differences are separate from origin failures. A 200 response may report pending or review. Check state, reason and receipt. Failures use the existing certificate incident channel.

The upstream operation may rewrite panel-managed HTTPS directives and reload OpenResty. It has no conditional update token. Concurrent external writes between the final read and the panel update remain possible.
