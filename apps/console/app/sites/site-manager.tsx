"use client";
import { siteProblem, siteStatus } from "@/lib/site-status";
import { formatDate, formatDateTime } from "@/lib/presentation";
import { translateErrorCode } from "@/lib/error-message";
import Link from "next/link";
import { useState, useEffect } from "react";
import { usePathname, useSearchParams, useRouter } from "next/navigation";
import { Globe, Plus } from "lucide-react";
import { Button } from "@heroui/react";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import type { DeploymentTarget, CloudCredential, ALBRegion, ALBLoadBalancer, ALBListener } from "@/lib/api";

type Props = { sites: DeploymentTarget[]; credentials: CloudCredential[] };
export function SiteManager({ sites, credentials }: Props) {
  const router = useRouter();
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const path = usePathname();
  const [open, setOpen] = useState(useSearchParams().has("new"));
  const [editing, setEditing] = useState<DeploymentTarget>();
  function close() {
    setOpen(false);
    setEditing(undefined);
    router.replace(path);
    router.refresh();
  }
  return (
    <section className="flow-panel flow-stack">
      <div className="flow-heading">
        <h2>
          {zh ? "已连接的网站" : "Connected sites"} · {sites.length}
        </h2>
        <Button variant="primary" size="sm" onPress={() => setOpen(true)}>
          <Plus size={16} />
          {zh ? "连接网站" : "Connect site"}
        </Button>
      </div>
      {sites.map((site) => (
        <div className="flow-row site-row" key={site.id}>
          <Globe size={18} />
          <div>
            <strong>{site.name}</strong>
            <small>
              {site.hostname || (zh ? "未配置 HTTPS 验证" : "No HTTPS check")} · {site.regionId} ·{" "}
              {site.listenerProtocol} · {site.listenerId}
            </small>
            {site.certificateId ? (
              <>
                <Link href={"/workspace?selected=" + site.certificateId + "&site=" + site.id}>{site.certificateName} ↗</Link>
                <small>
                  {zh ? "当前证书到期" : "Certificate expiry"} · {formatDate(site.notAfter, locale)}
                  {site.installedUntil && site.notAfter !== site.installedUntil
                    ? " · " +
                      (zh ? "网站证书到期 " : "Installed expiry ") +
                      formatDate(site.installedUntil, locale)
                    : ""}
                </small>
              </>
            ) : null}
          </div>
          <div>
            <strong data-tone={siteProblem(site) ? "bad" : ""}>{siteStatus(site, zh)}</strong>
            {site.certificateId ? (
              <small>
                {site.autoDeploy ? (zh ? "自动同步" : "Auto-sync") : zh ? "仅手动同步" : "Manual only"}
                {site.deployedAt ? (
                  <>
                    <br />
                    {zh ? "最近同步或核对" : "Last sync or check"} · {formatDateTime(site.deployedAt, locale)}
                  </>
                ) : null}
              </small>
            ) : null}
            {site.checkedAt ? (
              <small>
                {zh ? "HTTPS 检查" : "HTTPS check"} · {formatDateTime(site.checkedAt, locale)}
              </small>
            ) : null}
            {site.syncStatus === "failed" && site.errorCode ? (
              <small className="table-error">{translateErrorCode(site.errorCode, t("site.failed"), t)}</small>
            ) : null}
            {siteProblem(site) ? (
              <Link href={"/certificates?selected=" + site.certificateId}>
                {zh ? "查看原因与重试" : "Review and retry"} →
              </Link>
            ) : null}
          </div>
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              setEditing(site);
              setOpen(true);
            }}
          >
            {zh ? "编辑" : "Edit"}
          </Button>
        </div>
      ))}
      {!sites.length ? (
        <p>
          {zh
            ? "连接一个阿里云 ALB 监听器，申请证书时就能直接选择网站。"
            : "Connect an Aliyun ALB listener to select a site during issuance."}
        </p>
      ) : null}
      <Link href="/certificates">{zh ? "前往证书管理绑定关系 →" : "Manage bindings in Certificates →"}</Link>
      {open ? <SiteForm credentials={credentials} site={editing} close={close} /> : null}
    </section>
  );
}

function useOptions<T>(url: string) {
  const [result, setResult] = useState<{ url: string; items: T[]; error: string }>();
  useEffect(() => {
    if (!url) return;
    const controller = new AbortController();
    apiRequest<{ data: T[] }>(url, { signal: controller.signal })
      .then(({ data }) => setResult({ url, items: data || [], error: "" }))
      .catch((e) => {
        if (!controller.signal.aborted) setResult({ url, items: [], error: e.message });
      });
    return () => controller.abort();
  }, [url]);
  return result?.url === url ? result : { items: [], error: "" };
}

