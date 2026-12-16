package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

const localeChinese = "zh-CN"

// localizeErrors keeps error codes stable for API clients while translating
// their human-readable companion message at the HTTP boundary. Worker errors
// remain code-first in storage and are localized only when read by a user.
func localizeErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SSE must flush events progressively and cannot be buffered.
		if strings.HasSuffix(r.URL.Path, "/events") {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &localizedResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		recorder.flush(requestLocale(r))
	})
}

type localizedResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (w *localizedResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
}

func (w *localizedResponseWriter) Write(value []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(value)
}

func (w *localizedResponseWriter) flush(locale string) {
	body := w.body.Bytes()
	if w.status >= http.StatusBadRequest && strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		var payload map[string]any
		if json.Unmarshal(body, &payload) == nil {
			if code, ok := payload["code"].(string); ok {
				if message, ok := payload["message"].(string); ok {
					payload["message"] = localizedErrorMessage(locale, code, message)
					if encoded, err := json.Marshal(payload); err == nil {
						body = append(encoded, '\n')
					}
				}
			}
		}
	}
	w.Header().Set("Content-Language", locale)
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(body)
}

func requestLocale(r *http.Request) string {
	requested := strings.ToLower(strings.TrimSpace(r.Header.Get("X-CertFlow-Locale")))
	if requested == "" {
		requested = strings.ToLower(r.Header.Get("Accept-Language"))
	}
	if strings.HasPrefix(requested, "zh") {
		return localeChinese
	}
	return "en"
}

func localizedErrorMessage(locale, code, fallback string) string {
	if locale != localeChinese {
		return fallback
	}
	if message, ok := chineseErrorMessages[code]; ok {
		return message
	}
	switch {
	case strings.HasPrefix(code, "invalid_"):
		return "请求参数无效，请检查后重试"
	case strings.HasSuffix(code, "_not_found"):
		return "未找到请求的资源"
	case strings.HasSuffix(code, "_unavailable"):
		return "相关服务暂时不可用，请稍后重试"
	case strings.HasSuffix(code, "_create_failed"):
		return "创建失败，请稍后重试"
	case strings.HasSuffix(code, "_update_failed"):
		return "更新失败，请稍后重试"
	case strings.HasSuffix(code, "_delete_failed"):
		return "删除失败，请稍后重试"
	case strings.HasSuffix(code, "_verification_failed"):
		return "验证失败，请检查配置和权限"
	case strings.HasSuffix(code, "_queue_failed"):
		return "任务加入队列失败，请稍后重试"
	default:
		return "请求未能完成，请稍后重试"
	}
}

