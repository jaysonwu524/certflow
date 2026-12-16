"use client";
import { SelectField } from "@/components/ui/select-field";
import { siteProblem, siteStatus } from "@/lib/site-status";
import { formatDate, formatDateTime } from "@/lib/presentation";
import { translateErrorCode } from "@/lib/error-message";
import Link from "@/components/ui/app-link";
import { useState, useEffect } from "react";
import { usePathname, useSearchParams, useRouter } from "next/navigation";
import { Globe, Plus } from "lucide-react";
import { Button, Card, Form, Input, TextField, Label, Link as HeroLink, ListBox, Alert } from "@heroui/react";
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
    <Card className="flow-panel flow-stack">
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
                <Link href={"/workspace?selected=" + site.certificateId + "&site=" + site.id}>
                  {site.certificateName} ↗
                </Link>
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
    </Card>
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
  return result?.url === url ? { ...result, loading: false } : { items: [], error: "", loading: !!url };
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
      <Form id="site-form" onSubmit={save} className="flow-stack">
        <TextField className="field" isRequired name="name">
          <Label>{zh ? "网站名称" : "Site name"}</Label>
          <Input defaultValue={site?.name} placeholder={zh ? "官方网站" : "Company website"} />
        </TextField>
        {!site ? (
          <div className="field-grid">
            <div className="field">
              <SelectField
                isRequired
                value={cloud}
                onChange={(value) => {
                  setCloud(value);
                  setRegion("");
                  setAlb("");
                  setListener("");
                }}
                label={t("nav.credentials")}
                placeholder="—"
              >
                {credentials.map((c) => (
                  <ListBox.Item key={c.id} id={c.id} textValue={c.name}>
                    {c.name}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
              <HeroLink href="/cloud-credentials" target="_blank" rel="noreferrer">
                {zh ? "配置阿里云凭证 ↗" : "Connect Aliyun ↗"}
              </HeroLink>
            </div>
            <div className="field">
              <SelectField
                isDisabled={!cloud || !regions.items.length}
                value={region}
                onChange={(value) => {
                  setRegion(value);
                  setAlb("");
                  setListener("");
                }}
                label={zh ? "地域" : "Region"}
                placeholder={
                  regions.loading
                    ? zh
                      ? "读取中…"
                      : "Loading…"
                    : cloud && !regions.items.length
                      ? zh
                        ? "暂无可用选项"
                        : "No options"
                      : "—"
                }
              >
                {regions.items.map((r) => (
                  <ListBox.Item key={r.id} id={r.id} textValue={r.name || r.id}>
                    {r.name || r.id}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
            </div>
            <div className="field">
              <SelectField
                isDisabled={!region || !balancers.items.length}
                value={alb}
                onChange={(value) => {
                  setAlb(value);
                  setListener("");
                }}
                label="ALB"
                placeholder={
                  balancers.loading
                    ? zh
                      ? "读取中…"
                      : "Loading…"
                    : region && !balancers.items.length
                      ? zh
                        ? "暂无可用选项"
                        : "No options"
                      : "—"
                }
              >
                {balancers.items.map((b) => (
                  <ListBox.Item key={b.id} id={b.id} textValue={b.name || b.id}>
                    {b.name || b.id}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
            </div>
            <div className="field">
              <SelectField
                isDisabled={!alb || !listeners.items.length}
                value={listener}
                onChange={(value) => setListener(value)}
                label={zh ? "监听器" : "Listener"}
                placeholder={
                  listeners.loading
                    ? zh
                      ? "读取中…"
                      : "Loading…"
                    : alb && !listeners.items.length
                      ? zh
                        ? "暂无可用选项"
                        : "No options"
                      : "—"
                }
              >
                {listeners.items
                  .filter((l) => ["HTTPS", "QUIC"].includes(l.protocol))
                  .map((l) => (
                    <ListBox.Item
                      key={l.id}
                      id={l.id}
                      textValue={[l.protocol, l.port, l.description || l.id].join(" · ")}
                    >
                      {[l.protocol, l.port, l.description || l.id].join(" · ")}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
              </SelectField>
            </div>
          </div>
        ) : (
          <small>
            {site.regionId} · {site.listenerProtocol} · {site.listenerId} ·{" "}
            {site.listenerBound ? (zh ? "监听器已绑定证书" : "Listener linked") : zh ? "未绑定" : "Unlinked"}
          </small>
        )}
        <TextField className="field" name="hostname" pattern="[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}">
          <Label>{zh ? "HTTPS 验证域名（可选）" : "HTTPS hostname (optional)"}</Label>
          <Input placeholder="www.example.com" defaultValue={site?.hostname} />
          <small>
            {zh
              ? "仅用于直连公网 HTTPS 443 核对指纹。使用 CDN、QUIC 或其他端口时留空。"
              : "For direct public HTTPS on port 443. Leave empty for CDN, QUIC or other ports."}
          </small>
        </TextField>
        {message ? (
          <Alert status="danger" role="alert" className="form-error">
            <Alert.Content>{message}</Alert.Content>
          </Alert>
        ) : null}
      </Form>
    </ResourceModal>
  );
}
