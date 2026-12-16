# 本地开发与测试

## 开发环境

```bash
make setup
make db-up
make control-plane-run
```

另开终端：

```bash
make console-dev
```

本地配置位于 `.env`，由 `.env.example` 创建模板。生成开发用加密密钥：

```bash
make gen-key
```

## 质量检查

```bash
make control-plane-test
make control-plane-lint
make console-lint
make console-build
git diff --check
```

Control Plane 全量测试也可直接执行：

```bash
cd apps/control-plane
go test ./...
go vet ./...
```

## 跨目标续期回归

从仓库根运行 [TestCrossTargetRenewal](../../apps/control-plane/internal/httpapi/cross_target_test.go)。先将 `CERTFLOW_TEST_DATABASE_URL` 指向允许创建临时 schema 的隔离 PostgreSQL。指定支持 TLS 的本地可执行文件，测试自行创建临时配置、证书和回环监听器。

```bash
make nginx-pilot-build
export CERTFLOW_TEST_NGINX=/absolute/path/to/nginx
export CERTFLOW_TEST_NGINX_CLI="$PWD/apps/agent/certflow-nginx"
export CERTFLOW_TEST_OPENRESTY=/absolute/path/to/openresty
(cd apps/control-plane && go test -race -count=1 -v ./internal/httpapi -run '^TestCrossTargetRenewal$')
```

控制面使用真实调度器、任务执行器和证书存储。测试 CA 签署任务生成的 CSR，DNS、ACME、阿里云及 1Panel API 均由本地模拟服务处理。公网采样使用模拟结果。面板源站和独立 Nginx 可使用真实 TLS 握手。

| 场景 | 验收条件 |
| --- | --- |
| 首次签发与续期 | 首次由 ALB 上传，续期由边缘产品先上传。每个版本只创建一个 ACME 订单、只向同一云账号上传一次，ALB、CDN、DCDN、OSS 复用对应 CAS 证书 |
| 重复扫描与失败重试 | 连续扫描只生成一个续期任务。一个 ALB 监听器失败后，单独同步该监听器。其他站点不重复写入，手动站点不部署，暂停站点保持旧证书 |
| 本机网站 | 模拟 1Panel 更新绑定，复核源站握手和未选中网站。测试进程将同一版本的临时材料通过标准输入交给独立 Nginx 工具，核实新指纹且仅重载一次 |

未指定数据库时整项测试会跳过。未指定 OpenResty 时，面板源站复用 Nginx 可执行文件启动另一个独立实例。GitHub Actions 通过[准备脚本](../../.github/scripts/prepare-tls-tests.sh)在临时目录安装独立 Nginx 和 OpenResty 1.27.1.2，分别执行握手与恢复检查。两个 Nginx 变量都未设置时，跳过独立 Nginx 步骤。没有可用源站程序时，面板的握手结果也使用模拟数据。测试未启用远程 Agent 写入。

## 外部集成验证

真实 ACME、DNS、SSL 上传和 ALB 更新会修改外部资源。验证时应使用专用测试域名、Let's Encrypt staging、最小权限 RAM 凭证和非生产 ALB。

建议按以下顺序验证：

1. 创建并验证云凭证，确认 DNS Zone、RDS 或 ALB 发现接口可用。
2. 创建 DNS 账户并确认授权 Zone。
3. 创建 ACME 账户与测试证书，先使用手动 TXT 或 staging。
4. 验证证书版本、执行记录和 SSE 状态。
5. 再测试 SSL 上传和 ALB 监听器更新。

不要将真实 AccessKey、证书私钥、SMTP 密码或生产数据库连接串写进测试脚本、fixtures 或提交记录。
