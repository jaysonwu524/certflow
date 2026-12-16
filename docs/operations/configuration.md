# 配置与 Secret

CertFlow 从环境变量读取运行时基础配置。账号、SMTP 与个人 Webhook 等可运行时管理的配置保存在数据库中，并使用 `CERTFLOW_ENCRYPTION_KEY` 加密敏感字段。

## Control Plane 环境变量

| 变量 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `CERTFLOW_ADDR` | 否 | `:8080` | Go HTTP 服务监听地址。 |
| `DATABASE_URL` | 是 | 本地开发 URL | PostgreSQL 连接串，支持 `postgres://` 和 `postgresql://`。 |
| `CERTFLOW_ENCRYPTION_KEY` | 是 | 无 | Base64 编码的 32 字节密钥，用于加密数据库中的私钥和凭证。 |
| `CERTFLOW_ADMIN_EMAIL` | 首次启动 | `admin@localhost` | 数据库没有管理员时创建的首个管理员邮箱。 |
| `CERTFLOW_ADMIN_PASSWORD` | 首次启动 | `admin` | 数据库没有管理员时创建的首个管理员密码。 |
| `CERTFLOW_SESSION_TTL_HOURS` | 否 | `8` | 登录会话绝对有效期，范围 1-720 小时。 |
| `CERTFLOW_SESSION_IDLE_MINUTES` | 否 | `30` | 登录会话空闲超时，范围 1-1440 分钟。 |

`CERTFLOW_ADMIN_EMAIL` 与 `CERTFLOW_ADMIN_PASSWORD` 仅在数据库尚无管理员时生效。修改环境变量不会覆盖现有管理员密码。

## Compose 变量

自带 PostgreSQL 的生产 Compose 还需要：

| 变量 | 说明 |
| --- | --- |
| `CERTFLOW_CONTROL_PLANE_IMAGE` | Control Plane GHCR 镜像，例如 `ghcr.io/jaysonwu524/certflow-control-plane:latest`。 |
| `CERTFLOW_CONSOLE_IMAGE` | Console GHCR 镜像。 |
| `POSTGRES_DB` | 首次初始化时创建的数据库名。 |
| `POSTGRES_USER` | 首次初始化时创建的数据库用户。 |
| `POSTGRES_PASSWORD` | PostgreSQL 用户密码，必须使用高强度随机值。 |

