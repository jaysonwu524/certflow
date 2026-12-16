"use client";

import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";
import Link from "@/components/ui/app-link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { ArrowLeft, RotateCw } from "lucide-react";
import {
  Button,
  ListBox,
  Alert,
  Fieldset,
  Card,
  Input,
  Checkbox,
  TextField,
  Label,
  Switch,
} from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import type { DiscoveredListener, LegacyBinding, TakeoverPlan } from "@/lib/api";
import { apiRequest } from "@/lib/api-client";
import { coversHost } from "@/lib/certificate-domains";
import w from "../workspace.module.css";
import s from "../controls.module.css";
import v from "./takeover.module.css";

type Choice = { id: string; name: string };
type Inventory = { failedRead?: string; at: string; complete: boolean; entries: DiscoveredListener[] };
type Props = {
  accounts: Choice[];
  issuers: Choice[];
  dns: Choice[];
  plans: TakeoverPlan[];
  legacy: LegacyBinding[];
  unavailable: boolean;
};

function post<T>(body: unknown) {
  return apiRequest<T>("/api/takeovers", { method: "POST", body });
}

export function Takeover({ accounts, issuers, dns, plans, legacy, unavailable }: Props) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const [credential, setCredential] = useState("");
  const [regions, setRegions] = useState<Choice[]>([]);
  const [region, setRegion] = useState("");
  const [inventory, setInventory] = useState<Inventory>();
  const [selected, setSelected] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [evidence, setEvidence] = useState<TakeoverPlan>();
  const [checkedAt, setCheckedAt] = useState(0);
  const [mode, setMode] = useState("observe");
  const [host, setHost] = useState("");
  const [name, setName] = useState("");
  const [acme, setAcme] = useState(issuers.length === 1 ? issuers[0].id : "");
  const [zone, setZone] = useState(dns.length === 1 ? dns[0].id : "");
  const [repair, setRepair] = useState(false);
  const [preview, setPreview] = useState<TakeoverPlan>();
  const [cancel, setCancel] = useState<TakeoverPlan>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const modes: Record<string, string> = zh
    ? { observe: "仅观察", window: "到期前 30 天接管", now: "立即申请并接管", reuse: "复用已有证书" }
    : {
        observe: "Observe only",
        window: "Start 30 days before expiry",
        now: "Issue now",
        reuse: "Reuse managed certificate",
      };
  const states: Record<string, string> = zh
    ? { observing: "观察中", waiting: "等待接管", review: "需重新核对", accepted: "已确认" }
    : { observing: "Observing", waiting: "Scheduled", review: "Review required", accepted: "Confirmed" };
  const dateFormat = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone: "Asia/Shanghai",
  });
  const stamp = (value: string | null) =>
    value ? dateFormat.format(new Date(value)) + " UTC+8" : zh ? "未知" : "Unknown";
  const common = { credential, region, listeners: selected };
  const issue = mode === "now" || mode === "window";
  const ready = evidence?.spec.sites.every(
    (item) =>
      !item.occupied &&
      item.protocol === "HTTPS" &&
      item.port === 443 &&
      /^(active|running)$/i.test(item.status) &&
      !!item.until &&
      !!item.fingerprint &&
      item.domains?.length,
  );
  const inWindow = evidence?.spec.sites.some(
    (item) => item.until && Date.parse(item.until) <= checkedAt + 30 * 86400000,
  );
  const hostname = host.trim().toLowerCase();
  const uncovered = evidence?.spec.sites.filter((site) => !coversHost(site.domains || [], hostname)) || [];
  const filtered = (inventory?.entries || []).filter((item) =>
    [item.name, item.id, item.balancer].join(" ").toLowerCase().includes(query.trim().toLowerCase()),
  );
  const clear = () => {
    setEvidence(undefined);
    setSelected([]);
    setMode("observe");
    setHost("");
    setName("");
    setRepair(false);
    setError("");
    setQuery("");
    setNotice("");
  };
  async function run(fn: () => Promise<void>) {
    if (pending) return;
    setPending(true);
    setError("");
    setNotice("");
    try {
      await fn();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setPending(false);
    }
  }
  function selectAccount(id: string) {
    clear();
    setInventory(undefined);
    setRegion("");
    setRegions([]);
    setCredential(id);
    if (!id) return;
    void run(async () => {
      const result = await apiRequest<{ data: Choice[] }>(`/api/cloud-credentials/${id}/alb/regions`);
      setRegions(result.data);
      if (result.data.length === 1) setRegion(result.data[0].id);
    });
  }
  function discover() {
    clear();
    setInventory(undefined);
    void run(async () => setInventory(await post<Inventory>({ ...common, action: "discover" })));
  }
  function inspect() {
    void run(async () => {
      const result = await post<TakeoverPlan>({ ...common, action: "preview", mode: "observe" });
      setCheckedAt(Date.now());
      setEvidence(result);
      setMode("observe");
      setHost("");
      setRepair(false);
    });
  }
  function review() {
    void run(async () => {
      const plan = await post<TakeoverPlan>({
        ...common,
        action: "preview",
        mode,
        repair,
        host: hostname,
        name: name.trim() || hostname,
        acme,
        dns: zone,
      });
      if (
        plan.spec.account !== evidence?.spec.account ||
        JSON.stringify(plan.spec.sites) !== JSON.stringify(evidence.spec.sites)
      ) {
        setEvidence(undefined);
        setMode("observe");
        throw new Error(
          zh
            ? "已读取的云证书或监听器发生变化，请重新核对。"
            : "The certificate or listener changed. Read current certificates again.",
        );
      }
      setPreview(plan);
    });
  }
  function confirm() {
    if (!preview) return;
    void run(async () => {
      const result = await post<TakeoverPlan>({ action: "confirm", id: preview.id, digest: preview.digest });
      setPreview(undefined);
      setInventory(undefined);
      clear();
      if (result.state === "cancelled") {
        router.refresh();
        return;
      }
      if (result.cert) router.push("/workspace?selected=" + result.cert);
      else setNotice(zh ? "计划已保存，可在下方查看或停止。" : "Plan saved. Review or stop it below.");
      router.refresh();
    });
  }
  function stop() {
    if (!cancel) return;
    void run(async () => {
      await post({ action: "cancel", id: cancel.id });
      setCancel(undefined);
      setInventory(undefined);
      clear();
      router.refresh();
    });
  }
  const options = (items: Choice[]) =>
    items.map((item) => (
      <ListBox.Item key={item.id} id={item.id} textValue={item.name || item.id}>
        {item.name || item.id}
        <ListBox.ItemIndicator />
      </ListBox.Item>
    ));
  const impact = (action: string) =>
    ({
      observe: zh
        ? "每 6 小时只读核对一次。不会签发、修改 DNS 或替换监听器证书。"
        : "Read-only checks every six hours. No issuance, DNS changes or listener updates.",
      window: zh
        ? "按最早到期的证书计算。等待期间保留监听器，进入窗口后复核原绑定，再签发并切换。"
        : "Reserve listeners until 30 days before the earliest expiry. Recheck the binding before issuing and switching.",
      now: zh
        ? "立即启动 DNS 验证和签发。签发成功后将替换所选监听器的默认证书，影响共用监听器的所有域名。"
        : "Start DNS validation and issuance now. Successful issuance replaces the default certificate for all domains sharing these listeners.",
      reuse: zh
        ? "关联指纹一致的托管版本并启动只读验证。本次不上传或替换证书。"
        : "Link the matching managed version and verify it without uploading or switching.",
    })[action];
  const alert = error && (
    <Alert status="warning" role="alert" className={w.warn}>
      <Alert.Content>{error}</Alert.Content>
    </Alert>
  );
  return (
    <div className={w.workspace}>
      <div className={w.heading}>
        <h1>{zh ? "接管已有证书" : "Take over certificates"}</h1>
        <div className={w.actions}>
          <Link href="/workspace">
            <ArrowLeft size={16} />
            {zh ? "证书托管" : "Workspace"}
          </Link>
          <Button variant="ghost" isDisabled={pending} onPress={() => router.refresh()}>
            <RotateCw size={16} />
            {zh ? "刷新计划" : "Refresh plans"}
          </Button>
        </div>
      </div>
      {unavailable && (
        <Alert status="warning" role="alert" className={w.warn}>
          <Alert.Content>
            {zh
              ? "部分账户或计划暂时不可用，请刷新重试。"
              : "Some accounts or plans could not be loaded. Refresh to retry."}
          </Alert.Content>
        </Alert>
      )}
      <div className={s.layout}>
        <Fieldset className={s.stack} disabled={pending}>
          <Card className={s.panel}>
            <h2>{zh ? "选择 ALB 监听器" : "Select ALB listeners"}</h2>
            <div className={s.pair}>
              <SelectField
                value={credential}
                onChange={(value) => selectAccount(value)}
                label={zh ? "阿里云账户" : "Aliyun account"}
                placeholder={zh ? "选择已验证账户" : "Select verified account"}
              >
                {options(accounts)}
              </SelectField>
              <SelectField
                isDisabled={!regions.length}
                value={region}
                onChange={(value) => {
                  clear();
                  setInventory(undefined);
                  setRegion(value);
                }}
                label={zh ? "地域" : "Region"}
                placeholder={zh ? "选择地域" : "Choose region"}
              >
                {options(regions)}
              </SelectField>
            </div>
            <div className={v.bar}>
              <Link href="/cloud-credentials" target="_blank">
                {zh ? "管理云账户" : "Cloud accounts"} ↗
              </Link>
              <Button className={s.submit} isDisabled={!region} onPress={discover}>
                {zh ? "读取监听器" : "Find listeners"}
              </Button>
            </div>
            {inventory && (
              <>
                <small>
                  {zh ? "上次完整读取" : "Last complete inventory"} · {stamp(inventory.at)}
                </small>
                {!inventory.complete && (
                  <Alert status="warning" role="alert" className={w.warn}>
                    <Alert.Content>
                      {zh
                        ? "本次读取不完整。以下为上次快照，暂不能接管。"
                        : "Incomplete scan. Showing a previous snapshot. Takeover is disabled."}
                      {inventory.failedRead && (
                        <small>
                          {zh ? "检查读取权限或稍后重试" : "Check permissions or retry later"} ·{" "}
                          {inventory.failedRead}
                        </small>
                      )}
                    </Alert.Content>
                  </Alert>
                )}
                <Input
                  type="search"
                  aria-label={zh ? "筛选监听器" : "Filter listeners"}
                  placeholder={zh ? "搜索 ALB 名称或监听器 ID" : "Search ALB names or listener IDs"}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <div className={v.choices}>
                  {!filtered.length && (
                    <p>{zh ? "没有匹配的 HTTPS 或 QUIC 监听器。" : "No matching HTTPS or QUIC listeners."}</p>
                  )}
                  {filtered.map((item) => (
                    <div className={s.line} key={item.id}>
                      <Checkbox
                        isDisabled={!inventory.complete || !!item.missing}
                        isSelected={selected.includes(item.id)}
                        onChange={(checked) => {
                          setEvidence(undefined);
                          setSelected(
                            checked ? [...selected, item.id] : selected.filter((id) => id !== item.id),
                          );
                          setError("");
                        }}
                      >
                        <Checkbox.Content>
                          <Checkbox.Control>
                            <Checkbox.Indicator />
                          </Checkbox.Control>
                          <span>
                            {item.name || item.balancer} · {item.protocol} {item.port}
                          </span>
                        </Checkbox.Content>
                      </Checkbox>
                      <small>
                        {item.id} ·{" "}
                        {item.missing
                          ? zh
                            ? item.missing > 1
                              ? "连续两次未发现，待核对"
                              : "本次未发现"
                            : item.missing > 1
                              ? "Missing twice · review"
                              : "Missing"
                          : item.occupied
                            ? zh
                              ? "已占用，仅观察"
                              : "Occupied · observe only"
                            : item.status}
                      </small>
                    </div>
                  ))}
                </div>
                <Button
                  className={s.submit}
                  isDisabled={!selected.length || !inventory.complete}
                  onPress={inspect}
                >
                  {zh ? "核对默认证书" : "Read current certificates"} · {selected.length}
                </Button>
              </>
            )}
          </Card>
          {evidence && (
            <Card className={s.panel}>
              <h2>{zh ? "现有证书与影响范围" : "Current certificates and scope"}</h2>
              {evidence.spec.sites.map((site) => (
                <div className={v.record} key={site.id}>
                  <b>
                    {site.name} · {site.id}
                  </b>
                  <p>{site.domains?.join(" · ") || (zh ? "无法确认域名范围" : "Domain coverage unknown")}</p>
                  <small>
                    {zh ? "默认证书" : "Default"} · {site.default}　{zh ? "到期" : "Expires"} ·{" "}
                    {stamp(site.until)}
                  </small>
                  <small>SHA-256 · {site.fingerprint || "—"}</small>
                </div>
              ))}
              {!ready && (
                <p className={w.warn}>
                  {zh
                    ? "仅可观察。请核对监听器占用、HTTPS 443、运行状态及 GetUserCertificateDetail 权限。需要完整域名、到期时间和 SHA-256 指纹。"
                    : "Observation only. Check occupancy, active HTTPS 443 and GetUserCertificateDetail access for SANs, expiry and SHA-256."}
                </p>
              )}
              <SelectField
                value={mode}
                onChange={(value) => {
                  setMode(value);
                  setError("");
                }}
                label={zh ? "接管方式" : "Plan"}
              >
                {Object.entries(modes).map(([key, label]) => (
                  <ListBox.Item
                    key={key}
                    id={key}
                    isDisabled={
                      key !== "observe" &&
                      (!ready || (key === "window" && inWindow) || (key === "reuse" && !evidence.spec.reuse))
                    }
                    textValue={label}
                  >
                    {label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
              {ready && inWindow && (
                <small>
                  {zh
                    ? "已有证书进入 30 天续期窗口。如需签发，请选择立即申请。"
                    : "Already within the 30-day renewal window. Choose Issue now for a new certificate."}
                </small>
              )}
              {evidence.spec.reuse && (
                <Link href={"/workspace?selected=" + evidence.spec.reuse}>
                  {zh ? "已找到指纹一致的托管证书，可复用" : "Matching fingerprint found · view certificate"}{" "}
                  →
                </Link>
              )}
              {mode !== "observe" && (
                <>
                  <TextField>
                    <Label>{zh ? "业务域名" : "Site hostname"}</Label>
                    <Input
                      placeholder="www.example.org"
                      value={host}
                      onChange={(e) => setHost(e.target.value)}
                    />
                  </TextField>
                  {host && uncovered.length > 0 && (
                    <p className={w.warn}>
                      {zh ? "该域名未被以下监听器的证书覆盖" : "Not covered by"} ·{" "}
                      {uncovered.map((i) => i.id).join(", ")}
                    </p>
                  )}
                  {issue && (
                    <>
                      <TextField>
                        <Label>{zh ? "新证书名称" : "New certificate name"}</Label>
                        <Input
                          value={name}
                          placeholder={hostname}
                          onChange={(e) => setName(e.target.value)}
                        />
                      </TextField>
                      <div className={s.pair}>
                        <SelectField
                          value={acme}
                          onChange={(value) => setAcme(value)}
                          label="ACME"
                          placeholder="—"
                        >
                          {options(issuers)}
                        </SelectField>
                        <SelectField
                          value={zone}
                          onChange={(value) => setZone(value)}
                          label="DNS"
                          placeholder="—"
                        >
                          {options(dns)}
                        </SelectField>
                      </div>
                      <div className={s.tools}>
                        <Link href="/acme-accounts" target="_blank">
                          ACME ↗
                        </Link>
                        <Link href="/dns-accounts" target="_blank">
                          DNS ↗
                        </Link>
                      </div>
                    </>
                  )}
                  <div className={s.line}>
                    <Switch isSelected={repair} onChange={(checked) => setRepair(checked)}>
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                        {zh ? "允许定期纠正监听器绑定变化" : "Allow periodic drift repair"}
                      </Switch.Content>
                    </Switch>
                  </div>
                </>
              )}
            </Card>
          )}
        </Fieldset>
        <Card className={s.panel}>
          <h2>{zh ? "计划摘要" : "Plan summary"}</h2>
          <div>
            <small>{zh ? "所选监听器" : "Selected listeners"}</small>
            <b>{selected.length}</b>
          </div>
          {evidence && (
            <>
              <div>
                <small>{zh ? "全部证书域名" : "All certificate names"}</small>
                {evidence.spec.input.domains?.join(" · ") || "—"}
              </div>
              <b>{modes[mode]}</b>
            </>
          )}
          <p>{impact(evidence ? mode : "observe")}</p>
          {evidence && mode !== "observe" && (
            <small>{zh ? "新版本签发后自动部署。" : "Future versions deploy automatically."}</small>
          )}
          {!preview && !cancel && alert}
          {notice && (
            <Alert status="success" role="status">
              <Alert.Content>{notice}</Alert.Content>
            </Alert>
          )}
          <Button
            isDisabled={
              pending ||
              !evidence ||
              (mode !== "observe" && (!hostname || !!uncovered.length)) ||
              (issue && (!acme || !zone))
            }
            className={s.submit}
            onPress={review}
          >
            {pending ? (zh ? "读取中…" : "Loading…") : zh ? "预览接管计划" : "Preview plan"}
          </Button>
        </Card>
      </div>
      <Card className={s.panel + " " + v.history}>
        <h2>
          {zh ? "我的接管计划" : "My takeover plans"} · {plans.length}
        </h2>
        {!plans.length && (
          <small>{zh ? "确认计划后可在此查看进度。" : "Confirmed plans will appear here."}</small>
        )}
        {plans.map((plan) => (
          <div className={s.line} id={"plan-" + plan.id} key={plan.id}>
            <div>
              <b>{plan.spec.host || plan.spec.sites.map((i) => i.id).join(", ")}</b> · {states[plan.state]}
              <small>
                {modes[plan.spec.mode]} · {plan.spec.region} · {plan.spec.sites.map((i) => i.id).join(", ")}
              </small>
              {plan.spec.sites.map((site) => {
                const result = plan.results?.[site.id];
                return (
                  <div key={site.id}>
                    {result?.blocked && (
                      <p className={w.warn}>
                        {site.id} ·{" "}
                        {zh
                          ? "首次切换已暂停。请核对绑定，解除关联后重新接管。"
                          : "First switch blocked. Review the binding, unlink the site and start again."}{" "}
                        {site.default} → {result.observed || "—"}
                      </p>
                    )}
                    <Expandable
                      title={
                        <>
                          {site.id} · {zh ? "原证书到期" : "Original expiry"} · {stamp(site.until)}
                        </>
                      }
                    >
                      <small>
                        {site.default} · {site.domains?.join(" · ") || "—"}
                      </small>
                      <small>SHA-256 · {site.fingerprint || "—"}</small>
                      {plan.cert && (
                        <small>
                          {!result
                            ? zh
                              ? "已解除关联"
                              : "Unlinked"
                            : result.switched
                              ? zh
                                ? "已核对绑定"
                                : "Binding confirmed"
                              : zh
                                ? "尚未切换"
                                : "Not switched"}
                        </small>
                      )}
                    </Expandable>
                  </div>
                );
              })}
              {plan.spec.start && plan.state === "waiting" && (
                <p>
                  {zh ? "预计启动" : "Scheduled"} · {stamp(plan.spec.start)}
                </p>
              )}
              {plan.next && (
                <small>
                  {zh ? "下次核对" : "Next check"} · {stamp(plan.next)}
                </small>
              )}
              {plan.state === "review" && (
                <p className={w.warn}>
                  {zh
                    ? "绑定、授权或配置已变更。停止原计划后重新核对。"
                    : "Binding or access changed. Stop this plan and review again."}
                </p>
              )}
            </div>
            {plan.cert ? (
              <Link href={"/workspace?selected=" + plan.cert}>{zh ? "查看证书" : "View certificate"} →</Link>
            ) : (
              <Button
                variant="ghost"
                className={s.action}
                isDisabled={pending}
                onPress={() => {
                  setError("");
                  setCancel(plan);
                }}
              >
                {plan.state === "waiting"
                  ? zh
                    ? "停止等待"
                    : "Stop waiting"
                  : zh
                    ? "停止计划"
                    : "Stop plan"}
              </Button>
            )}
          </div>
        ))}
        <Expandable
          title={
            <>
              {zh ? "旧版关联报告" : "Legacy binding report"} · {legacy.length}
            </>
          }
        >
          {legacy.map((item, i) => (
            <div key={i} className={s.line}>
              <Link href={"/workspace?selected=" + item.cert}>
                {item.name} · {item.site}
              </Link>
              <small>
                {item.listener} · {item.task ? item.minutes + " min" : zh ? "直绑" : "Direct"} ·{" "}
                {item.enabled ? (zh ? "已启用" : "Enabled") : zh ? "已停用" : "Disabled"}
              </small>
              {item.conflict && <b className={w.warn}>{zh ? "绑定冲突" : "Conflicting bindings"}</b>}
            </div>
          ))}
        </Expandable>
      </Card>
      <ResourceModal
        title={cancel ? (zh ? "停止计划" : "Stop plan") : zh ? "确认接管计划" : "Confirm plan"}
        isOpen={!!preview || !!cancel}
        onOpenChange={(value) => {
          if (!value && !pending) {
            setCancel(undefined);
            setPreview(undefined);
            setError("");
          }
        }}
        footer={
          <>
            <ModalCancelButton
              onPress={() => {
                if (!pending) {
                  setPreview(undefined);
                  setCancel(undefined);
                }
              }}
            />
            <Button isDisabled={pending} onPress={cancel ? stop : confirm}>
              {cancel ? (zh ? "确认停止" : "Confirm stop") : zh ? "确认计划" : "Confirm plan"}
            </Button>
          </>
        }
      >
        <div className={s.dialog}>
          {cancel && (
            <p>
              {cancel.spec.sites.map((i) => i.id).join(" · ")} ·{" "}
              {zh
                ? "停止后保留现有云证书和监听器绑定。"
                : "Existing certificates and listeners stay unchanged."}
            </p>
          )}
          {preview && (
            <>
              <b>
                {modes[preview.spec.mode]} · {preview.spec.region}
              </b>
              <p>{impact(preview.spec.mode)}</p>
              <p>{preview.spec.input.domains?.join(" · ") || "—"}</p>
              {preview.spec.sites.map((site) => (
                <div key={site.id}>
                  {site.name} · {site.id} · {site.protocol} {site.port}
                  <p>
                    {zh ? "原证书" : "Current"} · {site.default} · {stamp(site.until)}
                  </p>
                  <small>SHA-256 · {site.fingerprint || "—"}</small>
                </div>
              ))}
              {preview.spec.mode !== "observe" && (
                <p>
                  {preview.spec.host} ·{" "}
                  {zh
                    ? "将为每个监听器新建一个部署目标，并开启只读检查。"
                    : "Create one deployment target per listener and enable read-only checks."}
                </p>
              )}
              {issue && (
                <p>
                  {preview.spec.input.name} · {issuers.find((a) => a.id === acme)?.name} /{" "}
                  {dns.find((a) => a.id === zone)?.name} · {zh ? "提前 30 天续期" : "30-day renewal window"}
                </p>
              )}
              {preview.spec.start && (
                <b>
                  {zh ? "首次签发时间" : "First issuance"} · {stamp(preview.spec.start)}
                </b>
              )}
              {preview.spec.mode !== "observe" && (
                <p>
                  {preview.spec.repair
                    ? zh
                      ? "允许定期纠偏"
                      : "Periodic repair enabled"
                    : zh
                      ? "仅随新版本自动部署"
                      : "Deploy new versions only"}
                </p>
              )}
              <small>
                {zh ? "预览有效期至" : "Preview expires"} · {stamp(preview.expires)}
              </small>
            </>
          )}
          {alert}
        </div>
      </ResourceModal>
    </div>
  );
}
