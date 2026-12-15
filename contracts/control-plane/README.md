# Control Plane 契约

此目录用于保存 Console 与 Control Plane 之间的版本化 API 契约。引入 OpenAPI 后，规范文件命名为 `openapi.v1.yaml`，并由 CI 生成 Console 类型和客户端代码。

在契约落地前，现有 Next.js BFF 路由只代理 `/api/v1`，不得把控制面内部数据库模型作为跨应用契约。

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

GET /api/v1/workspace includes a nullable site `check` with mode, pending flag, checked/next times, expiry flag and the latest matching report. The report separates observed binding, ALB origin and public HTTPS. Address counts describe the current DNS sample. The first 32 unique addresses are eligible for verification. Only the managed fingerprint counts towards matched. An independently valid leaf is not a match. Once enabled, checks run after deployments and every six hours, with additional checks during propagation. A check cannot invoke a deployment or change a listener. Existing scheduled deployments retain their own behavior.
