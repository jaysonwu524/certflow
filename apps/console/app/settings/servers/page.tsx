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
  SearchField,
  Spinner,
  Tabs,
  TextField,
} from "@heroui/react";
import { Plus, RefreshCw, Server } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import { SelectField } from "@/components/ui/select-field";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import { formatDate, formatDateTime } from "@/lib/presentation";
import Link from "@/components/ui/app-link";
import { SitePreflight } from "./site-preflight";
import { LegacySiteCheck } from "./legacy-site-check";
import type { Certificate, Panel } from "@/lib/panel";

type Action = "create" | "rotate" | "remove" | "refresh";
type Dialog = { action: "create" } | { action: "rotate" | "remove"; target: Panel };
const api = "/api/panels";

export default function Servers() {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [selected, setSelected] = useState("");
  const [dialog, setDialog] = useState<Dialog>();
  const [pending, setPending] = useState<Action>();
  const [error, setError] = useState("");
  const { data, isError, isFetching, refetch } = useQuery({
    queryKey: ["panels"],
    gcTime: 0,
    queryFn: ({ signal }) => apiRequest<{ panels: Panel[] }>(api, { signal }),
  });
  const panels = data?.panels ?? [];
  const panel = panels.find((p) => p.id === selected) ?? panels[0];
  function open(next?: Dialog) {
    if (pending) return;
    setError("");
    setDialog(next);
  }
  async function run(action: Action, target?: Panel, form?: FormData) {
    if (pending) return;
    setPending(action);
    setError("");
    try {
      const fields = form ? Object.fromEntries(form) : {};
      const nodes = String(fields.nodes ?? "")
        .split(/[,，]/)
        .map((name) => name.trim())
        .filter(Boolean);
      const result = await apiRequest<{ id: string } | undefined>(target ? api + "/" + target.id : api, {
        method: "POST",
        body: {
          action,
          revision: target?.revision,
          ...fields,
          nodes: action === "create" ? nodes : undefined,
        },
      });
      setDialog(undefined);
      setSelected(result?.id ?? "");
      await refetch();
    } catch (e) {
      setError(
        e instanceof ApiError ? e.message : zh ? "操作失败，请重试。" : "Operation failed. Please retry.",
      );
      if (action === "refresh" || (e instanceof ApiError && e.status === 409)) {
        if (e instanceof ApiError && e.status === 409) setDialog(undefined);
        await refetch();
      }
    } finally {
      setPending(undefined);
    }
  }
  const warning = error && (
    <Alert status="danger" role="alert">
      <Alert.Content>{error}</Alert.Content>
    </Alert>
  );
  const add = (
    <Button variant="primary" isDisabled={!!pending || isError} onPress={() => open({ action: "create" })}>
      <Plus size={16} />
      {zh ? "添加服务器" : "Add server"}
    </Button>
  );
  const busy = !!pending;
  const title =
    dialog?.action === "create"
      ? zh
        ? "连接 1Panel"
        : "Connect to 1Panel"
      : dialog?.action === "rotate"
        ? zh
          ? "更换 API Key"
          : "Replace API key"
        : zh
          ? "移除连接"
          : "Remove connection";
  const [step, failedNode] = (panel?.failedStep ?? "").split("@");
  const steps: Record<string, string> = zh
    ? { sites: "网站列表", certificates: "证书列表", domains: "网站域名", bindings: "证书关联" }
    : { sites: "websites", certificates: "certificates", domains: "domains", bindings: "certificate links" };
  return (
    <div className="flow-stack min-w-0 [overflow-wrap:anywhere]">
      <div className="flow-heading">
        <div>
          <Link href="/settings">← {zh ? "设置" : "Settings"}</Link>
          <h2 className="mt-2">
            {zh ? "服务器" : "Servers"} · {panels.length}
          </h2>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Link href="/settings/agents">Linux Agent</Link>
          <LegacySiteCheck />
          {panel && add}
        </div>
      </div>
      {isError && (
        <Alert status="danger" role="alert">
          <Alert.Content>
            {zh ? "服务器列表加载失败。" : "Cannot load server list."}
            <Button size="sm" variant="ghost" isDisabled={isFetching} onPress={() => void refetch()}>
              {zh ? "重试" : "Try again"}
            </Button>
          </Alert.Content>
        </Alert>
      )}
      {!data && isFetching && <Spinner />}
      {!dialog && warning}
      {data && !panel && (
        <Card className="flow-panel">
          <EmptyState className="gap-4 py-10">
            <Server size={32} />
            <h2>{zh ? "接入 1Panel v2 网站" : "Connect 1Panel v2 websites"}</h2>
            <p className="text-sm">
              {zh
                ? "查看网站绑定、证书有效期和自动续签状态。现有网站配置保持不变。"
                : "Check bindings, expiry and renewal status. Website settings stay unchanged."}
            </p>
            {add}
          </EmptyState>
        </Card>
      )}
      {panel && (
        <>
          {panels.length > 1 && (
            <SelectField
              label={zh ? "选择服务器" : "Select server"}
              value={panel.id}
              isDisabled={busy}
              onChange={(v) => {
                setSelected(v);
                setError("");
              }}
            >
              {panels.map((p) => (
                <ListBox.Item key={p.id} id={p.id} textValue={p.name + " · " + p.origin}>
                  {p.name} · {p.origin}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </SelectField>
          )}
          <Card className="flow-panel flow-stack">
            <div className="flow-heading">
              <div className="min-w-0">
                <h2 className="flex items-center gap-2">
                  <Server className="shrink-0" size={18} />
                  {panel.name}
                </h2>
                <small>1Panel v2 · {panel.origin}</small>
              </div>
              <Chip size="sm" color={panel.failedStep ? "warning" : "success"}>
                {panel.failedStep ? (zh ? "刷新失败" : "Refresh failed") : zh ? "已读取" : "Snapshot saved"}
              </Chip>
            </div>
            {panel.failedStep && (
              <Alert status="warning">
                <Alert.Content>
                  {zh
                    ? "上次读取失败，以下保留上次完整数据。"
                    : "Refresh failed. Showing the last complete snapshot."}{" "}
                  {failedNode || (zh ? "本机节点" : "Local node")} · {steps[step]} ·{" "}
                  {formatDateTime(panel.attempted, locale)}
                </Alert.Content>
              </Alert>
            )}
            <small>
              {zh ? "清单只读 · 最近完整读取" : "Read only · Last complete check"}{" "}
              {formatDateTime(panel.checked, locale)}
              <br />
              {zh ? "连接 ID" : "Connection ID"} · <code>{panel.id}</code>
              <br />
              {zh
                ? "按需刷新面板配置，不触发续签、部署或重载。公网生效情况尚未验证。"
                : "On-demand panel data only. No renewal, deployment or reload. Public HTTPS has not been verified."}
            </small>
            <div className="flex gap-2 flex-wrap">
              <Link className="self-center text-sm" href={"/workspace/panels?panel=" + panel.id}>
                {zh ? "接管计划" : "Website plans"}
              </Link>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={busy || isError}
                onPress={() => void run("refresh", panel)}
              >
                {pending === "refresh" ? <Spinner size="sm" /> : <RefreshCw size={14} />}
                {zh ? "刷新网站与证书" : "Refresh inventory"}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                isDisabled={busy || isError}
                onPress={() => open({ action: "rotate", target: panel })}
              >
                {zh ? "更换 API Key" : "Replace API key"}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                isDisabled={busy || isError}
                onPress={() => open({ action: "remove", target: panel })}
              >
                {zh ? "移除连接" : "Remove connection"}
              </Button>
            </div>
          </Card>
          <Inventory key={panel.id} panel={panel} disabled={busy || isError || !!panel.failedStep} />
        </>
      )}
      {dialog && (
        <ResourceModal
          isOpen
          title={title}
          onOpenChange={(v) => {
            if (!v) open();
          }}
          footer={
            <>
              <ModalCancelButton onPress={() => open()} />
              <Button
                form="panel-form"
                type="submit"
                variant={dialog.action === "remove" ? "danger" : "primary"}
                isDisabled={busy}
              >
                {busy && <Spinner size="sm" />}
                {dialog.action === "remove"
                  ? zh
                    ? "确认移除"
                    : "Confirm removal"
                  : zh
                    ? "验证并保存"
                    : "Verify and save"}
              </Button>
            </>
          }
        >
          <Form
            id="panel-form"
            className="flow-stack"
            onSubmit={(event) => {
              event.preventDefault();
              void run(
                dialog.action,
                dialog.action === "create" ? undefined : dialog.target,
                new FormData(event.currentTarget),
              );
            }}
          >
            {dialog.action === "create" ? (
              <>
                <TextField isDisabled={busy} className="field" isRequired name="name" maxLength={40}>
                  <Label>{zh ? "服务器名称" : "Server name"}</Label>
                  <Input placeholder={zh ? "例如，官网服务器" : "e.g. Website server"} />
                </TextField>
                <TextField isDisabled={busy} className="field" isRequired type="url" name="origin">
                  <Label>{zh ? "面板地址" : "Panel origin"}</Label>
                  <Input
                    placeholder="https://panel.example.org:9443"
                    autoCapitalize="none"
                    autoComplete="off"
                    spellCheck={false}
                  />
                </TextField>
                <small>
                  {zh
                    ? "仅支持公网 HTTPS 地址和受信任的证书。可填写端口，省略登录路径。"
                    : "Use a public HTTPS origin with a trusted certificate. Include the port and omit the login path."}
                </small>
                <TextField isDisabled={busy} className="field" name="nodes" maxLength={1024}>
                  <Label>{zh ? "额外只读节点（选填）" : "Additional read-only nodes (optional)"}</Label>
                  <Input
                    placeholder={zh ? "例如，杭州一号, 上海二号" : "e.g. east-1, east-2"}
                    autoComplete="off"
                    spellCheck={false}
                  />
                </TextField>
                <small>
                  {zh
                    ? "本机节点已包含。如使用多节点面板，可按面板名称填写最多 8 个节点，用逗号分隔。所有节点均读取成功后才会更新清单。"
                    : "Local is included. Enter up to 8 panel node names separated by commas. All nodes must respond before the inventory updates."}
                </small>
              </>
            ) : (
              <p className="[overflow-wrap:anywhere]">
                {dialog.target.name} · {dialog.target.origin}
              </p>
            )}
            {dialog.action === "remove" ? (
              <Alert status="warning">
                <Alert.Content>
                  {zh
                    ? "将删除 CertFlow 保存的连接、密钥、网站清单和已停止的计划。1Panel 上的网站、证书和续签设置保持不变。"
                    : "Deletes the saved connection, key, inventory and stopped plans in CertFlow. Websites, certificates and renewal settings on 1Panel stay unchanged."}
                </Alert.Content>
              </Alert>
            ) : (
              <>
                <TextField
                  isDisabled={busy}
                  className="field"
                  isRequired
                  type="password"
                  name="apiKey"
                  maxLength={512}
                >
                  <Label>API Key</Label>
                  <Input autoComplete="new-password" spellCheck={false} />
                </TextField>
                <small>
                  {zh
                    ? "连接支持 HMAC-SHA256 的 1Panel v2 本机节点。请允许 CertFlow 的出口 IP，并授权读取网站、域名和证书。读取成功后加密保存 API Key。"
                    : "Use a 1Panel v2 local node with HMAC-SHA256. Allow the CertFlow outbound IP and access to websites, domains and certificates. The key is encrypted after a successful read."}
                </small>
              </>
            )}
            {warning}
          </Form>
        </ResourceModal>
      )}
    </div>
  );
}

function Inventory({ panel, disabled }: { panel: Panel; disabled: boolean }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(15);
  const term = query.trim().toLowerCase();
  const matches = (names: string[]) => names.some((name) => name.toLowerCase().includes(term));
  const bySite = new Map<number, Certificate>();
  const [node, setNode] = useState("local");
  const remote = panel.snapshot.nodes ?? [];
  const selected = remote.find((item) => item.name === node);
  const { sites, certificates } = selected ?? panel.snapshot;
  for (const cert of certificates) {
    for (const site of cert.websites) bySite.set(site.id, cert);
  }
  const siteMatches = new Set(
    sites
      .filter((site) => matches([site.primaryDomain, ...site.domains.map((d) => d.domain)]))
      .map((site) => site.id),
  );
  const certMatches = new Set(
    certificates.filter((cert) => matches([cert.primaryDomain, cert.domains])).map((cert) => cert.id),
  );
  const filteredSites = sites.filter((site) => {
    const cert = bySite.get(site.id);
    return siteMatches.has(site.id) || (cert && certMatches.has(cert.id));
  });
  const filteredCerts = certificates.filter(
    (cert) => certMatches.has(cert.id) || cert.websites.some((site) => siteMatches.has(site.id)),
  );
  function info(cert: Certificate) {
    const expired = cert.expireDate && Date.parse(cert.expireDate) <= Date.parse(panel.checked);
    return (
      <>
        <small>
          {zh ? "到期" : "Expires"} ·{" "}
          {cert.expireDate ? formatDate(cert.expireDate, locale) : zh ? "未知" : "Unknown"}{" "}
          {expired && (
            <Chip size="sm" color="danger">
              {zh ? "已过期" : "Expired"}
            </Chip>
          )}
        </small>
        {!!cert.replicas?.length && (
          <small>
            {zh ? "仍引用此证书的节点" : "Nodes referencing this certificate"} · {cert.replicas.join(" · ")}
          </small>
        )}
        <small>
          {zh ? "面板自动续签" : "Panel auto-renewal"} ·{" "}
          {cert.autoRenew == null
            ? zh
              ? "未知"
              : "Unknown"
            : cert.autoRenew
              ? zh
                ? "已开启"
                : "On"
              : zh
                ? "已关闭"
                : "Off"}
        </small>
      </>
    );
  }
  function more(count: number) {
    if (!count)
      return (
        <EmptyState className="py-8">
          {term ? (zh ? "没有匹配的结果" : "No matches") : zh ? "暂无记录" : "No records"}
        </EmptyState>
      );
    if (count > limit)
      return (
        <Button variant="secondary" size="sm" onPress={() => setLimit((n) => n + 15)}>
          {zh ? "显示更多" : "Show more"} · {count - limit}
        </Button>
      );
  }
  return (
    <Card className="flow-panel flow-stack">
      {remote.length > 0 && (
        <SelectField
          label={zh ? "清单节点" : "Inventory node"}
          value={selected?.name ?? "local"}
          onChange={(v) => {
            setNode(v);
            setQuery("");
            setLimit(15);
          }}
        >
          <ListBox.Item id="local" textValue={zh ? "本机节点" : "Local node"}>
            {zh ? "本机节点" : "Local node"}
            <ListBox.ItemIndicator />
          </ListBox.Item>
          {remote.map(({ name }) => (
            <ListBox.Item key={name} id={name} textValue={name}>
              {name}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </SelectField>
      )}
      <small>
        {selected
          ? zh
            ? "远程节点仅供查看。接管与部署只支持本机节点。"
            : "Remote nodes are read-only. Plans and delivery are local only."
          : zh
            ? "本机节点"
            : "Local node"}
      </small>
      <SearchField
        fullWidth
        aria-label={zh ? "搜索域名" : "Search domains"}
        value={query}
        onChange={(v) => {
          setQuery(v);
          setLimit(15);
        }}
      >
        <SearchField.Group>
          <SearchField.SearchIcon />
          <SearchField.Input placeholder={zh ? "搜索网站或证书域名" : "Search site or certificate domains"} />
          <SearchField.ClearButton />
        </SearchField.Group>
      </SearchField>
      <Tabs onSelectionChange={() => setLimit(15)}>
        <Tabs.ListContainer>
          <Tabs.List aria-label={zh ? "服务器资源" : "Server resources"}>
            <Tabs.Tab id="sites">
              {zh ? "网站" : "Sites"} · {filteredSites.length}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="certs">
              {zh ? "证书" : "Certificates"} · {filteredCerts.length}
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>
        <Tabs.Panel id="sites">
          {filteredSites.slice(0, limit).map((site) => {
            const cert = bySite.get(site.id);
            return (
              <article className="flow-row" key={site.id}>
                <div>
                  <div className="flow-heading">
                    <strong>{site.primaryDomain}</strong>
                    <Chip size="sm">{site.protocol.toUpperCase()}</Chip>
                  </div>
                  {site.status && (
                    <small>
                      {zh ? "网站状态" : "Site status"} ·{" "}
                      {site.status === "Running" ? (zh ? "运行中" : "Running") : site.status}
                    </small>
                  )}
                  {site.domains.map((d, i) => (
                    <small key={i}>
                      {d.domain} · {d.port} {d.ssl ? "HTTPS" : "HTTP"}
                    </small>
                  ))}
                  {site.sslDomainMismatch && (
                    <small className="table-error">
                      {zh ? "面板提示证书与域名不匹配" : "Panel reports a hostname mismatch"}
                    </small>
                  )}
                  {cert ? (
                    <>
                      <small>
                        {zh ? "关联证书" : "Certificate"} #{cert.id} · {cert.primaryDomain} ·{" "}
                        {zh ? "关联网站" : "Sites"} {cert.websites.length}
                      </small>
                      {info(cert)}
                    </>
                  ) : (
                    <small>{zh ? "未确认关联证书" : "No confirmed certificate mapping"}</small>
                  )}
                </div>
                {!selected && (
                  <section className="flex flex-wrap items-center gap-3">
                    <SitePreflight
                      key={panel.revision}
                      panel={panel}
                      site={site}
                      cert={cert}
                      disabled={disabled}
                    />
                    <Link href={"/workspace/panels?panel=" + panel.id + "&site=" + site.id}>
                      {zh ? "查看接管计划" : "Review website plan"}
                    </Link>
                  </section>
                )}
              </article>
            );
          })}
          {more(filteredSites.length)}
        </Tabs.Panel>
        <Tabs.Panel id="certs">
          {filteredCerts.slice(0, limit).map((cert) => (
            <article className="flow-row" key={cert.id}>
              <div>
                <div className="flow-heading">
                  <strong>
                    {cert.primaryDomain} · #{cert.id}
                  </strong>
                  {cert.provider && (
                    <Chip size="sm">
                      {cert.provider === "dnsAccount" ? (zh ? "DNS 账户" : "DNS account") : cert.provider}
                    </Chip>
                  )}
                </div>
                {cert.domains && <small>{cert.domains}</small>}
                {info(cert)}
                <small>
                  {zh ? "关联网站" : "Linked sites"} · {cert.websites.length}{" "}
                  {cert.websites.map((s) => s.primaryDomain).join(" · ")}
                </small>
              </div>
            </article>
          ))}
          {more(filteredCerts.length)}
        </Tabs.Panel>
      </Tabs>
    </Card>
  );
}
