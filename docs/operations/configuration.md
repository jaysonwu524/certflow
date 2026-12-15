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
