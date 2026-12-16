"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Form,
  Input,
  Label,
  ListBox,
  Spinner,
  TextField,
} from "@heroui/react";
import { Plus, RefreshCw, Server } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";
import Link from "@/components/ui/app-link";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import { coversHost } from "@/lib/certificate-domains";
import { formatDateTime } from "@/lib/presentation";

type Agent = {
  id: string;
  name: string;
  host: string;
  port: number;
  generation: number;
  status: string;
  seen: string | null;
  observed: string;
  expires: string;
  check: null | {
    id: string;
    state: string;
    version: string;
    current: boolean;
    expected: string;
    observed: string;
    created: string;
    finished: string | null;
  };
};
type Certificate = { id: string; name: string; domains: string[] };
type Invite = { id: string; code: string; expires: string };
type Dialog =
  | { action: "invite" }
  | { action: "code"; invite: Invite; host: string; port: number }
  | { action: "cancel" | "disable"; agent: Agent };
const endpoint = "/api/agents";

export default function Agents() {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [dialog, setDialog] = useState<Dialog>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ["agents"],
    gcTime: 0,
    refetchInterval: 15000,
    queryFn: ({ signal }) =>
      apiRequest<{ agents: Agent[]; certificates: Certificate[] }>(endpoint, { signal }),
  });
  const records = data?.agents ?? [];
  const active = records.filter((a) => !["expired", "disabled"].includes(a.status));
  const archived = records.filter((a) => !active.includes(a));
  function open(d?: Dialog) {
    if (busy) return;
    setError("");
    setDialog(d);
  }
  async function run(body: Record<string, string | number>) {
    if (busy) return;
    setError("");
    setBusy(true);
    try {
      const result = await apiRequest<Invite | undefined>(endpoint, { method: "POST", body });
      if (result && body.action === "invite")
        setDialog({
          action: "code",
          invite: result,
          host: String(body.host).toLowerCase().replace(/\.$/, ""),
          port: Number(body.port),
        });
      else setDialog(undefined);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : zh ? "请求失败，请重试。" : "Request failed. Try again.");
    } finally {
      await refetch();
      setBusy(false);
    }
  }
  const warning = error && (
    <Alert status="danger" role="alert">
      <Alert.Content>{error}</Alert.Content>
    </Alert>
  );
  const add = (
    <Button variant="primary" isDisabled={busy || isError} onPress={() => open({ action: "invite" })}>
      <Plus size={16} />
      {zh ? "注册 Agent" : "Register agent"}
    </Button>
  );
  const row = (a: Agent) => (
    <AgentRow
      key={a.id}
      agent={a}
      choices={data?.certificates ?? []}
      busy={busy || isError}
      open={open}
      run={run}
    />
  );
  const titles = zh
    ? { invite: "注册 Linux Agent", code: "一次性注册码", disable: "停用 Agent", cancel: "取消核验" }
    : {
        invite: "Register Linux agent",
        code: "One-time enrollment code",
        disable: "Disable agent",
        cancel: "Cancel check",
      };
  return (
    <div className="flow-stack min-w-0 [overflow-wrap:anywhere]">
      <div className="flow-heading">
        <div>
          <Link href="/settings/servers">← {zh ? "服务器" : "Servers"}</Link>
          <h2 className="mt-2">Linux Agent · {active.length}</h2>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="ghost"
            isDisabled={busy || isFetching}
            onPress={() => {
              setError("");
              void refetch();
            }}
          >
            <RefreshCw size={16} />
            {zh ? "刷新状态" : "Refresh status"}
          </Button>
          {active.length > 0 && add}
        </div>
      </div>
      <p className="text-sm">
        {zh
          ? "只读试点。Agent 在服务器本机核对 TLS 证书，仅读取公开指纹，不传输网站私钥或重载服务。"
          : "Read-only pilot. The agent checks TLS locally and reports the public fingerprint. Site keys stay on the host and services keep running."}
      </p>
      {isError && (
        <Alert status="danger">
          <Alert.Content>
            {zh ? "无法加载 Agent，请刷新重试。" : "Unable to load agents. Refresh to retry."}
          </Alert.Content>
        </Alert>
      )}
      {!dialog && warning}
      {!data && isFetching && <Spinner />}
      {data && !active.length && (
        <Card className="flow-panel">
          <EmptyState className="gap-4 py-10">
            <Server size={32} />
            <h2>{zh ? "核对服务器实际提供的证书" : "Check the certificate served by your host"}</h2>
            <p className="text-sm">
              {zh
                ? "每个 Agent 仅核验一个已授权的域名和本机端口。"
                : "Each agent checks one approved hostname and local port."}
            </p>
            {add}
          </EmptyState>
        </Card>
      )}
      {active.map(row)}
      {!!archived.length && (
        <Expandable title={(zh ? "已停用或过期" : "Disabled or expired") + " · " + archived.length}>
          {archived.map(row)}
        </Expandable>
      )}
      {dialog && (
        <ResourceModal
          isOpen
          title={titles[dialog.action]}
          onOpenChange={(v) => {
            if (!v) open();
          }}
          footer={
            dialog.action === "code" ? (
              <Button onPress={() => open()}>{zh ? "完成" : "Done"}</Button>
            ) : (
              <>
                <ModalCancelButton onPress={() => open()} />
                {dialog.action === "invite" ? (
                  <Button type="submit" form="agent-form" isDisabled={busy}>
                    {zh ? "生成注册码" : "Create code"}
                  </Button>
                ) : (
                  <Button
                    variant="danger"
                    isDisabled={busy}
                    onPress={() =>
                      void run({
                        action: dialog.action,
                        id: dialog.agent.id,
                        check: dialog.action === "cancel" ? (dialog.agent.check?.id ?? "") : "",
                      })
                    }
                  >
                    {dialog.action === "disable"
                      ? zh
                        ? "确认停用"
                        : "Confirm disable"
                      : zh
                        ? "确认取消"
                        : "Confirm cancellation"}
                  </Button>
                )}
              </>
            )
          }
        >
          {dialog.action === "invite" ? (
            <Form
              className="flow-stack"
              id="agent-form"
              onSubmit={(event) => {
                event.preventDefault();
                const f = new FormData(event.currentTarget);
                void run({
                  action: "invite",
                  name: String(f.get("name")).trim(),
                  host: String(f.get("host")).trim(),
                  port: Number(f.get("port")),
                });
              }}
            >
              <TextField name="name" className="field" isRequired maxLength={40}>
                <Label>{zh ? "服务器名称" : "Server name"}</Label>
                <Input placeholder="web-01" />
              </TextField>
              <TextField name="host" className="field" isRequired maxLength={253}>
                <Label>{zh ? "网站域名" : "Site hostname"}</Label>
                <Input placeholder="www.example.org" autoCapitalize="none" spellCheck={false} />
              </TextField>
              <TextField
                name="port"
                className="field"
                isRequired
                defaultValue="443"
                validate={(v) =>
                  /^\d+$/.test(v) && Number(v) > 0 && Number(v) <= 65535
                    ? true
                    : zh
                      ? "请输入 1 到 65535 的端口"
                      : "Use port 1 to 65535"
                }
              >
                <Label>{zh ? "本机 TLS 端口" : "Local TLS port"}</Label>
                <Input inputMode="numeric" />
              </TextField>
              <small>
                {zh
                  ? "只允许连接 127.0.0.1，握手使用上方域名。更换目标需重新注册。"
                  : "Only 127.0.0.1 is used. TLS uses this hostname. Register again to change targets."}
              </small>
            </Form>
          ) : dialog.action === "code" ? (
            <div className="flow-stack [overflow-wrap:anywhere]">
              <Alert status="warning">
                <Alert.Content>
                  {zh
                    ? "注册码仅显示一次，请通过安全方式输入 Agent 的标准输入。有效期至"
                    : "Shown once. Supply this code securely on standard input. Expires"}{" "}
                  {formatDateTime(dialog.invite.expires, locale)}
                </Alert.Content>
              </Alert>
              <code className="select-all">{dialog.invite.code}</code>
              <small>
                {zh
                  ? "在服务器上创建权限为 0700 的 private 目录。将注册码存入权限为 0600 的 code.secret，注册成功后删除该文件，再启动 run。"
                  : "Create a private directory named private (0700). Save the code in code.secret (0600). Delete it after enrollment, then start run."}
              </small>
              <code>
                certflow-agent -state ./private/agent.json -origin{" "}
                {window.location.protocol === "https:"
                  ? window.location.origin
                  : "https://console.example.org"}{" "}
                -host {dialog.host} -port {dialog.port} enroll &lt; ./private/code.secret
              </code>
              <code>certflow-agent -state ./private/agent.json run</code>
            </div>
          ) : (
            <div className="flow-stack">
              <strong>
                {dialog.agent.name} · {dialog.agent.host}:{dialog.agent.port}
              </strong>
              <p>
                {dialog.action === "disable"
                  ? zh
                    ? "立即撤销身份并取消未完成的核验。重新接入需生成新的注册码。"
                    : "Revoke the identity and cancel outstanding checks. Reconnecting requires a new code."
                  : zh
                    ? "取消后，已领取任务的回执也不会被采纳。"
                    : "Results from an already claimed check will also be discarded."}
              </p>
            </div>
          )}
          {warning}
        </ResourceModal>
      )}
    </div>
  );
}