function SiteForm({
  credentials,
  site,
  close,
}: {
  credentials: CloudCredential[];
  site?: DeploymentTarget;
  close: () => void;
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const [cloud, setCloud] = useState(
    site?.cloudCredentialId || (credentials.length === 1 ? credentials[0].id : ""),
  );
  const [region, setRegion] = useState(site?.regionId || "");
  const [alb, setAlb] = useState(site?.loadBalancerId || "");
  const [listener, setListener] = useState(site?.listenerId || "");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const base = `/api/cloud-credentials/${cloud}/alb`;
  const regions = useOptions<ALBRegion>(cloud && !site ? base + "/regions" : "");
  const balancers = useOptions<ALBLoadBalancer>(
    region && !site ? `${base}/load-balancers?regionId=${encodeURIComponent(region)}` : "",
  );
  const listeners = useOptions<ALBListener>(
    alb && !site ? `${base}/load-balancers/${alb}/listeners?regionId=${encodeURIComponent(region)}` : "",
  );
  const message = error || regions.error || balancers.error || listeners.error;
  async function save(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (pending) return;
    const data = new FormData(e.currentTarget);
    setPending(true);
    setError("");
    try {
      await apiRequest(site ? "/api/deployment-targets/" + site.id : "/api/deployment-targets", {
        method: site ? "PATCH" : "POST",
        body: {
          name: String(data.get("name")).trim(),
          hostname: String(data.get("hostname") || "")
            .trim()
            .toLowerCase(),
          cloudCredentialId: cloud,
          regionId: region,
          loadBalancerId: alb,
          listenerId: listener,
        },
      });
      close();
    } catch (err) {
      setError((err as Error).message);
      setPending(false);
    }
  }
  return (
    <ResourceModal
      isOpen
      title={site ? site.name : zh ? "连接网站" : "Connect site"}
      onOpenChange={(open) => {
        if (!pending && !open) close();
      }}
      footer={
        <>
          <ModalCancelButton onPress={close} />
          <Button variant="primary" form="site-form" type="submit" isDisabled={!listener || pending}>
            {zh ? "保存" : "Save"}
          </Button>
        </>
      }
    >
      <form id="site-form" onSubmit={save} className="flow-stack">
        <label className="field">
          {zh ? "网站名称" : "Site name"}
          <input
            name="name"
            required
            defaultValue={site?.name}
            placeholder={zh ? "官方网站" : "Company website"}
          />
        </label>
        {!site ? (
          <div className="field-grid">
            <label className="field">
              {t("nav.credentials")}
              <select
                required
                value={cloud}
                onChange={(e) => {
                  setCloud(e.target.value);
                  setRegion("");
                  setAlb("");
                  setListener("");
                }}
              >
                <option value="">—</option>
                {credentials.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
              <a href="/cloud-credentials" target="_blank" rel="noreferrer">
                {zh ? "配置阿里云凭证 ↗" : "Connect Aliyun ↗"}
              </a>
            </label>
            <label className="field">
              {zh ? "地域" : "Region"}
              <select
                disabled={!cloud}
                value={region}
                onChange={(e) => {
                  setRegion(e.target.value);
                  setAlb("");
                  setListener("");
                }}
              >
                <option value="">—</option>
                {regions.items.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name || r.id}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              ALB
              <select
                disabled={!region}
                value={alb}
                onChange={(e) => {
                  setAlb(e.target.value);
                  setListener("");
                }}
              >
                <option value="">—</option>
                {balancers.items.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name || b.id}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              {zh ? "监听器" : "Listener"}
              <select disabled={!alb} value={listener} onChange={(e) => setListener(e.target.value)}>
                <option value="">—</option>
                {listeners.items
                  .filter((l) => ["HTTPS", "QUIC"].includes(l.protocol))
                  .map((l) => (
                    <option key={l.id} value={l.id}>
                      {l.protocol} · {l.port} · {l.description || l.id}
                    </option>
                  ))}
              </select>
            </label>
          </div>
        ) : (
          <small>
            {site.regionId} · {site.listenerProtocol} · {site.listenerId} ·{" "}
            {site.listenerBound ? (zh ? "监听器已绑定证书" : "Listener linked") : zh ? "未绑定" : "Unlinked"}
          </small>
        )}
        <label className="field">
          {zh ? "HTTPS 验证域名（可选）" : "HTTPS hostname (optional)"}
          <input
            name="hostname"
            placeholder="www.example.com"
            defaultValue={site?.hostname}
            pattern="[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}"
          />
          <small>
            {zh
              ? "仅用于直连公网 HTTPS 443 核对指纹。使用 CDN、QUIC 或其他端口时留空。"
              : "For direct public HTTPS on port 443. Leave empty for CDN, QUIC or other ports."}
          </small>
        </label>
        {message ? (
          <div role="alert" className="form-error">
            {message}
          </div>
        ) : null}
      </form>
    </ResourceModal>
  );
}