// The explicit entries cover security-sensitive and commonly actionable
// failures. The category fallback above ensures every API error has a usable
// Chinese rendering even when a new backend code is introduced.
var chineseErrorMessages = map[string]string{
	"agent_unavailable":                         "Agent 服务暂时不可用，请稍后重试。",
	"agent_input":                               "请检查服务器名称、具体网站域名和端口。",
	"agent_conflict":                            "请刷新 Agent 状态，核对证书覆盖范围及未完成的核验。",
	"agent_rejected":                            "Agent 身份或任务已失效。",
	"rollback_unavailable":                      "上一版本已失效、域名不匹配或当前版本已变更，请刷新后检查证书。",
	"takeover_recheck":                          "资料不完整、配置已变更或预览已过期，请重新读取监听器并核对计划",
	"takeover_occupied":                         "监听器已被占用或业务域名未被所有原证书覆盖",
	"takeover_discovery_GetCallerIdentity":      "无法核对阿里云账户，请检查 STS GetCallerIdentity 权限并重试",
	"takeover_discovery_ListLoadBalancers":      "无法完整读取负载均衡，请检查地域和 ALB ListLoadBalancers 权限并重试",
	"takeover_discovery_ListListeners":          "无法完整读取监听器，请检查 ALB ListListeners 权限并重新扫描",
	"takeover_discovery":                        "读取云资源失败，请核对账户、地域及 ALB 读取权限",
	"takeover_failed":                           "接管计划处理失败，请稍后重试",
	"certificate_name_exists":                   "证书名称已被使用，请更换名称",
	"request_conflict":                          "申请已提交，参数发生变化，请重新核对",
	"no_active_targets":                         "所有网站均已暂停或不可用",
	"site_check_unavailable":                    "请检查业务域名、关联状态和证书版本",
	"site_unavailable":                          "网站不可用或监听器已绑定证书，请检查网站配置或先解除原绑定",
	"manual_renewal":                            "手动 DNS 无法自动续期，请先配置自动 DNS",
	"invalid_site_hostname":                     "请填写 HTTPS 443 监听器对应的具体域名，或留空跳过验证",
	"authentication_required":                   "请先登录后再继续",
	"admin_required":                            "此操作需要管理员权限",
	"account_disabled":                          "该账户已被禁用",
	"account_locked":                            "该账户已被临时锁定，请稍后重试",
	"invalid_credentials":                       "邮箱或密码不正确",
	"invalid_email":                             "请输入有效的邮箱地址",
	"invalid_password":                          "密码不符合要求",
	"invalid_code":                              "验证码无效或已过期",
	"registration_failed":                       "该邮箱已注册",
	"verification_rate_limited":                 "请等待一分钟后再获取验证码",
	"invalid_smtp_settings":                     "请检查 SMTP 主机、端口、发件邮箱、加密方式和身份验证设置",
	"smtp_settings_save_failed":                 "邮件设置保存失败，请稍后重试",
	"smtp_not_configured":                       "管理员尚未配置邮件服务",
	"email_delivery_failed":                     "无法发送验证邮件",
	"refresh_token_missing":                     "登录状态已过期，请重新登录",
	"refresh_token_invalid":                     "登录状态无效，请重新登录",
	"database_unavailable":                      "数据库暂时不可用，请稍后重试",
	"internal_error":                            "服务器发生意外错误，请稍后重试",
	"invalid_json":                              "请求内容格式不正确",
	"resource_in_use":                           "该资源仍被有效配置引用，无法删除",
	"cloud_credential_immutable":                "AccessKey ID 和 Secret 不可修改，请删除后重新创建凭证",
	"cloud_credential_capability_missing":       "所选云凭证不具备此操作所需权限",
	"certificate_dns_zone_not_allowed":          "一个或多个域名不在 DNS 账户允许管理的 Zone 内",
	"certificate_configuration_unavailable":     "ACME 或 DNS 账户未启用或尚未通过验证",
	"certificate_issuance_in_progress":          "该证书已有签发或续期任务正在执行",
	"automation_run_in_progress":                "该自动化任务已有批次正在排队或执行",
	"automation_name_exists":                    "自动化任务名称已存在，请使用其他名称",
	"manual_challenge_not_found":                "未找到等待确认的手动 DNS 验证",
	"manual_challenge_not_waiting":              "手动 DNS 验证当前不等待确认",
	"panel_write_disabled":                      "连接只读或无法核对 HTTPS 设置，请确认配置后重新预览。",
	"panel_preflight":                           "请核对私钥配对、证书信任链、原证书和同机源站。本次未提交变更。",
	"panel_delivery_conflict":                   "计划、网站绑定或 HTTPS 配置已变化，或操作尚未完成。请刷新并核对回执。",
	"panel_plan_input":                          "请选择有效的网站、管理方式和托管证书。",
	"panel_plan_conflict":                       "计划已过期、网站已被占用或配置已改变。请刷新后重新预览。",
	"panel_plan_coverage":                       "请等待签发或续期完成，并选择覆盖全部 HTTPS 域名的有效证书。",
	"panel_plan_renew":                          "统一托管要求所选证书已开启 CertFlow 自动续期。",
	"panel_plan_site":                           "仅支持运行中、使用 HTTPS 443 的独立网站。缺少明确的域名或存在父子网站时仅可观察。",
	"panel_plan_source":                         "无法确认原证书指纹、来源、续签状态或共用范围，或面板正在签发。请先仅观察。",
	"panel_plan_external":                       "证书关联了节点同步、目录分发或脚本，当前仅可观察。",
	"panel_plan_ack":                            "请先确认原有续签责任和受影响的网站。",
	"panel_preflight_input":                     "请从最新清单中选择本机网站。",
	"panel_preflight_changed":                   "连接或网站绑定已变化，或上次刷新未完成。请先刷新网站与证书，再重新检查。",
	"panel_input":                               "请填写服务器名称、可验证的 HTTPS 面板地址和 API Key。地址仅包含域名或公网 IP 及端口。",
	"panel_unavailable":                         "暂时无法访问服务器配置，请稍后重试。",
	"panel_conflict":                            "该地址已添加、配置已变更或仍有接管计划。移除连接前请先停止计划。",
	"panel_sites":                               "网站列表读取失败，请核对公网 HTTPS 地址、面板版本、API 权限、时间和 IP 白名单。",
	"panel_certificates":                        "证书列表读取失败或分页不完整，请核对面板证书读取权限。",
	"panel_domains":                             "网站域名读取失败，请检查域名读取权限或稍后重试。",
	"panel_bindings":                            "网站与证书关联不一致，请刷新后重新核对。",
	"edge_unavailable":                          "暂时无法读取证书部署计划。",
	"edge_location":                             "请核对阿里云凭证、产品、地域 ID 和 Bucket 名称。",
	"oss_first_install":                         "请先确认 OSS 首次配置证书的覆盖风险。",
	"oss_read":                                  "请核对 ListCname 和 GetBucketInfo 权限、Bucket 归属、地域和自定义域名状态。仅支持未配置证书或已启用杭州 CAS 证书的域名。",
	"edge_input":                                "请选择有效证书和具体域名。",
	"edge_read":                                 "请核对域名读取权限、HTTPS 证书状态和证书地域。",
	"edge_coverage":                             "当前证书未覆盖该域名。",
	"edge_account":                              "请核对云凭证和 STS 读取权限。",
	"edge_conflict":                             "计划正在执行、已过期、配置有变更或域名已被占用，请刷新后重新核对。",
	"invalid_bot":                               "请检查平台、机器人地址与签名密钥。",
	"bots_unavailable":                          "群通知服务暂不可用，请稍后重试。",
	"bot_save_failed":                           "群通知配置保存失败。",
	"bot_changed":                               "配置已变更，请刷新后再保存。",
	"bot_test_conflict":                         "请刷新已保存的配置，两次测试需间隔 30 秒。",
	"webhook_not_configured":                    "请先填写并保存 Webhook 地址，再发送测试",
	"webhook_delivery_failed":                   "Webhook 测试投递失败",
	"notification_read_limit":                   "一次最多可更新 100 条通知",
	"aliyun_unavailable":                        "阿里云 API 暂时不可用，请稍后重试",
	"aliyun_name_duplicate":                     "阿里云已存在同名证书，请核对云端证书与当前版本的关联",
	"dns_provider_unavailable":                  "DNS 服务商操作失败，请稍后重试",
	"streaming_unsupported":                     "当前响应不支持实时事件流",
	"cloud_credential_unavailable":              "云凭证不可用，请先完成验证或启用凭证",
	"cloud_credential_invalid":                  "云凭证验证失败，请检查 AccessKey 和权限",
	"cloud_credential_not_found":                "未找到云凭证",
	"acme_account_not_found":                    "未找到 ACME 账户",
	"dns_account_not_found":                     "未找到 DNS 账户",
	"certificate_not_found":                     "未找到证书",
	"automation_not_found":                      "未找到自动化任务",
	"deployment_target_not_found":               "未找到 ALB 部署目标",
	"deployment_not_ready":                      "部署目标需要已启用，且证书必须已签发",
	"automation_queue_failed":                   "自动化任务加入队列失败，请稍后重试",
	"certificate_issue_queue_failed":            "证书签发任务加入队列失败，请稍后重试",
	"cloud_credential_verification_save_failed": "无法保存云凭证验证结果",
}
