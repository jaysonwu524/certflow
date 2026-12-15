"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Chip,
  Form,
  Input,
  Label,
  Spinner,
  Switch,
  Tabs,
  TextField,
  toast,
} from "@heroui/react";
import { MessagesSquare, RefreshCw, Save, Send } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import { formatDateTime } from "@/lib/presentation";

const channels = [
  { id: "feishu", zh: "飞书", en: "Feishu", host: "open.feishu.cn" },
  { id: "dingtalk", zh: "钉钉", en: "DingTalk", host: "oapi.dingtalk.com" },
  { id: "wecom", zh: "企业微信", en: "WeCom", host: "qyapi.weixin.qq.com" },
] as const;
type Channel = (typeof channels)[number];
type Delivery = {
  id: number;
  status: "queued" | "running" | "succeeded" | "failed" | "cancelled";
  attempts: number;
  updatedAt: string;
  nextAt: string | null;
  topic: string;
  error: string;
};
type Bot = {
  provider: Channel["id"];
  enabled: boolean;
  signed: boolean;
  paused: boolean;
  renewals: boolean;
  revision: number;
  history: Delivery[];
};
const api = "/api/profile/bots";
const active = (d: Delivery) => d.status === "running" || d.status === "queued";

export default function ChatSettings() {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ["profile", "bots"],
    queryFn: ({ signal }) => apiRequest<{ data: Bot[] }>(api, { signal }),
    refetchInterval: (query) =>
      query.state.data?.data.some((bot) => bot.history.some(active)) ? 3000 : false,
    gcTime: 0,
  });

  return (
    <div className="settings-form flow-stack">
      <div className="flow-heading">
        <h2>
          <MessagesSquare size={18} />
          {zh ? "群机器人通知" : "Chat notifications"}
        </h2>
        <Button variant="tertiary" size="sm" isDisabled={isFetching} onPress={() => void refetch()}>
          <RefreshCw size={15} />
          {t("common.refresh")}
        </Button>
      </div>
      {isError && (
        <Alert status="danger" role="alert">
          <Alert.Content>
            {zh ? "读取群通知失败，请刷新。" : "Could not load notifications. Refresh to try again."}
          </Alert.Content>
        </Alert>
      )}
      {!data && isFetching && <Spinner size="sm" />}
      {data && (
        <Tabs>
          <Tabs.ListContainer>
            <Tabs.List aria-label={zh ? "通知平台" : "Chat platform"}>
              {channels.map((c) => (
                <Tabs.Tab id={c.id} key={c.id}>
                  {zh ? c.zh : c.en}
                  <Tabs.Indicator />
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs.ListContainer>
          {channels.map((c) => {
            const bot = data.data.find((item) => item.provider === c.id);
            return (
              <Tabs.Panel key={c.id} id={c.id} shouldForceMount className="pt-4 data-[inert]:hidden">
                <BotEditor key={bot?.revision ?? 0} channel={c} bot={bot} refresh={refetch} />
              </Tabs.Panel>
            );
          })}
        </Tabs>
      )}
    </div>
  );
}

function BotEditor({
  channel,
  bot,
  refresh,
}: {
  channel: Channel;
  bot?: Bot;
  refresh: () => Promise<unknown>;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [url, setURL] = useState("");
  const [secret, setSecret] = useState("");
  const [enabled, setEnabled] = useState(bot?.enabled ?? false);
  const [renewals, setRenewals] = useState(bot?.renewals ?? false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [testAfter, setTestAfter] = useState<number | null>(null);
  const recentTest =
    testAfter === null
      ? undefined
      : bot?.history.find((d) => d.topic === "notification.test" && d.id > testAfter);
  const changed =
    !!url.trim() ||
    !!secret.trim() ||
    enabled !== (bot?.enabled ?? false) ||
    renewals !== (bot?.renewals ?? false);
  const testing = bot?.history.some((d) => d.topic === "notification.test" && active(d));
  const signed = channel.id !== "wecom";

  async function submit(test: boolean) {
    if (pending) return;
    setPending(true);
    setError("");
    try {
      const target = { provider: channel.id, revision: bot?.revision ?? 0 };
      await apiRequest(api, {
        method: test ? "POST" : "PUT",
        body: test ? target : { ...target, enabled, renewals, url: url.trim(), secret: secret.trim() },
      });
      setURL("");
      setSecret("");
      if (test) setTestAfter(bot?.history[0]?.id ?? 0);
      else toast.success(zh ? "群通知设置已保存" : "Chat settings saved");
      await refresh();
    } catch (reason) {
      setError(
        reason instanceof ApiError
          ? reason.message
          : zh
            ? "操作失败，请重试。"
            : "Request failed. Please try again.",
      );
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="flow-stack">
      <Form
        className="flow-panel flow-stack"
        onSubmit={(event) => {
          event.preventDefault();
          void submit(false);
        }}
      >
        <div className="flow-heading">
          <h2>{zh ? channel.zh + "群机器人" : channel.en + " bot"}</h2>
          <Chip size="sm" color={bot?.paused ? "warning" : bot?.enabled ? "success" : "default"}>
            {!bot
              ? zh
                ? "未配置"
                : "Not set up"
              : bot.paused
                ? zh
                  ? "投递已暂停"
                  : "Paused"
                : bot.enabled
                  ? zh
                    ? "已启用"
                    : "Enabled"
                  : zh
                    ? "未启用"
                    : "Off"}
          </Chip>
        </div>
        {bot?.paused && (
          <Alert status="warning">
            <Alert.Content>
              {zh
                ? "自动投递因失败暂停。检查机器人设置并发送测试，平台接收成功后解除暂停。"
                : "Automatic delivery paused after a failure. Check settings and send a successful test to clear the pause."}
            </Alert.Content>
          </Alert>
        )}
        <TextField className="field" type="password" isRequired={!bot} isDisabled={pending}>
          <Label>{zh ? "机器人 Webhook 地址" : "Bot webhook URL"}</Label>
          <Input
            autoComplete="new-password"
            inputMode="url"
            placeholder={
              bot
                ? zh
                  ? "已保存，留空保留原地址"
                  : "Saved. Leave blank to keep"
                : "https://" + channel.host + "/…"
            }
            value={url}
            onChange={(e) => {
              setURL(e.target.value);
              if (!e.target.value.trim()) setSecret("");
            }}
          />
        </TextField>
        {signed && (
          <TextField className="field" type="password" isDisabled={pending || !url.trim()}>
            <Label>{zh ? "签名密钥（可选）" : "Signing key (optional)"}</Label>
            <Input
              autoComplete="new-password"
              placeholder={
                bot?.signed && !url.trim()
                  ? zh
                    ? "已配置签名"
                    : "Signing configured"
                  : zh
                    ? "仅在机器人开启加签时填写"
                    : "Only if signing is enabled"
              }
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
            />
          </TextField>
        )}
        <small>
          {zh ? "地址和密钥加密保存，不会回显。" : "Saved credentials are encrypted and never displayed."}
          {signed &&
            bot &&
            (zh
              ? " 更换地址时请重新填写密钥，留空将关闭加签。"
              : " Re-enter the key with a replacement URL or leave it blank to turn signing off.")}
        </small>
        <Switch isSelected={enabled} onChange={setEnabled} isDisabled={pending}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            {zh ? "启用自动通知" : "Enable automatic notifications"}
          </Switch.Content>
        </Switch>
        <small>
          {zh
            ? "发送临期、异常、恢复及接管复核提醒。消息可能包含证书名和网站名。"
            : "Send expiry, incident, recovery and takeover alerts. Messages may include certificate and site names."}
        </small>
        <Checkbox isSelected={renewals} onChange={setRenewals} isDisabled={pending || !enabled}>
          <Checkbox.Content>
            <Checkbox.Control>
              <Checkbox.Indicator />
            </Checkbox.Control>
            {zh ? "同时通知续期成功" : "Include successful renewals"}
          </Checkbox.Content>
        </Checkbox>
        {error && (
          <Alert role="alert" status="danger">
            <Alert.Content>{error}</Alert.Content>
          </Alert>
        )}
        <div className="form-actions flex-wrap">
          <Button
            type="button"
            variant="secondary"
            isDisabled={!bot || pending || changed || testing}
            onPress={() => void submit(true)}
          >
            <Send size={16} />
            {zh ? "发送测试" : "Send test"}
          </Button>
          <Button
            type="submit"
            variant="primary"
            isDisabled={!changed || pending || testing || (!bot && !url.trim())}
          >
            <Save size={16} />
            {zh ? "保存设置" : "Save"}
          </Button>
        </div>
        {recentTest && !changed ? (
          <Alert
            role="status"
            status={active(recentTest) ? "default" : recentTest.status === "succeeded" ? "success" : "danger"}
          >
            <Alert.Content>
              {active(recentTest)
                ? zh
                  ? "正在发送测试消息…"
                  : "Sending test message…"
                : recentTest.status === "succeeded"
                  ? zh
                    ? "平台已接收测试消息，请在群内确认。"
                    : "Test accepted. Check the chat for the message."
                  : zh
                    ? "测试未成功，请检查投递记录和机器人配置。"
                    : "Test unsuccessful. Check delivery history and bot settings."}
            </Alert.Content>
          </Alert>
        ) : (
          <small>
            {zh
              ? "保存后可向该群发送测试，无需开启自动通知。两次测试需间隔 30 秒。"
              : "Save first to test, even when automatic delivery is off. Wait 30 seconds between tests."}
          </small>
        )}
      </Form>
      <Card className="flow-panel">
        <h2>{zh ? "最近投递" : "Recent deliveries"}</h2>
        {!bot?.history.length ? (
          <small>{zh ? "暂无投递记录" : "No deliveries yet"}</small>
        ) : (
          bot.history.map((d) => <DeliveryRow key={d.id} delivery={d} />)
        )}
      </Card>
    </div>
  );
}

function DeliveryRow({ delivery: d }: { delivery: Delivery }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const statuses = zh
    ? { queued: "排队中", running: "发送中", succeeded: "平台已接收", failed: "失败", cancelled: "已取消" }
    : {
        queued: "Queued",
        running: "Sending",
        succeeded: "Accepted",
        failed: "Failed",
        cancelled: "Cancelled",
      };
  const topics: Record<string, string> = {
    "notification.test": zh ? "测试消息" : "Test message",
    "certificate.expiry": zh ? "到期提醒" : "Expiry",
    "certificate.incident": zh ? "证书与网站事件" : "Certificate or site incident",
    "certificate.status": zh ? "续期成功" : "Renewed",
    "monitor.incident": zh ? "监测事件" : "Monitoring incident",
    "takeover.review": zh ? "接管复核" : "Takeover review",
  };
  const reasons: Record<string, string> = zh
    ? {
        network: "网络连接失败",
        rate_limit: "平台限流",
        invalid_reply: "平台响应异常",
        unavailable: "平台暂不可用",
        configuration: "配置不可用",
      }
    : {
        network: "Connection failed",
        rate_limit: "Rate limited",
        invalid_reply: "Invalid response",
        unavailable: "Service unavailable",
        configuration: "Check configuration",
      };
  return (
    <div className="flow-row">
      <div>
        <strong>{topics[d.topic] ?? d.topic}</strong>
        <small>
          {formatDateTime(d.updatedAt, locale)} ·{" "}
          {zh ? "尝试 " + d.attempts + " 次" : "Attempts: " + d.attempts}
        </small>
        {d.error && (
          <small className="table-error">
            {reasons[d.error] ?? (zh ? "平台拒收 · " : "Rejected · ") + d.error}
          </small>
        )}
        {d.nextAt && d.attempts > 0 && (
          <small>
            {zh ? "下次重试 " : "Retry "}
            {formatDateTime(d.nextAt, locale)}
          </small>
        )}
      </div>
      <Chip
        size="sm"
        color={d.status === "failed" ? "danger" : d.status === "succeeded" ? "success" : "default"}
      >
        {statuses[d.status]}
      </Chip>
    </div>
  );
}
