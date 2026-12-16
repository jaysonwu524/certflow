# 只读 Agent 的 systemd 用户服务

适用于有 systemd 用户管理器、logind 和持久化主目录的非生产 Linux 主机。一个专用非特权账号对应一个站点。账号无需访问网站私钥、Docker 或 Nginx 配置。此服务只运行 [Agent v1](../../apps/agent/README.md)，不会执行换证工具。Compose 不会安装或启用它。

## 安装

先在构建机按[运行手册](../../apps/agent/README.md#构建和注册)构建匹配目标架构的程序。下面的命令以专用账号执行，从仓库根目录安装。已有身份时先停止旧进程，保留原身份文件，避免两个服务同时使用同一身份。

```sh
install -d -m 0700 "$HOME/.local/bin" "$HOME/.local/state/certflow-agent" "$HOME/.config/systemd/user"
install -m 0755 apps/agent/certflow-agent "$HOME/.local/bin/certflow-agent"
install -m 0644 deploy/systemd/certflow-agent.service "$HOME/.config/systemd/user/"
```

首次注册前，在控制台核准具体域名和本机端口。通过安全方式将一次性注册码保存至状态目录内的 `code.secret`，权限为 0600。替换下方示例地址。默认使用系统信任根校验控制台和本机站点。

```sh
cd "$HOME/.local/state/certflow-agent" || exit 1
"$HOME/.local/bin/certflow-agent" -state "$PWD/agent.json" \
  -origin https://console.example.org -host www.example.org -port 443 enroll < code.secret &&
  rm code.secret
```

确认控制台显示正确站点及指纹，身份文件 `agent.json` 为 0600。不要将身份内容写入服务定义或日志。以下命令在专用账号的 systemd 用户会话中执行。

```sh
systemctl --user daemon-reload
systemd-analyze --user verify "$HOME/.config/systemd/user/certflow-agent.service"
systemctl --user enable --now certflow-agent.service
systemctl --user show certflow-agent.service -p ActiveState -p MainPID -p NRestarts
```

若需要开机无人登录即启动，由主机管理员为专用账号启用 linger。将 `certflow-agent` 替换为实际账号名。此设置影响该账号的所有用户服务。

```sh
sudo loginctl enable-linger certflow-agent
loginctl show-user certflow-agent -p Linger
```

主机开机后由用户管理器的默认目标拉起服务。网络或站点晚于服务就绪时，Agent 每 30 秒自行重试。在控制台核对心跳并主动核验一次当前版本。进程异常退出后 systemd 等待 5 秒再启动，120 秒内最多启动 5 次。缺少身份文件时会跳过启动。达到启动限制时先检查身份权限和进程锁，修复后执行 `systemctl --user reset-failed certflow-agent.service` 并重新启动。

## 维护和退出

- 轮换前执行 `systemctl --user stop certflow-agent.service`，用同一身份运行 `"$HOME/.local/bin/certflow-agent" -state "$HOME/.local/state/certflow-agent/agent.json" rotate`。成功后执行 `systemctl --user start certflow-agent.service`，核对控制台身份版本及心跳。
- 暂停时使用 `stop`。下次用户管理器启动时，已启用的服务仍会自动启动。长期停止使用 `systemctl --user disable --now certflow-agent.service`。
- 退出托管时还要在控制台停用该身份，确认未完成核验已取消，按本地保留策略处理身份文件。若专用账号无其他服务需要常驻，管理员可执行 `sudo loginctl disable-linger certflow-agent`。

## 隔离验收

[GitHub Actions](../../.github/workflows/agent-service.yml) 使用临时 Ubuntu 运行器和随机创建的专用账号。在该账号的用户管理器首次启动前设置默认启动链接，再启用 linger。回环测试服务校验注册、原设备签名和 TLS 指纹，检查异常退出后的自动重启、主动停止和禁用。测试结束后清理账号与测试文件。脚本仅供一次性运行器使用。

同一工作流的 `reboot` 任务在 amd64 运行器上启动一台独立的 Ubuntu 24.04 虚拟机。镜像按 SHA-256 校验。虚拟机和测试接收端通过没有默认路由的专用网段通信。首次注册和签名轮询通过后，虚拟机执行完整重启。第二次启动不再注册或手动启动 Agent，测试站点改用另一张临时证书。只有启动 ID 已改变、原设备重新签名上报新指纹并且总共只注册一次，演练才通过。测试只重启一次性虚拟机，脚本不可用于已有主机。

[镜像演练](../../docs/operations/upgrade-v2.md#用已发布镜像做隔离演练) 另行验证真实控制台的离线、重连与撤销。独立物理主机、实际跨主机链路和真实站点仍需在获授权的测试环境验收。
