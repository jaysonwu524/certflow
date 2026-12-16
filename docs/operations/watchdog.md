# 独立停机监测

在独立于控制面的主机上运行 watchdog，确保控制面主机停机时仍可发出通知。通过私网访问控制面已有的 /readyz 和 /metrics。监测程序不需要数据库连接或控制台账户。

在 apps/control-plane 下执行 `go build -o certflow-watchdog ./cmd/watchdog`。在独立主机的进程管理器中设置以下环境变量并启动该程序。

| 变量 | 用途 |
|---|---|
| CERTFLOW_WATCH_URL | 控制面私网根地址 |
| CERTFLOW_WATCH_WEBHOOK | 单独的 HTTPS 告警接收地址，由部署环境提供 |

每 30 秒检查一次，单请求超时 5 秒。就绪失败、采集失败、心跳缺失或落后至少 120 秒视为异常。连续异常 3 分钟投递一次，连续正常两次后投递一次恢复。接收端应接受 JSON POST 并返回 2xx。非成功响应会在下一轮重试。进程重启会重置该进程的告警计时，建议配置进程自动重启。

示例消息

```json
{"topic":"certflow.availability","status":"failed","time":"2026-12-15T00:00:00Z"}
```

恢复消息的 status 为 recovered。外部接收端独立于站内通知，程序不向控制面回写接入状态。没有单独确认渠道时，管理界面显示「外部监测未确认」。上线前在非生产环境停掉控制面并复核接收记录。勿把 /metrics 暴露到公网。
