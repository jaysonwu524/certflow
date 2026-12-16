"use client";

import { useState } from "react";
import { useSearchParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { Alert, Button, Card, Checkbox, Chip, EmptyState, Form, ListBox, Spinner } from "@heroui/react";
import { ArrowLeft, RotateCw, Server } from "lucide-react";
import Link from "@/components/ui/app-link";
import { SelectField } from "@/components/ui/select-field";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import { Expandable } from "@/components/ui/expandable";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import { formatDate, formatDateTime } from "@/lib/presentation";
import type { Certificate, Panel, Site } from "@/lib/panel";
import s from "../controls.module.css";
import w from "../workspace.module.css";

type Mode = "observe" | "manual" | "follow";
type Action = "confirm" | "check" | "handoff" | "pause" | "stop";
type Plan = {
  id: string;
  panel: string;
  siteId: number;
  origin: string;
  revision: number;
  mode: Mode;
  version: string;
  scope: {
    site: Site;
    shared: Site[] | null;
    source: Certificate | null;
    target: { name: string; until: string; fingerprint: string; renew: boolean } | null;
  };
  state: "preview" | "observing" | "pending" | "verified" | "acknowledged" | "paused" | "review" | "stopped";
  reason: string;
  expires: string;
  updated: string;
  verified: string | null;
  stale: boolean;
};
type Option = { id: string; name: string };
type Dialog = { action: Action; plan: Plan };
const endpoint = "/api/panel-plans";
function options(items: Option[]) {
  return items.map(({ id, name }) => (
    <ListBox.Item key={id} id={id} textValue={name}>
      {name}
      <ListBox.ItemIndicator />
    </ListBox.Item>
  ));
}
function labels(zh: boolean) {
  return zh
    ? { observe: "仅观察", manual: "手动部署", follow: "统一托管" }
    : { observe: "Observe only", manual: "Manual deployment", follow: "Managed renewal" };
}

export default function PanelWorkspace() {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const params = useSearchParams();
  const selected = params.get("certificate") ?? "";
  const [panelID, setPanel] = useState(params.get("panel") ?? "");
  const [siteID, setSite] = useState(params.get("site") ?? "");
  const [certificate, setCertificate] = useState(selected);
  const [mode, setMode] = useState<Mode>(selected ? "manual" : "observe");
  const [dialog, setDialog] = useState<Dialog>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const inventory = useQuery({
    queryKey: ["panels"],
    gcTime: 0,
    queryFn: ({ signal }) => apiRequest<{ panels: Panel[] }>("/api/panels", { signal }),
  });
  const records = useQuery({
    queryKey: ["panel-plans"],
    gcTime: 0,
    queryFn: ({ signal }) => apiRequest<{ plans: Plan[]; certificates: Option[] }>(endpoint, { signal }),
  });
  const reload = () => Promise.all([inventory.refetch(), records.refetch()]);
  const failed = inventory.isError || records.isError;
  const panels = inventory.data?.panels ?? [];
  const panel =
    panels.find((p) => p.id === panelID) ?? (!panelID && panels.length === 1 ? panels[0] : undefined);
  const sites = panel?.snapshot.sites ?? [];
  const site = sites.find((v) => String(v.id) === siteID);
  const certs = records.data?.certificates ?? [];
  const cert =
    certs.find((c) => c.id === certificate) ?? (!certificate && certs.length === 1 ? certs[0] : undefined);
  const plans = records.data?.plans ?? [];
  const stopped = plans.filter((p) => p.state === "stopped");
  const active = plans.filter((p) => p.state !== "stopped");
  const existing = active.find((p) => p.panel === panel?.id && p.siteId === site?.id);
  const ready = !busy && !failed && site && !existing && (mode === "observe" || cert);
  const modes = labels(zh);
  function open(next?: Dialog) {
    if (busy) return;
    setError("");
    setDialog(next);
  }
  async function run(request?: Dialog, acknowledge = false, sameOrigin = false) {
    if (busy || (!request && !ready)) return;
    setBusy(true);
    setError("");
    try {
      const result = await apiRequest<Plan>(request ? endpoint + "/" + request.plan.id : endpoint, {
        method: "POST",
        body: request
          ? { action: request.action, revision: request.plan.revision, acknowledge, sameOrigin }
          : {
              action: "preview",
              panel: panel?.id,
              siteId: site?.id,
              mode,
              certificate: mode === "observe" ? undefined : cert?.id,
            },
      });
      if (!request) setDialog({ action: "confirm", plan: result });
      else {
        setDialog(undefined);
        await reload();
      }
    } catch (e) {
      setError(
        e instanceof ApiError ? e.message : zh ? "操作失败，请重试。" : "Request failed. Please retry.",
      );
      if (e instanceof ApiError && e.status === 409) {
        setDialog(undefined);
        await reload();
      }
    } finally {
      setBusy(false);
    }
  }
  const warning = error && (
    <Alert status="danger" role="alert">
      <Alert.Content>{error}</Alert.Content>
    </Alert>
  );
  function record(p: Plan) {
    return <PlanRow key={p.id} plan={p} busy={busy} open={(action) => open({ action, plan: p })} />;
  }
  return (
    <div className={w.workspace}>
      <div className={w.heading}>
        <h1>{zh ? "1Panel 接管计划" : "1Panel website plans"}</h1>
        <div className={w.actions}>
          <Link href={selected ? "/workspace?selected=" + encodeURIComponent(selected) : "/workspace"}>
            <ArrowLeft size={16} />
            {zh ? "证书托管" : "Workspace"}
          </Link>
          <Button
            variant="ghost"
            isDisabled={busy || records.isFetching || inventory.isFetching}
            onPress={() => {
              setError("");
              void reload();
            }}
          >
            <RotateCw size={16} />
            {zh ? "刷新计划" : "Refresh plans"}
          </Button>
        </div>
      </div>
      {failed && (
        <Alert status="danger" role="alert">
          <Alert.Content>
            {zh ? "部分配置加载失败，请刷新计划。" : "Some settings are unavailable. Refresh plans to retry."}
          </Alert.Content>
        </Alert>
      )}
      {(records.isLoading || inventory.isLoading) && <Spinner />}
      {!dialog && warning}
      {inventory.data && records.data && (
        <div className={s.layout}>
          <div className={s.stack}>
            {!panels.length ? (
              <Card className={s.panel}>
                <EmptyState className="gap-3 py-8">
                  <Server size={28} />
                  <h2>{zh ? "先连接 1Panel" : "Connect to 1Panel first"}</h2>
                  <Link href="/settings/servers">{zh ? "添加服务器" : "Add server"}</Link>
                </EmptyState>
              </Card>
            ) : (
              <Form
                className={s.stack}
                onSubmit={(e) => {
                  e.preventDefault();
                  void run();
                }}
              >
                <Card className={s.panel}>
                  <div className="flex items-center justify-between gap-2 flex-wrap">
                    <h2>{zh ? "选择网站" : "Choose a website"}</h2>
                    <Link href="/settings/servers">{zh ? "管理服务器" : "Manage servers"}</Link>
                  </div>
                  <div className={s.pair}>
                    <SelectField
                      label={zh ? "服务器" : "Server"}
                      value={panel?.id ?? ""}
                      placeholder={zh ? "选择服务器" : "Select server"}
                      isDisabled={busy}
                      onChange={(v) => {
                        setPanel(v);
                        setSite("");
                        setError("");
                      }}
                    >
                      {options(panels)}
                    </SelectField>
                    <SelectField
                      label={zh ? "网站" : "Website"}
                      value={site ? String(site.id) : ""}
                      placeholder={zh ? "选择网站" : "Select website"}
                      isDisabled={busy || !sites.length}
                      onChange={(v) => {
                        setSite(v);
                        setError("");
                      }}
                    >
                      {options(sites.map((v) => ({ id: String(v.id), name: v.primaryDomain })))}
                    </SelectField>
                  </div>
                  {panel && (!sites.length || panel.failedStep) && (
                    <small>
                      {zh
                        ? "清单为空或上次读取失败。请在服务器设置中刷新。"
                        : "Empty inventory or last read failed. Refresh in server settings."}
                    </small>
                  )}
                  {existing ? (
                    <small>
                      {zh
                        ? "此网站已有计划，停止后可重新选择管理方式。"
                        : "This site has a plan. Stop it to change modes."}
                    </small>
                  ) : (
                    <>
                      <div className={s.pair}>
                        <SelectField
                          label={zh ? "计划方式" : "Planned mode"}
                          value={mode}
                          isDisabled={busy}
                          onChange={(v) => {
                            setMode(v as Mode);
                            setError("");
                          }}
                        >
                          {options(Object.entries(modes).map(([id, name]) => ({ id, name })))}
                        </SelectField>
                        {mode !== "observe" && (
                          <SelectField
                            label={zh ? "目标证书" : "Target certificate"}
                            value={cert?.id ?? ""}
                            isDisabled={busy || !certs.length}
                            placeholder={zh ? "选择有效证书" : "Select certificate"}
                            onChange={(v) => {
                              setCertificate(v);
                              setError("");
                            }}
                          >
                            {options(certs)}
                          </SelectField>
                        )}
                      </div>
                      {mode !== "observe" && !certs.length && (
                        <Link href="/workspace">
                          {zh ? "前往证书托管，先签发有效证书" : "Issue a valid certificate in the workspace"}
                        </Link>
                      )}
                      <small>
                        {mode === "observe"
                          ? zh
                            ? "按需复查网站绑定和续签设置。"
                            : "Review bindings and renewal settings on demand."
                          : mode === "manual"
                            ? zh
                              ? "仅核对选中的证书版本，续期后需重新预览。"
                              : "Check the selected version only. Preview again after renewal."
                            : zh
                              ? "要求目标证书已开启 CertFlow 自动续期。核验通过后需单独确认续签责任。"
                              : "Requires CertFlow auto-renewal. Confirm renewal responsibility separately after verification."}
                      </small>
                      <Button type="submit" variant="primary" isDisabled={!ready}>
                        {busy && !dialog && <Spinner size="sm" />}
                        {zh ? "预览接管范围" : "Preview scope"}
                      </Button>
                    </>
                  )}
                </Card>
              </Form>
            )}
            <Card className={s.panel}>
              <h2>
                {zh ? "网站计划" : "Website plans"} · {active.length}
              </h2>
              {!active.length && (
                <EmptyState>
                  <p>{zh ? "暂无有效计划" : "No active plans"}</p>
                </EmptyState>
              )}
              {existing && record(existing)}
              {active.filter((p) => p !== existing).map(record)}
              {!!stopped.length && (
                <Expandable title={(zh ? "已停止" : "Stopped") + " · " + stopped.length}>
                  {stopped.map(record)}
                </Expandable>
              )}
            </Card>
          </div>
          <Card className={s.panel}>
            <h2>{zh ? "接管前检查" : "Before handoff"}</h2>
            <p>
              {zh
                ? "当前仅保存计划和核验记录。不会部署证书、重载 OpenResty 或修改任何续签开关。"
                : "Only plans and checks are saved. No certificate deployment, OpenResty reload or renewal changes."}
            </p>
            <div className={s.line}>
              <div>
                <b>{zh ? "保留原续签" : "Keep existing renewal"}</b>
                <small>
                  {zh
                    ? "每份计划只涉及本机节点的一个网站。共用证书须保留原绑定及其他网站依赖的续签。"
                    : "Each plan covers one local website. Preserve shared bindings and renewal for other sites."}
                </small>
              </div>
            </div>
            <div className={s.line}>
              <div>
                <b>{zh ? "独立绑定后核验" : "Verify an independent binding"}</b>
                <small>
                  {zh
                    ? "仅当网站已独立绑定目标版本、面板来源为手动且自动续签关闭，才会核对同机 443 的全部 HTTPS 域名。"
                    : "Origin checks require a separate manual binding to the target version with panel renewal off. All HTTPS names must match on the panel host at port 443."}
                </small>
              </div>
            </div>
          </Card>
        </div>
      )}
      {dialog && (
        <PlanDialog
          dialog={dialog}
          busy={busy}
          close={() => open()}
          submit={(ack, origin) => void run(dialog, ack, origin)}
        >
          {warning}
        </PlanDialog>
      )}
    </div>
  );
}

function planReason(reason: string, zh: boolean) {
  const reasons: Record<string, string> = zh
    ? {
        shared: "其他网站仍共用原证书。保留原续签，独立绑定后重新预览。",
        authority: "面板仍在自动续签或证书来源不是手动导入，无法交接。",
        version: "绑定版本与目标不同或面板提示域名不匹配。未部署证书。",
        origin: "同机 443 未能通过所有域名的 TLS 校验，请核对源站和证书。",
        changed: "配置、绑定、密钥或目标版本已变化。请停止后重新预览。",
        read: "读取失败，无法确认原绑定。请刷新服务器清单，停止后重新预览。",
      }
    : {
        shared: "Keep the shared renewal. Preview again after a separate binding is in place.",
        authority: "Panel renewal is on or the certificate is not a manual import.",
        version: "Version or domain mismatch. No certificate deployed.",
        origin: "TLS verification failed for one or more names. Check the origin and certificate.",
        changed: "Settings, bindings, key or version changed. Stop and preview again.",
        read: "Read failed. Refresh server inventory, stop and preview again.",
      };
  return reasons[reason];
}

function PlanRow({ plan: p, busy, open }: { plan: Plan; busy: boolean; open: (action: Action) => void }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const states = zh
    ? {
        preview: "预览",
        observing: "按需观察",
        pending: "待核验",
        verified: "源站已核验",
        acknowledged: "已记录交接",
        paused: "已暂停",
        review: "需重新预览",
        stopped: "已停止",
      }
    : {
        preview: "Preview",
        observing: "On demand",
        pending: "Pending check",
        verified: "Origin verified",
        acknowledged: "Handoff recorded",
        paused: "Paused",
        review: "Review required",
        stopped: "Stopped",
      };
  const stopped = p.state === "stopped";
  const paused = p.state === "paused";
  const review = p.state === "review";
  const stale = !stopped && !review && p.stale;
  return (
    <article className={s.line}>
      <div className="w-full min-w-0">
        <div className="flex flex-wrap gap-2 items-center">
          <b>{p.scope.site.primaryDomain}</b>
          <Chip size="sm" color={review || stale ? "warning" : "default"}>
            {stale && !paused ? (zh ? "需复查" : "Recheck needed") : states[p.state]}
          </Chip>
        </div>
        <small>
          {p.origin} · {labels(zh)[p.mode]} · {formatDateTime(p.updated, locale)}
        </small>
        {p.reason && <p>{planReason(p.reason, zh)}</p>}
        {stale && (
          <p>
            {zh
              ? "连接或证书信息有变化，请刷新清单并复查。"
              : "Connection or certificate data changed. Refresh inventory and check again."}
          </p>
        )}
        {p.state === "verified" && p.mode === "follow" && !stale && (
          <small>
            {zh
              ? "核验后 10 分钟内可确认交接，超时请重新核验。"
              : "Confirm handoff within 10 minutes or check again."}
          </small>
        )}
        {p.state === "acknowledged" && !stale && (
          <small>
            {zh ? "仅记录续签责任，未开启部署。" : "Renewal responsibility recorded. Deployment is off."}
          </small>
        )}
        <Expandable title={zh ? "计划快照" : "Plan snapshot"}>
          <Scope plan={p} />
        </Expandable>
      </div>
      {!stopped && (
        <div className="flex flex-wrap gap-2">
          {p.state === "verified" && p.mode === "follow" && !stale && (
            <Button size="sm" isDisabled={busy} onPress={() => open("handoff")}>
              {zh ? "确认交接" : "Confirm handoff"}
            </Button>
          )}
          {!review && (
            <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => open("check")}>
              {paused ? (zh ? "复查并恢复" : "Check and resume") : zh ? "复查" : "Check"}
            </Button>
          )}
          {!paused && !review && (
            <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open("pause")}>
              {zh ? "暂停" : "Pause"}
            </Button>
          )}
          <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open("stop")}>
            {zh ? "停止" : "Stop"}
          </Button>
        </div>
      )}
    </article>
  );
}

