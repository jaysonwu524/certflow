"use client";

import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Button, Alert, ListBox } from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import type { CheckLayer, WorkspaceCertificate, WorkspaceSite } from "@/lib/api";
import { apiRequest } from "@/lib/api-client";
import { formatDateTime, formatDate } from "@/lib/presentation";
import s from "./controls.module.css";
import w from "./workspace.module.css";

export function checkLabel(status: string, zh: boolean) {
  const labels: Record<string, [string, string]> = {
    verified: ["已验证", "Verified"],
    match: ["匹配", "Match"],
    partial: ["部分生效", "Partial"],
    incomplete: ["覆盖不完整", "Incomplete"],
    different: ["证书不同", "Different certificate"],
    invalid: ["证书无效", "Invalid certificate"],
    unreachable: ["不可达", "Unreachable"],
    timeout: ["超时", "Timed out"],
    not_checked: ["未检查", "Not checked"],
    independent: ["独立证书有效", "Valid separate certificate"],
    unsupported: ["暂不支持", "Unsupported"],
    stale: ["证据已过期", "Stale evidence"],
    unavailable: ["验证不可用", "Unavailable"],
    mismatch: ["不一致", "Mismatch"],
  };
  return labels[status]?.[zh ? 0 : 1] ?? (zh ? "未验证" : "Unverified");
}

export function Layer({ label, layer }: { label: string; layer: CheckLayer }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const summary = (
    <>
      {label} · <b>{checkLabel(layer.status, zh)}</b>
      {layer.total > 0 && ` · ${layer.matched}/${layer.total} ${zh ? "指纹匹配" : "matching"}`}
    </>
  );
  if (!layer.addresses?.length) return <p>{summary}</p>;
  return (
    <Expandable open={layer.status === "partial" || layer.status === "invalid"} title={summary}>
      {layer.total > 32 && <p>{zh ? "仅检查前 32 个地址。" : "Limited to the first 32 addresses."}</p>}
      {layer.addresses.map((a, index) => (
        <div className={s.address} key={index}>
          <code>{a.address || (zh ? "未检查的地址" : "Unchecked address")}</code>
          <span className={a.status === "match" ? w.ok : layer.status === "independent" ? undefined : w.warn}>
            {checkLabel(a.status, zh)}
          </span>
          <span>{a.until && formatDate(a.until, locale) + (zh ? " 到期" : " expiry")}</span>
          {a.fingerprint && <code title={a.fingerprint}>{a.fingerprint.slice(0, 12)}…</code>}
        </div>
      ))}
    </Expandable>
  );
}

export function SiteCheckPanel({ cert, site }: { cert: WorkspaceCertificate; site: WorkspaceSite }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState(site.check?.mode || "unknown");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const plan = site.check;
  const report = plan?.report;
  useEffect(() => {
    if (!plan?.pending) return;
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") router.refresh();
    }, 5000);
    return () => clearInterval(timer);
  }, [plan?.pending, router]);
  async function send(settings: boolean) {
    if (pending) return;
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${cert.id}/checks`, {
        method: "POST",
        body: { targetId: site.id, mode: settings ? mode : "" },
      });
      setOpen(false);
      router.refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setPending(false);
    }
  }
  if (!site.hostname)
    return <p>{zh ? "配置业务域名后可开启分层验证。" : "Set a site hostname to enable verification."}</p>;
  const settings = plan ? (zh ? "验证设置" : "Check settings") : zh ? "开启分层验证" : "Enable verification";
  return (
    <div className={s.evidence}>
      {report && (
        <>
          <p>
            {zh ? "云端默认绑定" : "Default binding"} · <b>{checkLabel(report.binding, zh)}</b>
          </p>
          <Layer label={zh ? "ALB 直连" : "ALB origin"} layer={report.origin} />
          <Layer label={zh ? "公网 HTTPS" : "Public HTTPS"} layer={report.public} />
          <small>
            {zh ? "本轮检查" : "Checked"} · {formatDateTime(plan.checked, locale)}
            {plan.expired && <b className={w.warn}> · {checkLabel("stale", zh)}</b>}
          </small>
          {report.origin.status === "partial" && (
            <p>
              {zh
                ? "传播期间会自动复查，持续 15 分钟仍不一致才告警。"
                : "Checks repeat during propagation. Persistent differences alert after 15 minutes."}
            </p>
          )}
        </>
      )}
      {plan && !site.paused && (
        <p>
          {plan.pending
            ? zh
              ? "正在验证…"
              : "Checking…"
            : (zh ? "下次检查" : "Next check") + " · " + formatDateTime(plan.next, locale)}
        </p>
      )}
      {cert.canManage && cert.notAfter && !site.paused && (
        <div className={s.tools}>
          {plan && (
            <Button
              variant="ghost"
              className={s.action}
              isDisabled={pending || plan.pending}
              onPress={() => send(false)}
            >
              {zh ? "重新验证" : "Verify again"}
            </Button>
          )}
          <Button
            variant="ghost"
            className={s.action}
            isDisabled={pending}
            onPress={() => {
              setMode(plan?.mode || "unknown");
              setError("");
              setOpen(true);
            }}
          >
            {settings}
          </Button>
        </div>
      )}
      {!open && error && (
        <Alert status="warning" className={w.warn} role="alert">
          <Alert.Content>{error}</Alert.Content>
        </Alert>
      )}
      <ResourceModal
        size="compact"
        isOpen={open}
        title={settings}
        onOpenChange={(v) => {
          if (!pending) setOpen(v);
        }}
        footer={
          <>
            <ModalCancelButton onPress={() => setOpen(false)} />
            <Button isDisabled={pending} onPress={() => send(true)}>
              {zh ? "确认" : "Confirm"}
            </Button>
          </>
        }
      >
        <div className={s.dialog}>
          <b>
            {site.hostname} · {site.listener}
          </b>
          <p>
            {zh
              ? "只读核对默认绑定、ALB 直连与公网 HTTPS。立即检查，之后每 6 小时及部署后复查。不会更换证书。"
              : "Read the default binding and check origin and public HTTPS now, after deployment and every six hours. No certificate changes."}
          </p>
          <SelectField
            value={mode}
            onChange={(value) => setMode(value)}
            label={zh ? "公网证书策略" : "Public certificate policy"}
          >
            <ListBox.Item id="unknown" textValue={zh ? "未知，仅展示指纹差异" : "Unknown · show differences"}>
              {zh ? "未知，仅展示指纹差异" : "Unknown · show differences"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            <ListBox.Item
              id="direct"
              textValue={zh ? "直连，要求指纹一致" : "Direct · require same fingerprint"}
            >
              {zh ? "直连，要求指纹一致" : "Direct · require same fingerprint"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            <ListBox.Item
              id="independent"
              textValue={zh ? "CDN 或代理，允许独立证书" : "CDN or proxy · allow separate certificate"}
            >
              {zh ? "CDN 或代理，允许独立证书" : "CDN or proxy · allow separate certificate"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {plan && (
              <ListBox.Item id="off" textValue={zh ? "关闭分层验证" : "Disable verification"}>
                {zh ? "关闭分层验证" : "Disable verification"}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            )}
          </SelectField>
          {error && (
            <Alert status="danger" role="alert">
              <Alert.Content>{error}</Alert.Content>
            </Alert>
          )}
        </div>
      </ResourceModal>
    </div>
  );
}
