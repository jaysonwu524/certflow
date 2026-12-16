# CertFlow Agent · 本机 TLS 核验

只读试点。每个身份绑定一个具体域名和一个本机端口。Agent 使用该域名作为 SNI，在 `127.0.0.1` 上校验 TLS 1.2 及以上的证书链、有效期和主机名，回传叶证书 DER 的 SHA-256 指纹。控制面将结果与任务创建时选定的托管版本比较。

核验仅代表该主机对应监听器在检查时提供的证书。公网、CDN、ALB 和其他节点需要单独核对。运行账户无需读取网站密钥、访问 Docker 或控制 Web 服务。Agent 不监听端口，不执行远程命令，不签发或部署证书。Compose 默认不启动此程序。

[独立 Nginx 本机换证试点](cmd/certflow-nginx/README.md) 使用单独构建的命令行工具。此 Agent 不具备调用它的权限或接口。

## 构建和注册

1. 使用 Go 1.26 在仓库根执行 `make agent-build`。产物为 `apps/agent/certflow-agent`。交叉编译 Linux 时可用 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 make agent-build`，ARM 主机改用 `arm64`。
2. 将程序安装到测试主机的 PATH，使用专用非特权账户。确保本机时间同步、控制台 HTTPS 可信、站点在 IPv4 回环地址接受 TLS。控制面需要迁移 038。控制台或网关需支持 [Agent v1](../../contracts/agent/v1/README.md)。
3. 在「设置 → 服务器 → Linux Agent」选择「注册 Agent」，填入名称、具体域名和本机 TLS 端口。注册码仅显示一次，10 分钟内有效。核对控制台地址和目标后再注册。
4. 在该账户的工作目录执行 `install -d -m 0700 ./private`。使用安全的输入渠道将注册码写入仅该账户可读写的 `./private/code.secret`（0600）。避免出现在命令参数、历史记录、工单或日志中。替换下面的示例地址和目标。

```sh
certflow-agent -state ./private/agent.json -origin https://console.example.org \
  -host www.example.org -port 443 enroll < ./private/code.secret &&
  rm ./private/code.secret
```

5. 确认注册成功后执行 `certflow-agent -state ./private/agent.json run`。在控制台选取覆盖该域名的托管证书，点击「核验当前版本」，查看核验时间、回执和最近心跳的指纹。每轮间隔 30 秒，90 秒无心跳显示离线。控制台每 15 秒刷新，也可手动刷新。

## 操作与恢复

- `once` 轮询一次，领取到任务时会重新握手并回传。退出码 0 表示协议交互成功，可能没有任务。指纹是否相同以控制台结果为准。握手未通过时请检查监听地址、SNI、有效期和证书链。
- `rotate` 更换设备签名密钥。先停止 `run`，使用同一个 `-state` 执行，再重新启动。每个身份文件仅供一个进程使用。轮换响应丢失时保留文件，下一次 `rotate`、`once` 或 `run` 会继续确认新身份。
- 身份文件包含设备签名种子，须保留 0600 权限。不要复制到其他节点或提交到仓库。首次注册响应丢失可用原命令重试。换目标、换注册码或丢失身份文件时，在控制台停用旧身份，使用新的私有目录重新注册。
- 「停用 Agent」撤销身份并取消未完成的核验。仍需在本机停止进程并按本地策略清理身份文件。取消核验不会中断已发起的 TLS 握手，迟到的回执会被拒绝。
- 隔离测试可以在子命令前传入 `-ca ./test-roots.pem`。该选项同时替换控制台和站点的信任根，每次运行都需要传入。没有跳过证书校验的选项。

## 隔离回归

在仓库根运行 `make agent-lint agent-test agent-build`。为 `CERTFLOW_TEST_DATABASE_URL` 指定隔离 PostgreSQL 后，可运行以下集成测试。测试创建独立 schema，启动回环 HTTPS 服务，并调用编译好的 Agent。

```sh
export CERTFLOW_TEST_AGENT="$PWD/apps/agent/certflow-agent"
(cd apps/control-plane && go test -count=1 -v ./internal/httpapi -run '^TestAgentFlow$')
```

未配置数据库时集成测试会跳过。未提供可执行文件路径时只运行协议和存储部分。现有 Control Plane CI 会同时提供两者。
