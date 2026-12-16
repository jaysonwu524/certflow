"use client";

import { SelectField } from "@/components/ui/select-field";
import { useState } from "react";
import { useRouter } from "next/navigation";
import {
  Button,
  Spinner,
  toast,
  Input,
  Label,
  ListBox,
  Link as HeroLink,
  Switch,
  Alert,
} from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import { apiRequest } from "@/lib/api-client";
import { coversHost } from "@/lib/certificate-domains";
import type {
  WorkspaceCertificate,
  WorkspaceSite,
  CertificateVersion,
  DeploymentTarget,
  CloudCredential,
} from "@/lib/api";
import { formatDate } from "@/lib/presentation";
import s from "./controls.module.css";

type Action = "enable" | "disable" | "attach" | "sync" | "pause" | "resume" | "rollback" | "detach";

export function LifecycleButton({
  cert,
  site,
  action,
}: {
  cert: WorkspaceCertificate;
  site?: WorkspaceSite;
  action: Action;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(0);
  const [pending, setPending] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [days, setDays] = useState("");
  const [targets, setTargets] = useState<DeploymentTarget[]>([]);
  const [versions, setVersions] = useState<CertificateVersion[]>([]);
  const [id, setId] = useState("");
  const [auto, setAuto] = useState(true);
  if (!cert.canManage) return null;
  const label = {
    enable: cert.nextCheck ? (zh ? "调整续期" : "Edit renewal") : zh ? "开启续期" : "Enable renewal",
    disable: zh ? "暂停续期" : "Pause renewal",
    detach: zh ? "解除关联" : "Unlink site",
    attach: zh ? "关联网站" : "Link site",
    sync:
      site?.syncStatus === "failed" ? (zh ? "重试此站" : "Retry site") : zh ? "同步证书" : "Sync certificate",
    pause: zh ? "暂停部署" : "Pause deployment",
    resume: zh ? "恢复部署" : "Resume deployment",
    rollback: zh ? "回滚证书" : "Roll back",
  }[action];
  const current = versions.find((v) => v.isCurrent);
  const previous =
    current &&
    versions.find(
      (v) =>
        !v.revokedAt &&
        Date.parse(v.issuedAt) < Date.parse(current.issuedAt) &&
        Date.parse(v.notBefore) <= now &&
        Date.parse(v.notAfter) > now,
    );
  const target = targets.find((t) => t.id === id);
  const allowed =
    !loading &&
    (action !== "attach" || target) &&
    (action !== "rollback" || previous) &&
    (action !== "enable" || (Number.isInteger(+days) && +days >= 1 && +days <= 90));
  const impact = zh
    ? "同步会替换该 ALB 监听器的默认证书，影响共用监听器的所有域名。"
    : "Sync replaces the default ALB certificate for every domain sharing this listener.";
  const message = {
    enable: zh
      ? "到达续期窗口后，计划检查将发起续期。已有策略的检查周期保持不变。"
      : "Scheduled checks renew within this window. Existing intervals are preserved.",
    disable: zh
      ? "暂停这张证书的全部自动续期策略。正在签发的订单和网站部署设置保持不变。"
      : "Pause all renewal policies for this certificate. In-flight orders and site deployment settings stay unchanged.",
    detach: zh
      ? "停止此站的部署和检查，移除这张证书与该站点的所有启用关联。仅含此站的部署策略会停用。云端证书、监听器绑定及证书续期保持不变。"
      : "Stop checks and deployment for this site. Remove active links to this certificate and retire deployment policies with no other sites. Cloud bindings and renewal stay unchanged.",
    attach: auto
      ? (zh
          ? "已有证书将立即同步，以后签发时自动部署。"
          : "Sync the current certificate and deploy future versions automatically. ") + impact
      : zh
        ? "仅建立关联，以后需手动发起同步。"
        : "Link only. Sync manually when needed.",
    sync: impact,
    pause: zh
      ? "暂停此站的自动部署和巡检，保留当前绑定。同一策略的其他网站和证书续期照常运行。"
      : "Pause deployment and inspections for this site. Keep the binding, other sites and renewal unchanged.",
    resume: zh
      ? "恢复该站的自动部署与定期巡检。后续同步可能替换监听器的默认证书。"
      : "Resume automatic deployment and periodic checks. Future syncs may replace the listener’s default certificate.",
    rollback: zh
      ? "切换到上一有效版本，并重新执行自动部署和云端上传策略。续期设置不变。"
      : "Restore the previous valid version and rerun automatic deployments and upload policies. Renewal stays unchanged.",
  }[action];
  async function show() {
    setNow(Date.now());
    setError("");
    setId("");
    setDays(String(cert.renewBeforeDays));
    setAuto(true);
    setVersions([]);
    setTargets([]);
    setOpen(true);
    if (action !== "attach" && action !== "rollback") return;
    setLoading(true);
    try {
      if (action === "attach") {
        const [list, cloud] = await Promise.all([
          apiRequest<{ data: DeploymentTarget[] }>("/api/deployment-targets?scope=mine"),
          apiRequest<{ data: CloudCredential[] }>("/api/cloud-credentials?scope=mine"),
        ]);
        setTargets(
          list.data.filter(
            (t) =>
              !t.listenerBound &&
              t.status === "active" &&
              (!t.hostname || coversHost(cert.domains, t.hostname)) &&
              cloud.data.some((c) => c.id === t.cloudCredentialId && c.status === "active"),
          ),
        );
      } else {
        const result = await apiRequest<{ data: CertificateVersion[] }>(
          `/api/certificates/${cert.id}/versions`,
        );
        setVersions(result.data);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }
  async function confirm() {
    if (!allowed || pending) return;
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${cert.id}/lifecycle`, {
        method: "POST",
        body: {
          action: action === "attach" && !auto ? "attach_manual" : action,
          targetId: site?.id || target?.id,
          renewBeforeDays: action === "enable" ? Number(days) : undefined,
          currentId: current?.id,
          versionId: previous?.id,
        },
      });
      setOpen(false);
      router.refresh();
      toast.success(zh ? "操作已提交" : "Change submitted");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setPending(false);
    }
  }
  return (
    <>
      <Button
        variant="ghost"
        className={s.action}
        isDisabled={pending || loading || ["running", "queued"].includes(site?.syncStatus || "")}
        onPress={show}
      >
        {label}
      </Button>
      <ResourceModal
        size="compact"
        isOpen={open}
        onOpenChange={(value) => {
          if (!pending) setOpen(value);
        }}
        title={label}
        footer={
          <>
            <ModalCancelButton
              onPress={() => {
                if (!pending) setOpen(false);
              }}
            />
            <Button isDisabled={!allowed || pending} onPress={confirm}>
              {zh ? "确认" : "Confirm"}
            </Button>
          </>
        }
      >
        <div className={s.dialog}>
          <b>{[cert.name, site?.name, site?.listener].filter(Boolean).join(" · ")}</b>
          {loading ? (
            <p role="status">
              <Spinner size="sm" /> {zh ? "正在加载…" : "Loading…"}
            </p>
          ) : (
            <>
              {action === "enable" && (
                <div className="number-input">
                  <Label htmlFor="renewal-days">
                    {zh ? "到期前天数（1–90）" : "Days before expiry (1–90)"}
                  </Label>
                  <Input
                    id="renewal-days"
                    type="number"
                    min={1}
                    max={90}
                    value={days}
                    onChange={(e) => setDays(e.target.value)}
                  />
                </div>
              )}
              {action === "attach" && (
                <>
                  {targets.length ? (
                    <SelectField
                      value={id}
                      onChange={(value) => setId(value)}
                      label={zh ? "选择网站" : "Choose a site"}
                      placeholder="—"
                    >
                      {targets.map((t) => (
                        <ListBox.Item
                          key={t.id}
                          id={t.id}
                          textValue={[t.name, t.hostname || t.listenerId].join(" · ")}
                        >
                          {[t.name, t.hostname || t.listenerId].join(" · ")}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </SelectField>
                  ) : (
                    <HeroLink href="/sites" target="_blank" rel="noreferrer">
                      {zh ? "没有匹配且可用的网站，前往添加" : "No matching sites available. Add site"} ↗
                    </HeroLink>
                  )}
                  {target && (
                    <p>
                      {target.regionId} · {target.listenerId}
                    </p>
                  )}
                  <Switch isSelected={auto} onChange={(checked) => setAuto(checked)}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      {zh ? "自动部署" : "Automatic deployment"}
                    </Switch.Content>
                  </Switch>
                </>
              )}
              {action === "rollback" &&
                (previous ? (
                  <>
                    <p>
                      {formatDate(previous.notAfter, locale)} {zh ? "到期" : "expiry"} ·{" "}
                      {previous.fingerprint.slice(0, 16)}…
                    </p>
                    {cert.sites
                      .filter((t) => t.autoDeploy)
                      .map((t) => (
                        <p key={t.id}>
                          {t.name} · {t.listener}
                        </p>
                      ))}
                  </>
                ) : (
                  <p>{zh ? "暂无可回滚的有效版本。" : "No earlier valid version."}</p>
                ))}
              {action !== "rollback" || previous ? <p>{message}</p> : null}
            </>
          )}
          {error && (
            <Alert status="danger" role="alert">
              <Alert.Content>{error}</Alert.Content>
            </Alert>
          )}
        </div>
      </ResourceModal>
    </>
  );
}