function AgentRow({
  agent: a,
  choices,
  busy,
  open,
  run,
}: {
  agent: Agent;
  choices: Certificate[];
  busy: boolean;
  open: (d: Dialog) => void;
  run: (body: Record<string, string>) => Promise<void>;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [selected, setSelected] = useState("");
  const matches = choices.filter((c) => coversHost(c.domains, a.host));
  const cert = matches.find((c) => c.id === selected) ?? (matches.length === 1 ? matches[0] : undefined);
  const labels: Record<string, string> = zh
    ? {
        online: "在线",
        offline: "离线",
        pending: "待注册",
        disabled: "已停用",
        expired: "已过期",
        queued: "等待领取",
        leased: "核验中",
        verified: "指纹一致",
        mismatch: "指纹不一致",
        unavailable: "握手未通过",
        cancelled: "已取消",
      }
    : {
        online: "Online",
        offline: "Offline",
        pending: "Awaiting enrollment",
        disabled: "Disabled",
        expired: "Expired",
        queued: "Queued",
        leased: "Checking",
        verified: "Match",
        mismatch: "Mismatch",
        unavailable: "TLS check failed",
        cancelled: "Cancelled",
      };
  const q = a.check;
  const pending = q && ["queued", "leased"].includes(q.state);
  const enabled = ["online", "offline"].includes(a.status);
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <div>
          <h2>{a.name}</h2>
          <small>
            {a.host}:{a.port}
          </small>
        </div>
        <Chip
          size="sm"
          color={a.status === "online" ? "success" : a.status === "offline" ? "warning" : "default"}
        >
          {labels[a.status]}
        </Chip>
      </div>
      {a.seen && (
        <small>
          {zh ? "最近心跳" : "Last heartbeat"} · {formatDateTime(a.seen, locale)} ·{" "}
          {zh ? "身份版本" : "Key generation"} {a.generation}
        </small>
      )}
      {a.status === "pending" && (
        <small>
          {zh ? "请在此时间前完成注册" : "Enroll before"} {formatDateTime(a.expires, locale)}
        </small>
      )}
      {a.status === "offline" && (
        <small>
          {zh
            ? "超过 90 秒未收到心跳。核验最多排队 24 小时。"
            : "No heartbeat for 90 seconds. Checks can queue for 24 hours."}
        </small>
      )}
      {q && (
        <div className="flow-row">
          <div>
            <strong>
              {zh ? "最近核验" : "Latest check"} · {labels[q.state]}
            </strong>
            <small>{formatDateTime(q.finished ?? q.created, locale)}</small>
            {!q.current && (
              <small className="text-warning">
                {zh
                  ? "目标版本已变更或失效，请重新核验当前证书。"
                  : "This version has changed or is no longer valid. Check the current certificate again."}
              </small>
            )}
          </div>
          {pending && (
            <Button
              size="sm"
              variant="secondary"
              isDisabled={busy}
              onPress={() => open({ action: "cancel", agent: a })}
            >
              {zh ? "取消核验" : "Cancel check"}
            </Button>
          )}
        </div>
      )}
      {(q || a.seen) && (
        <Expandable title={zh ? "查看 SHA-256 指纹" : "View SHA-256 fingerprints"}>
          <div className="flow-stack">
            {q && (
              <>
                <small>
                  {zh ? "核验目标版本" : "Checked version"} · {q.version}
                </small>
                <code>{q.expected}</code>
                <small>{zh ? "核验回执" : "Check result"}</small>
                <code>{q.observed || "—"}</code>
              </>
            )}
            <small>{zh ? "最近心跳" : "Last heartbeat"}</small>
            <code>{a.observed || "—"}</code>
          </div>
        </Expandable>
      )}
      {enabled &&
        !pending &&
        (matches.length ? (
          <div className="flow-stack">
            <SelectField
              label={zh ? "托管证书" : "Managed certificate"}
              value={cert?.id}
              onChange={setSelected}
              isDisabled={busy}
              placeholder={zh ? "选择要核对的证书" : "Select a certificate"}
            >
              {matches.map((c) => (
                <ListBox.Item key={c.id} id={c.id} textValue={c.name}>
                  {c.name}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </SelectField>
            <Button
              className="self-start"
              isDisabled={busy || !cert}
              onPress={() => {
                if (cert)
                  void run({ action: "check", id: a.id, certificate: cert.id, request: crypto.randomUUID() });
              }}
            >
              {zh ? "核验当前版本" : "Check current version"}
            </Button>
          </div>
        ) : (
          <small>
            {zh ? "没有覆盖此域名的有效托管证书。" : "No valid managed certificate covers this hostname."}
          </small>
        ))}
      {(enabled || a.status === "pending") && (
        <Button
          className="self-start"
          size="sm"
          variant="ghost"
          isDisabled={busy}
          onPress={() => open({ action: "disable", agent: a })}
        >
          {zh ? "停用 Agent" : "Disable agent"}
        </Button>
      )}
    </Card>
  );
}