外部 PostgreSQL 模式以 `DATABASE_URL` 为准。示例见 [部署文档](./deployment.md#使用阿里云-rds-postgresql)。

## 密钥要求

生成加密密钥：

```bash
openssl rand -base64 32
```

生产环境的加密密钥必须存放于部署平台 Secret、KMS 或 Vault；不应提交到 Git、镜像层、日志或 GitHub Actions 输出中。密钥更换会导致旧密文无法读取，必须先完成密钥轮换设计和恢复演练。

`.env`、`.env.production` 和私钥文件已被 `.gitignore` 忽略。模板文件只允许包含占位符。

## 审计与反向代理

- 所有已认证的写操作会记录操作者、资源、请求 ID、响应状态和连接来源 IP；请求体不会写入审计事件。
- 默认以 TCP 连接的 `RemoteAddr` 作为来源 IP，不信任客户端提交的 `X-Forwarded-For`，避免伪造审计来源。
- 在 Caddy、Nginx 或 Traefik 后部署时，请保留应用与代理之间的私有网络边界；如需代理真实客户端 IP，应在未来版本启用显式可信代理列表后再开放该能力。
- Prometheus 指标在 Control Plane 的 `/metrics` 提供且不要求业务登录。仅允许私网 Prometheus 或受限代理访问，绝不把 8080 或 `/metrics` 公开到公网；完整配置见[可观测性文档](./observability.md)。

## 运行时配置

- SMTP 由管理员在控制台“系统设置”配置，SMTP 密码只写入、不回显。
- 用户可在个人中心配置失败通知 Webhook；Webhook 仅允许公网 HTTPS 端点。
- 云凭证、DNS 账户和 ACME 账户在控制台中创建，私钥和 Secret 不回显。
- 所有密钥写入均使用与资源上下文绑定的加密认证数据保护；密文被替换到其他字段或资源后无法解密。

## 阿里云 CDN、DCDN 和 OSS 证书部署

在「设置 → 阿里云证书部署」或证书工作台的「CDN / OSS 部署」中创建计划。选择本人名下有效的阿里云凭证和已签发的托管证书。通配符证书可以覆盖一级子域名，部署时仍需指定具体主机名。CDN、DCDN 仅支持已启用 HTTPS、已生效且能返回唯一证书 ID 的加速域名。

### OSS 自定义域名

1. 在普通 Bucket 上完成自定义域名绑定并启用。选择 OSS，填写 Bucket 名和地域 ID（例如 `cn-shanghai`，无需 `oss-` 前缀），点击「读取自定义域名」。只读取指定 Bucket，域名列表不包含禁用、重复、泛域名、旧版 Upload 证书或其他不支持的绑定。
2. 选择证书覆盖的域名并预览。核对账号、Bucket、地域、域名和目标指纹。若域名前还有 CDN，公网可能展示 CDN 证书，需分别管理两处绑定。
3. **首次配置需单独确认。** OSS 在没有原证书 ID 时要求 `Force=true`。执行器写入前会重读绑定，但最后一次读取与写入之间的并发操作仍可能被覆盖。首次部署期间请避免在其他位置修改域名或证书。
4. 更换已有杭州 CAS 证书时，执行器提交 `PreviousCertId` 并设置 `Force=false`。计划检测到人工换证时停止后续切换。首次配置后跟随续期也采用条件更新。

### 所需云端操作

| 产品 | 预览与回读 | 确认后更新 |
| --- | --- | --- |
| CDN | `DescribeDomainCertificateInfo` | `SetCdnDomainSSLCertificate` |
| DCDN | `DescribeDcdnDomainCertificateInfo` | `SetDcdnDomainSSLCertificate` |
| OSS | `oss:ListCname`，返回所有者名称时还需 `oss:GetBucketInfo` | `oss:PutCname` |

OSS 会核对 Bucket 归属与当前账号，无法确认时拒绝部署。按阿里云 [ListCname](https://help.aliyun.com/zh/oss/developer-reference/listcname) 和 [PutCname](https://help.aliyun.com/zh/oss/developer-reference/putcname) 文档配置权限。绑定证书还需核对 `yundun-cert:DescribeCertificatePrivateKey`、`yundun-cert:DescribeSSLCertificatePublicKeyDetail`、`yundun-cert:CreateSSLCertificateWithName`。建议将 OSS 授权限于目标 Bucket。

预览还会通过 STS 的 `GetCallerIdentity` 核对账号。确认后，执行器复用该凭证和版本的证书中心资产，使用 `GetUserCertificateDetail` 核对已有 ID，必要时调用 `UploadUserCertificate`。仅使用杭州证书中心。域名证书更新只提交 CAS ID，不修改 DNS、ALB 监听器或其他域名。

- 预览有效期为 10 分钟。选择「续期后自动部署新版本」会授权后续新签发的版本更新到这个域名，默认只部署一次。首次上线前，请用非生产域名分别核对各产品的读取字段、证书可用性和实际生效时间。
- 同一云账号、产品和域名只允许一个未停止的计划。外部换证、版本回退、凭证变更等情况需要重新核对。CDN 和 DCDN 接口不支持条件更新，最后一次读取和更新之间仍可能发生并发改动。
- 更新回执不明确时只回读，不重复提交。约 15 分钟仍无法确认时转为「需重新核对」。公网结果仅表示抽查时解析到的地址，最多 32 个，超过 12 小时会提示过期。点击「重新验证」可只读复查，公网不一致不会触发重新上传或回滚。
- 停止计划会释放域名占用。正在执行的操作需等本次处理结束。停止不会撤回已提交的云请求，也不会恢复原证书或删除证书中心资产。重新配置前应先核实云端的实际证书。

## 1Panel 网站与证书只读清单

入口为「设置 → 服务器」。此功能读取 1Panel 管理的本机节点网站和证书，支持按网站、绑定域名和证书域名搜索。查看清单和计划只读取本地记录。添加、刷新、更换密钥以及下文的预览、确认、复查、交接操作会读取面板。

### 连接前核对

- 首版对照 1Panel v2.6.1 的网站和证书接口及[官方 API 文档](https://github.com/1Panel-dev/docs/blob/v2/docs/dev_manual/api_manual.md)适配。要求支持 HMAC-SHA256、`CurrentNode: local` 和下表中的读取操作。其他节点及只支持旧签名的版本尚未适配。上线前应在与目标版本一致的测试面板验证。
- 使用控制面已可访问、证书受信任的公网 HTTPS 地址，可带自定义端口。填写地址时省略登录路径，例如 `https://panel.example.org:9443`。不支持内网或回环地址、跳转、私有 CA 未受信任的证书。不要为此开放原本仅内网可用的面板。
- 依据面板版本配置 API 授权，限制来源为控制面出口 IP，核对授权期限和两端时间。尽可能仅授予所需读取权限。CertFlow 的只读约束不改变面板 API Key 本身的权限范围。

| 面板查询 | 用途 |
| --- | --- |
| `POST /api/v2/websites/search` | 分页读取网站、访问协议、运行状态及面板报告的证书域名不匹配提示 |
| `POST /api/v2/websites/ssl/search` | 分页读取证书、有效期、自动续签开关及关联网站 |
| `GET /api/v2/websites/domains/{websiteId}` | 核对单站域名、端口与 HTTPS 标记 |

### 数据与失败处理

- 1Panel 的证书列表响应可能附带敏感字段。控制面从公开证书计算 SHA-256 指纹，仅保存必要的元数据，不保存上游响应、网站私钥、证书正文或 DNS 账户配置。API Key 加密保存，不回显。更换 API Key 不会使面板上的旧密钥失效。
- 以网站 ID 和证书的关联记录核对共用范围，不按域名相似度推断。面板自动续签开关只描述读取时的设置，不能证明下次续签会成功，也不能证明访客已使用这张证书。
- 每页 50 条，每类最多 1000 条。单个请求超时 10 秒，整次读取 45 秒。单响应解压后限制 4 MiB，整次读取限制 32 MiB。超时、分页缺失、关联矛盾或超过限制时不保存部分结果。刷新失败时显示失败环节与上次完整读取时间。首次连接或更换密钥失败时不写入新密钥。
- 移除连接前须先停止全部计划。移除时一并删除该连接、密钥、清单、预览与已停止的计划。1Panel 的网站、证书及原续签配置保持不变。

### 1Panel 接管计划与续签责任

在「证书托管 → 1Panel 接管计划」或「设置 → 服务器 → 查看接管计划」进入。此阶段只记录计划与核验结果。**保存计划、确认交接均不会切换证书、修改续签设置或重载 OpenResty。** 现有续签和部署仍需照常维护。尚未提供定时巡检或公网访问结果验证。

1. 选择服务器和单个网站。仅观察支持按需检查绑定。手动部署计划核对一个目标版本。统一托管计划还要求目标证书已启用 CertFlow 自动续期。后两种计划都要求网站运行中、无父子站、所有 HTTPS 域名明确且使用 443，并由当前有效的目标证书覆盖。如有排队中、执行中或等待用户确认的签发或续期任务，须等任务结束后再预览。原证书必须就绪、可读取指纹与续签策略。跨节点同步、目录分发或脚本仅支持观察。
2. 预览有效期为 10 分钟。核对网站、共用网站、节点、原证书、目标版本和双方的续签状态。确认前会重新读取面板。共用证书可以保存待核验计划，不能确认交接。**不要关闭其他网站依赖的自动续签。** 独立绑定完成后需要重新预览。
3. 只有已经独立绑定同一版本、来源为手动导入且面板自动续签关闭，才可进行源站核验。仅当面板主机同时也是网站源站时勾选确认。CertFlow 连接面板主机的公网 443 端口，依次使用网站的 HTTPS 域名作为 SNI，核对证书信任链、域名及 SHA-256 指纹。任一地址未验证或解析地址超过 32 个都无法通过。若面板走代理或源站在其他主机，请保留待核验状态。
4. 统一托管计划在核验通过后 10 分钟内可单独确认交接，提交时会再次读取面板并核验源站。超时可重新复查。只有确认 CertFlow 是该站唯一续期来源时才记录交接，站点换证仍需另行安排。
5. 暂停保留网站占用，复查可恢复，统一托管需再次确认交接。复查发现绑定、密钥、续签策略或版本变化时，停止原计划并重新预览。停止释放占用，保留快照，不会恢复或删除任何面板证书。

相同面板地址和网站 ID 的手动或统一托管计划互斥。请统一使用一个面板地址，当前无法识别指向同一主机的其他别名。移除连接或删除目标证书前需停止相关计划。