function Scope({ plan: p }: { plan: Plan }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const { site, source: c, shared, target } = p.scope;
  const unknown = zh ? "未知" : "Unknown";
  const toggle = (v?: boolean | null) =>
    v == null ? unknown : v ? (zh ? "开启" : "On") : zh ? "关闭" : "Off";
  const hosts = (v: Site) =>
    v.domains.map((d) => d.domain + ":" + d.port + (d.ssl ? " HTTPS" : " HTTP")).join(" · ");
  const same = c?.fingerprint && target && c.fingerprint.toLowerCase() === target.fingerprint.toLowerCase();
  const related = [site.parentSite, ...(site.childSites ?? [])].filter(Boolean);
  return (
    <div className="grid gap-3 text-sm [overflow-wrap:anywhere]">
      <div>
        <b>
          {site.primaryDomain} · #{site.id}
        </b>
        <div>
          {p.origin} · {zh ? "本机节点" : "Local node"} · {labels(zh)[p.mode]}
        </div>
        <div>{hosts(site)}</div>
        {!!related.length && (
          <div>
            {zh ? "父子网站" : "Related sites"} · {related.join(" · ")}
          </div>
        )}
      </div>
      <div>
        <b>{zh ? "面板原证书" : "Original panel certificate"}</b>
        {c ? (
          <>
            <div>
              #{c.id} · {c.primaryDomain} ·{" "}
              {zh && c.provider === "manual" ? "手动导入" : c.provider || unknown} ·{" "}
              {zh && c.status === "ready" ? "就绪" : c.status || unknown}
            </div>
            <div>
              {zh ? "到期" : "Expires"} · {c.expireDate ? formatDate(c.expireDate, locale) : unknown} ·{" "}
              {zh ? "面板自动续签" : "Panel auto-renewal"} · {toggle(c.autoRenew)}
            </div>

            <div>
              {zh ? "节点同步" : "Node sync"} · {toggle(c.pushNode)} {c.nodes}{" "}
              {!!c.masterSslId && " #" + c.masterSslId} · {zh ? "目录分发" : "Directory push"} ·{" "}
              {toggle(c.pushDir)} · {zh ? "执行脚本" : "Script"} · {toggle(c.execShell)}
            </div>
          </>
        ) : (
          <div>{zh ? "未确认绑定" : "No confirmed binding"}</div>
        )}
      </div>
      {!!shared?.length && (
        <Alert status="warning">
          <Alert.Content>
            <b>
              {zh
                ? "仍有网站共用，无法交接。请保留原续签。"
                : "Shared binding blocks handoff. Preserve renewal for these sites."}
            </b>
            {shared.map((v) => (
              <div key={v.id}>
                #{v.id} · {v.primaryDomain} · {hosts(v)}
              </div>
            ))}
          </Alert.Content>
        </Alert>
      )}
      {target && (
        <div>
          <b>
            {zh ? "目标证书" : "Target certificate"} · {target.name}
          </b>
          <Chip className="ml-2" size="sm" color={same ? "default" : "warning"}>
            {same ? (zh ? "指纹一致" : "Matching fingerprints") : zh ? "指纹不同" : "Different fingerprints"}
          </Chip>
          <div>
            {zh ? "到期" : "Expires"} · {formatDate(target.until, locale)} ·{" "}
            {zh ? "CertFlow 自动续期" : "CertFlow auto-renewal"} · {toggle(target.renew)}
          </div>
        </div>
      )}
      {p.state === "preview" && p.reason && p.reason !== "shared" && (
        <Alert status="warning">
          <Alert.Content>{planReason(p.reason, zh)}</Alert.Content>
        </Alert>
      )}
      {c && (
        <Expandable
          title={
            target
              ? zh
                ? "版本与 SHA-256 指纹"
                : "Version and SHA-256 fingerprints"
              : zh
                ? "原证书 SHA-256 指纹"
                : "Original SHA-256 fingerprint"
          }
        >
          {target && (
            <div>
              {zh ? "版本" : "Version"} · {p.version}
            </div>
          )}
          <div>
            {zh ? "原证书" : "Original"} · <code className="text-xs">{c.fingerprint || unknown}</code>
          </div>
          {target && (
            <div>
              {zh ? "目标证书" : "Target"} · <code className="text-xs">{target.fingerprint}</code>
            </div>
          )}
        </Expandable>
      )}
    </div>
  );
}

