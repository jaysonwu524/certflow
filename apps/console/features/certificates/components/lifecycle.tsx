"use client";
import { SelectField } from "@/components/ui/select-field";
import Link from "@/components/ui/app-link";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button, ListBox, Alert } from "@heroui/react";
import { Globe, ShieldCheck } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import type { Certificate, CertificateRelations, DeploymentTarget, CertificateVersion } from "@/lib/api";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import { translateErrorCode } from "@/lib/error-message";
import { formatDate, formatDateTime } from "@/lib/presentation";

export function Lifecycle({
  certificate,
  relations,
  targets,
  versions,
  reload,
}: {
  certificate: Certificate;
  relations: CertificateRelations;
  targets: DeploymentTarget[];
  versions: CertificateVersion[] | null;
  reload: () => void;
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [target, setTarget] = useState("");
  const renew = relations.automations
    .filter((a) => a.enabled && a.actionType === "renew_certificate")
    .sort((a, b) => Date.parse(a.nextRunAt) - Date.parse(b.nextRunAt))[0];
  const available = targets.filter(
    (t) =>
      t.status === "active" && !t.listenerBound && !relations.deployments.some((d) => d.targetId === t.id),
  );
  const [dialog, setDialog] = useState<{
    action: string;
    targetId?: string;
    currentId?: string;
    versionId?: string;
    message: string;
  }>();
  const [now] = useState(() => Date.now());
  const currentVersion = versions?.find((v) => v.isCurrent);
  const previous = versions?.find(
    (v) =>
      currentVersion &&
      Date.parse(v.issuedAt) < Date.parse(currentVersion.issuedAt) &&
      !v.revokedAt &&
      Date.parse(v.notAfter) > now &&
      Date.parse(v.notBefore) <= now,
  );
  const actions: Record<string, string> = zh
    ? { rollback: "回滚至上一有效版本", attach: "绑定并同步", disable: "关闭自动续期", detach: "解绑网站" }
    : {
        rollback: "Roll back to previous valid version",
        attach: "Link and sync",
        disable: "Disable auto-renewal",
        detach: "Unlink site",
      };
  function change(action: string, targetId?: string) {
    setError("");
    const site = targets.find((item) => item.id === targetId)?.name ?? "";
    const messages: Record<string, string> = zh
      ? {
          attach: `将向「${site}」同步证书并替换监听器默认证书，共享该监听器的网站都会受到影响。`,
          detach: `停止向「${site}」同步。已安装的证书会保留。`,
          disable: "将取消排队中的自动续期，已经开始的签发会继续。",
          rollback: `切换到指纹 ${previous?.fingerprint.slice(0, 16)}… 的证书，有效期至 ${formatDate(previous?.notAfter ?? null, locale)}。所有自动同步网站将重新部署，自动续期设置保持不变。`,
        }
      : {
          attach: `Replace the default certificate on ${site}. This affects all sites sharing this listener.`,
          detach: `Stop syncing ${site}. Its installed certificate stays in place.`,
          disable: "Queued automatic renewals will be cancelled. In-flight orders will continue.",
          rollback: `Switch to ${previous?.fingerprint.slice(0, 16)}… valid until ${formatDate(previous?.notAfter ?? null, locale)}. All automatic sites will be redeployed. Renewal settings stay unchanged.`,
        };
    if (messages[action])
      setDialog({
        action,
        targetId,
        message: messages[action],
        ...(action === "rollback" ? { currentId: currentVersion?.id, versionId: previous?.id } : {}),
      });
    else void submit(action, targetId);
  }
  async function submit(action: string, targetId?: string, currentId?: string, versionId?: string) {
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${certificate.id}/lifecycle`, {
        method: "POST",
        body: { action, targetId, currentId, versionId },
      });
      setTarget("");
      reload();
      router.refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setDialog(undefined);
      setPending(false);
    }
  }
  const verification: Record<string, string> = zh
    ? {
        verified: "HTTPS 验证通过",
        unavailable: "无法验证 HTTPS",
        mismatch: "公网证书指纹不一致",
        uncovered: "证书未覆盖验证域名",
      }
    : {
        verified: "HTTPS verified",
        unavailable: "HTTPS check unavailable",
        mismatch: "Different public certificate",
        uncovered: "Hostname not covered",
      };
  return (
    <section className="flow-stack">
      <div className="flow-row flow-policy">
        <ShieldCheck size={18} />
        <div>
          <strong>
            {zh ? "自动续期" : "Auto-renew"} · {renew ? (zh ? "已开启" : "On") : zh ? "已关闭" : "Off"}
          </strong>
          <small>
            {certificate.validationMode === "manual"
              ? zh
                ? "手动 DNS 需要人工验证"
                : "Manual DNS requires your action"
              : renew
                ? (zh ? "下次计划检查 " : "Next check ") + formatDateTime(renew.nextRunAt, locale)
                : zh
                  ? "需手动续签"
                  : "Manual renewal required"}
          </small>
        </div>
        <Button
          size="sm"
          variant="secondary"
          isDisabled={pending || (!renew && certificate.validationMode === "manual")}
          onPress={() => change(renew ? "disable" : "enable")}
        >
          {renew ? (zh ? "关闭" : "Disable") : zh ? "开启" : "Enable"}
        </Button>
      </div>
      <div>
        <div className="flow-heading">
          <h2>
            {zh ? "关联网站" : "Linked sites"} · {relations.deployments.length}
          </h2>
          <Link href="/sites">{zh ? "管理网站" : "Manage sites"}</Link>
        </div>
        {relations.deployments.map((d) => {
          const busy = ["queued", "running"].includes(d.status);
          const current = !!certificate.fingerprint && d.fingerprint === certificate.fingerprint;
          return (
            <div key={d.targetId} className="flow-row">
              <Globe size={16} />
              <div>
                <strong>{d.targetName}</strong>
                <small>
                  {busy
                    ? zh
                      ? "同步中"
                      : "Syncing"
                    : d.status === "failed"
                      ? zh
                        ? "同步失败"
                        : "Sync failed"
                      : current
                        ? zh
                          ? "已部署当前版本"
                          : "Current version deployed"
                        : zh
                          ? "待同步"
                          : "Pending"}{" "}
                  · {(current && verification[d.verification]) || (zh ? "HTTPS 未验证" : "HTTPS unverified")}
                </small>
                {!d.autoDeploy ? <small>{zh ? "仅手动同步" : "Manual sync only"}</small> : null}
                {d.lastDeployedAt ? (
                  <small>
                    {d.hostname ? d.hostname + " · " : ""} {formatDateTime(d.lastDeployedAt, locale)} ·{" "}
                    {d.fingerprint?.slice(0, 12)}
                  </small>
                ) : null}
                {d.lastError ? (
                  <small className="table-error">{translateErrorCode(d.errorCode, d.lastError, t)}</small>
                ) : null}
              </div>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={pending || busy || !certificate.fingerprint}
                onPress={() => change("sync", d.targetId)}
              >
                {d.status === "failed" ? (zh ? "重试" : "Retry") : zh ? "同步" : "Sync"}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                isDisabled={pending || busy}
                onPress={() => change("detach", d.targetId)}
              >
                {zh ? "解绑" : "Unlink"}
              </Button>
            </div>
          );
        })}
        {available.length ? (
          <div className="flow-row">
            <div className="field">
              <SelectField
                aria-label={zh ? "选择网站" : "Select site"}
                value={target}
                onChange={(value) => setTarget(value)}
                placeholder={zh ? "选择网站" : "Select site"}
              >
                {available.map((site) => (
                  <ListBox.Item
                    key={site.id}
                    id={site.id}
                    textValue={[site.name, site.hostname || site.listenerId].join(" · ")}
                  >
                    {[site.name, site.hostname || site.listenerId].join(" · ")}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
            </div>
            <Button
              size="sm"
              variant="secondary"
              isDisabled={pending || !available.some((site) => site.id === target)}
              onPress={() => change("attach", target)}
            >
              {zh ? "绑定网站" : "Link site"}
            </Button>
          </div>
        ) : null}
      </div>
      {previous ? (
        <div className="flow-row">
          <div>
            <strong>{zh ? "上一有效版本" : "Previous valid version"}</strong>
            <small>
              {formatDate(previous.notAfter, locale)} · {previous.fingerprint.slice(0, 12)}
            </small>
          </div>
          <Button size="sm" variant="secondary" isDisabled={pending} onPress={() => change("rollback")}>
            {zh ? "回滚" : "Roll back"}
          </Button>
        </div>
      ) : null}
      <ResourceModal
        size="compact"
        isOpen={!!dialog}
        title={dialog ? actions[dialog.action] : ""}
        onOpenChange={(open) => {
          if (!open && !pending) setDialog(undefined);
        }}
        footer={
          <>
            <ModalCancelButton
              onPress={() => {
                if (!pending) setDialog(undefined);
              }}
            />
            <Button
              variant={dialog?.action === "attach" ? "primary" : "danger"}
              isDisabled={pending}
              onPress={() =>
                dialog && submit(dialog.action, dialog.targetId, dialog.currentId, dialog.versionId)
              }
            >
              {pending ? (zh ? "处理中" : "Working…") : zh ? "确认" : "Confirm"}
            </Button>
          </>
        }
      >
        <p className="confirm-copy">{dialog?.message}</p>
      </ResourceModal>
      {error ? (
        <Alert status="danger" className="form-error" role="alert">
          <Alert.Content>{error}</Alert.Content>
        </Alert>
      ) : null}
    </section>
  );
}
