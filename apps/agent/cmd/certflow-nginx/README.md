# 独立 Nginx 换证 · 本机隔离试点

`certflow-nginx` 只管理一个独立的本机 Nginx 测试实例。它由本机操作员直接调用。现有 [Agent](../../README.md) 保持只读，无法调用本工具。控制台没有材料下发接口。请勿对生产、1Panel 管理的网站或已有其他续签程序的目录运行。

## 先运行隔离测试

在仓库根目录执行以下命令，将路径替换为支持 SSL 和 `-e stderr` 的 Nginx 可执行文件。测试使用临时 CA、临时目录和随机回环端口。无需系统服务和管理员权限。

```sh
make nginx-pilot-build
export CERTFLOW_TEST_NGINX=/absolute/path/to/nginx
export CERTFLOW_TEST_NGINX_CLI="$PWD/apps/agent/certflow-nginx"
(cd apps/agent && go test -race -count=1 -v ./cmd/certflow-nginx)
```

未设置第一个变量时会跳过真实 Nginx 用例。第二个变量用于测试编译好的命令行程序。GitHub Actions 的 Control Plane CI 会提供两者。

## 目标约束

使用专用非特权账户和本地文件系统。测试实例与工具共用同一个绝对前缀 `$PREFIX`。该目录、`logs`、`versions` 及每个版本目录为 0700。配置、证书、私钥等输入文件为 0600。只允许可信操作员维护整个目录、Nginx 程序和配置。配置检查只验证试点所需的固定指令，不能隔离不可信 Nginx 配置。

```text
$PREFIX/
  target.json
  nginx.conf
  ca.pem                     # 仅 localCA 为 true 时提供，替换系统信任根
  logs/
  versions/<旧叶证书指纹>/fullchain.pem
  versions/<旧叶证书指纹>/key.pem
  current -> versions/<旧叶证书指纹>
```

`target.json` 示例

```json
{"host":"app.example.org","port":8443,"nginx":"/absolute/path/to/nginx","localCA":true}
```

`nginx.conf` 示例。试点仅接受单个站点、固定 IPv4 回环监听器、单个具体域名和以下证书路径。配置不能包含 `include` 或 `load_module`。

```nginx
pid logs/nginx.pid;
error_log logs/error.log notice;
events { worker_connections 128; }
http {
  access_log off;
  client_body_temp_path logs/body;
  proxy_temp_path logs/proxy;
  fastcgi_temp_path logs/fastcgi;
  scgi_temp_path logs/scgi;
  uwsgi_temp_path logs/uwsgi;
  server {
    listen 127.0.0.1:8443 ssl;
    server_name app.example.org;
    ssl_certificate current/fullchain.pem;
    ssl_certificate_key current/key.pem;
  }
}
```

测试实例应已用同一程序和 `-p "$PREFIX/" -c nginx.conf -e stderr` 启动，且旧证书仍然有效。工具不会接管或启动系统 Nginx。避免在操作期间手动编辑文件或发出其他重载指令。目录锁只协调同一工具的并发调用。

## 换证

1. 执行 `apps/agent/certflow-nginx -prefix "$PREFIX" plan`。检查 `host`、`port`、当前 SHA-256 指纹 `from` 和配置摘要 `revision`。摘要包含目标定义、Nginx 配置和可选的本地 CA。当前握手、磁盘绑定及配置检查都须通过。
2. 确认目标叶证书 DER 的 SHA-256 指纹，使用 64 位小写十六进制。为本次操作生成唯一的 32 位小写十六进制请求 ID。重试相同操作沿用同一 ID 和参数。将完整 PEM 证书链和配对的未加密 PEM 私钥按顺序从标准输入提供，总计至多 1 MiB。保管好本地文件，避免把内容放入参数或日志。
3. 在下列示例中，`FROM` 和 `REVISION` 来自预览，`TO` 为核准的新指纹。

```sh
REQUEST=$(openssl rand -hex 16)
cat "$CHAIN_FILE" "$KEY_FILE" | apps/agent/certflow-nginx \
  -prefix "$PREFIX" -request "$REQUEST" -revision "$REVISION" \
  -from "$FROM" -to "$TO" apply
```

工具校验密钥配对、证书链、有效期、主机名和指纹。在私有临时目录中准备证书，用同目录的配置副本运行 `nginx -t`。检查失败时清理候选目录，保留原绑定。通过后发布不可覆盖的版本目录，复核基线，持久化操作记录，再原子替换 `current`。重载前再次检查配置。重载后用多次全新 TLS 握手核对叶证书。

## 结果与恢复

| JSON 状态 | 含义与处理 |
| --- | --- |
| `ready` / `verified` | 预览通过 / 已核实本机监听器提供目标证书。仅这两种情况退出码为 0 |
| `invalid_target` / `invalid_request` / `request_conflict` | 检查权限、配置、预览摘要和请求 ID |
| `invalid_material` / `config_failed` | 候选材料或配置检查未通过。修正后重新预览 |
| `busy` / `drift` | 目录正在使用、监听器不可用或实况与预期不符。检查进程和绑定 |
| `rolled_back` | 新版本未完成交付，已确认旧版本生效。再次部署需新请求 |
| `recovery_required` | 状态未确认，停止新任务。先核对目标、配置、监听器和 Nginx 日志，再执行恢复 |
| `no_pending_change` | 没有待恢复记录，可重新预览 |

中断后执行 `apps/agent/certflow-nginx -prefix "$PREFIX" recover`。若新版本已生效，恢复操作直接确认结果。未生效时恢复上一有效版本并复核。若曾开始回滚，恢复时继续回滚。配置已变更、原版本失效或无法核实结果时保留待恢复记录，需人工处理。请勿手动删除 `.certflow-pending.json` 或 `.certflow-done-*.json` 来绕过检查。

已完成请求重试时重新检查监听器，不重复切换或重载。工具保留成功发布的版本目录、回退材料和操作回执。试点未自动清理历史版本，需按本地密钥保留策略管理。只验证本机监听器，不证明公网、CDN 或其他节点的证书状态。