function PlanDialog({
  dialog: { action, plan: p },
  busy,
  close,
  submit,
  children,
}: {
  dialog: Dialog;
  busy: boolean;
  close: () => void;
  submit: (ack: boolean, origin: boolean) => void;
  children: React.ReactNode;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [ack, setAck] = useState(false);
  const [origin, setOrigin] = useState(false);
  const handoff = action === "handoff";
  const preview = action === "confirm";
  const check = action === "check";
  const needAck = p.mode !== "observe" && (preview || handoff);
  const needOrigin = p.mode !== "observe" && (check || handoff) && (!p.reason || p.reason === "origin");
  const titles = zh
    ? {
        confirm: "接管范围预览",
        check: "复查网站",
        pause: "暂停计划",
        stop: "停止计划",
        handoff: "确认续签交接",
      }
    : {
        confirm: "Review scope",
        check: "Check website",
        pause: "Pause plan",
        stop: "Stop plan",
        handoff: "Confirm renewal handoff",
      };
  const verbs = zh
    ? { confirm: "保存计划", check: "开始复查", pause: "确认暂停", stop: "确认停止", handoff: "记录交接" }
    : {
        confirm: "Save plan",
        check: "Run check",
        pause: "Confirm pause",
        stop: "Confirm stop",
        handoff: "Record handoff",
      };
  return (
    <ResourceModal
      isOpen
      size="wide"
      title={titles[action]}
      onOpenChange={(v) => {
        if (!v) close();
      }}
      footer={
        <>
          <ModalCancelButton onPress={close} />
          <Button
            variant={action === "stop" ? "danger" : "primary"}
            isDisabled={busy || (needAck && !ack) || (needOrigin && !origin)}
            onPress={() => submit(ack, origin)}
          >
            {busy && <Spinner size="sm" />}
            {verbs[action]}
          </Button>
        </>
      }
    >
      <div className={s.dialog}>
        {preview || handoff ? (
          <Scope plan={p} />
        ) : (
          <div>
            <b>{p.scope.site.primaryDomain}</b> · {p.origin} · {labels(zh)[p.mode]}
          </div>
        )}
        {preview && (
          <small>
            {zh ? "预览有效至" : "Preview expires"} {formatDateTime(p.expires, locale)}
          </small>
        )}
        {action === "pause" && (
          <p>
            {zh
              ? "网站仍由此计划占用。复查后可恢复，统一托管需再次确认交接。"
              : "The site stays reserved. Check again to resume and reconfirm managed handoff."}
          </p>
        )}
        {action === "stop" && (
          <p>
            {zh
              ? "释放网站并保留计划快照。再次接管需重新预览，请确认现有续签仍有负责人。"
              : "Releases the site and keeps the snapshot. Preview again to start over. Ensure renewal remains covered."}
          </p>
        )}
        {check && (
          <p>
            {zh
              ? "重新读取配置。若绑定或版本变化，需停止计划并重新预览。"
              : "Reads settings again. If bindings or versions changed, stop and preview again."}
          </p>
        )}
        <p>
          {zh
            ? "仅更新 CertFlow 记录，不部署证书、不重载服务、不改变续签开关。"
            : "Updates the CertFlow record only. No deployment, reload or renewal changes."}
        </p>
        {needOrigin && (
          <Checkbox isSelected={origin} onChange={setOrigin} isDisabled={busy}>
            <Checkbox.Content>
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span>
                {zh
                  ? "我确认该面板主机也是网站源站，同意核验该主机 443 端口上的网站证书。"
                  : "The panel host is the site origin. Check its website certificates on port 443."}
              </span>
            </Checkbox.Content>
          </Checkbox>
        )}
        {needAck && (
          <Checkbox isSelected={ack} onChange={setAck} isDisabled={busy}>
            <Checkbox.Content>
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span>
                {handoff
                  ? zh
                    ? "我确认该网站仅由 CertFlow 负责续期，网站部署仍需另行安排。"
                    : "CertFlow alone handles renewal for this site. Website delivery still requires a separate step."
                  : zh
                    ? "我已核对网站、原绑定和续签责任，只为所选网站保存计划。"
                    : "I reviewed the sites, bindings and renewal responsibility. Save a plan only for the selected site."}
              </span>
            </Checkbox.Content>
          </Checkbox>
        )}
        {children}
      </div>
    </ResourceModal>
  );
}
