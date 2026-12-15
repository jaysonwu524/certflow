"use client";

import { useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { ArrowLeft, CheckCircle2, RotateCw } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import type { DeploymentTarget, DNSAccount } from "@/lib/api";
import { apiRequest } from "@/lib/api-client";
import { validateDomains, coversHost } from "@/lib/certificate-domains";
import w from "../workspace.module.css";
import s from "../controls.module.css";

type Account = Pick<DNSAccount, "id" | "name" | "allowedZones">;
type Site = DeploymentTarget & { cloud?: string };

function authorized(account: Account, domain: string) {
  const challenge = "_acme-challenge." + domain.replace(/^\*\./, "");
  return account.allowedZones?.some((zone) => {
    const suffix = zone.toLowerCase().replace(/\.$/, "");
    return challenge === suffix || challenge.endsWith("." + suffix);
  });
}

export function Application({
  issuers,
  accounts,
  sites,
  unavailable,
}: {
  issuers: { id: string; name: string }[];
  accounts: Account[];
  sites: Site[];
  unavailable: boolean;
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const [raw, setRaw] = useState("");
  const [name, setName] = useState("");
  const [acme, setAcme] = useState("");
  const [dns, setDns] = useState("");
  const [algorithm, setAlgorithm] = useState("ecdsa_p256");
  const [renew, setRenew] = useState(true);
  const [days, setDays] = useState("30");
  const [modes, setModes] = useState<Record<string, string>>({});
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const request = useRef({ body: "", key: "", busy: false });
  const domains = raw
    .toLowerCase()
    .split(/[\s,，]+/)
    .filter(Boolean)
    .map((d) => d.replace(/\.$/, ""));
  const invalid = validateDomains(domains, t);
  const matches = accounts.filter((a) => domains.every((d) => authorized(a, d)));
  const issuer =
    issuers.find((a) => a.id === acme) ?? (!acme && issuers.length === 1 ? issuers[0] : undefined);
  const account =
    accounts.find((a) => a.id === dns) ?? (!dns && matches.length === 1 ? matches[0] : undefined);
  const selected = sites.filter((site) => modes[site.id]);
  const automatic = selected.filter((site) => modes[site.id] === "auto");
  const reason = (site: Site) =>
    site.listenerBound
      ? zh
        ? "监听器已占用"
        : "Listener in use"
      : !site.cloud || site.status !== "active"
        ? zh
          ? "账户或网站不可用"
          : "Account or site unavailable"
        : site.hostname && !coversHost(domains, site.hostname)
          ? zh
            ? "域名未覆盖"
            : "Hostname not covered"
          : selected.some((other) => site.id !== other.id && site.listenerId === other.listenerId)
            ? zh
              ? "监听器重复"
              : "Duplicate listener"
            : "";
  const stale = Object.keys(modes).filter((id) => modes[id]).length !== selected.length;
  const valid =
    !!domains.length &&
    !invalid &&
    !!issuer &&
    !!account &&
    matches.includes(account) &&
    (!renew || (Number.isInteger(+days) && +days >= 1 && +days <= 90)) &&
    !stale &&
    !selected.some(reason);
  async function submit() {
    if (!valid || request.current.busy) return;
    const input = {
      name: name.trim() || domains[0],
      domains,
      acmeAccountId: issuer.id,
      defaultDnsAccountId: account.id,
      keyAlgorithm: algorithm,
      validationMode: "auto",
      autoRenew: renew,
      renewBeforeDays: renew ? +days : 30,
      deploymentTargetIds: automatic.map((a) => a.id).sort(),
      manualTargetIds: selected
        .filter((a) => modes[a.id] === "manual")
        .map((a) => a.id)
        .sort(),
    };
    const body = JSON.stringify(input);
    setError("");
    try {
      if (request.current.body !== body) request.current = { body, key: crypto.randomUUID(), busy: false };
      request.current.busy = true;
      setPending(true);
      const result = await apiRequest<{ id: string }>("/api/certificates", {
        method: "POST",
        body: { ...input, requestId: request.current.key },
      });
      router.replace("/workspace?selected=" + result.id);
      router.refresh();
    } catch (err) {
      request.current.busy = false;
      setPending(false);
      setError(err instanceof Error ? err.message : t("certificate.createFailed"));
    }
  }
  const configure = (href: string, text: string) => (
    <a href={href} target="_blank" rel="noreferrer">
      {text} ↗
    </a>
  );
  const renewal = renew
    ? zh
      ? `到期前 ${days} 天自动续期`
      : `Renew ${days} days before expiry`
    : zh
      ? "仅签发一次"
      : "Issue once";
  return (
    <div className={w.workspace}>
      <div className={w.heading}>
        <h1>{zh ? "申请证书" : "New certificate"}</h1>
        <div className={w.actions}>
          <Link href="/workspace">
            <ArrowLeft size={16} />
            {zh ? "证书托管" : "Workspace"}
          </Link>
          <button disabled={pending} onClick={() => router.refresh()}>
            <RotateCw size={15} />
            {zh ? "刷新账户" : "Refresh accounts"}
          </button>
        </div>
      </div>
      {unavailable && (
        <p className={w.warn} role="alert">
          {zh
            ? "部分账户暂时无法读取，请刷新账户后重试。"
            : "Some resources could not be loaded. Refresh accounts to retry."}
        </p>
      )}
      <div className={s.layout}>
        <fieldset disabled={pending} className={s.stack}>
          <section className={s.panel}>
            <h2>{zh ? "域名与验证" : "Domains and validation"}</h2>
            <label>
              {zh ? "证书域名" : "Domain names"}
              <textarea
                rows={3}
                value={raw}
                onChange={(e) => setRaw(e.target.value)}
                placeholder={"example.org\n*.example.org"}
                spellCheck={false}
                autoCapitalize="none"
              />
            </label>
            <small>
              {zh
                ? "多个域名用换行或逗号分隔。通配符只覆盖一级子域。"
                : "Separate domains by commas or lines. Wildcards cover one subdomain level."}
            </small>
            {invalid && (
              <p className={w.warn} role="alert">
                {invalid}
              </p>
            )}
            <div className={s.pair}>
              <div>
                <label>
                  ACME
                  <select value={issuer?.id || ""} onChange={(e) => setAcme(e.target.value)}>
                    <option value="">{zh ? "选择签发账户" : "Choose issuer"}</option>
                    {issuers.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                </label>
                {configure(
                  "/acme-accounts",
                  issuers.length
                    ? zh
                      ? "管理账户"
                      : "Manage issuers"
                    : zh
                      ? "添加并验证 ACME 账户"
                      : "Add and verify an issuer",
                )}
              </div>
              <div>
                <label>
                  DNS
                  <select value={account?.id || ""} onChange={(e) => setDns(e.target.value)}>
                    <option value="">{zh ? "选择验证账户" : "Choose DNS account"}</option>
                    {accounts.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                </label>
                {configure(
                  "/dns-accounts",
                  accounts.length
                    ? zh
                      ? "管理授权"
                      : "Manage zones"
                    : zh
                      ? "添加并验证 DNS 账户"
                      : "Add and verify DNS",
                )}
              </div>
            </div>
            {!invalid &&
              domains.map((domain) => (
                <div className={s.line} key={domain}>
                  <span>{domain}</span>
                  {account && authorized(account, domain) ? (
                    <span className={w.ok}>
                      <CheckCircle2 size={15} /> {zh ? "已授权" : "Authorized"}
                    </span>
                  ) : (
                    <span className={w.warn}>
                      {accounts.some((a) => authorized(a, domain))
                        ? zh
                          ? "请选择匹配账户"
                          : "Select matching account"
                        : zh
                          ? "缺少 DNS 授权"
                          : "DNS access missing"}
                    </span>
                  )}
                </div>
              ))}
            {!!domains.length && !invalid && !matches.length && (
              <small>
                {zh
                  ? "自动验证需要同一 DNS 账户覆盖全部域名。"
                  : "Automatic validation requires one account covering every domain."}
              </small>
            )}
            <Link href="/certificates?modal=create">
              {zh ? "改用手动 DNS 验证" : "Use manual DNS validation"}
            </Link>
          </section>
          <section className={s.panel}>
            <h2>{zh ? "续期与密钥" : "Renewal and key"}</h2>
            <div className={s.pair}>
              <label>
                {zh ? "证书名称" : "Name"}
                <input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={domains[0] || (zh ? "默认使用首个域名" : "First domain")}
                />
              </label>
              <label>
                {zh ? "密钥算法" : "Key algorithm"}
                <select value={algorithm} onChange={(e) => setAlgorithm(e.target.value)}>
                  <option value="ecdsa_p256">ECDSA P-256</option>
                  <option value="rsa_2048">RSA 2048</option>
                  <option value="rsa_4096">RSA 4096</option>
                </select>
              </label>
            </div>
            <div className={s.line}>
              <label>
                <input type="checkbox" checked={renew} onChange={(e) => setRenew(e.target.checked)} />
                {zh ? "自动续期" : "Automatic renewal"}
              </label>
              {renew && (
                <label>
                  {zh ? "提前" : "Lead time"}
                  <input
                    type="number"
                    min={1}
                    max={90}
                    value={days}
                    onChange={(e) => setDays(e.target.value)}
                  />
                  {zh ? "天" : "days"}
                </label>
              )}
            </div>
          </section>
          <section className={s.panel}>
            <h2>{zh ? "关联网站" : "Link sites"}</h2>
            <small>
              {zh
                ? "可暂不关联。手动网站只在你发起同步时部署。"
                : "Optional. Manual sites deploy only on request."}
            </small>
            {sites.map((site) => (
              <div key={site.id} className={s.line}>
                <div>
                  <b>{site.name}</b>
                  <small>
                    {[site.hostname, site.cloud, site.regionId, site.listenerId].filter(Boolean).join(" · ")}
                  </small>
                  {reason(site) && <small className={w.warn}>{reason(site)}</small>}
                </div>
                <select
                  aria-label={site.name}
                  value={modes[site.id] || ""}
                  disabled={!!reason(site) && !modes[site.id]}
                  onChange={(e) => setModes({ ...modes, [site.id]: e.target.value })}
                >
                  <option value="">{zh ? "不关联" : "Skip"}</option>
                  <option value="auto">{zh ? "自动部署" : "Automatic"}</option>
                  <option value="manual">{zh ? "手动部署" : "Manual"}</option>
                </select>
              </div>
            ))}
            <div className={s.tools}>
              {configure("/sites", zh ? "添加网站" : "Add site")}
              {configure("/cloud-credentials", zh ? "管理云账户" : "Cloud accounts")}
            </div>
            {stale && (
              <button onClick={() => setModes({})}>
                {zh ? "已选网站有变更，清除选择" : "Sites changed. Clear selection"}
              </button>
            )}
          </section>
        </fieldset>
        <aside className={s.panel}>
          <h2>{zh ? "确认申请" : "Review request"}</h2>
          <div>
            <small>{zh ? "证书域名" : "Domains"}</small>
            <b>{domains.join(" · ") || "—"}</b>
          </div>
          <div>
            <small>{zh ? "签发与验证" : "Issuer and DNS"}</small>
            {issuer?.name || "—"} / {account?.name || "—"}
          </div>
          <div>
            <small>{zh ? "续期策略" : "Renewal"}</small>
            {renewal}
          </div>
          <div>
            <small>{zh ? "部署范围" : "Deployment scope"}</small>
            {!selected.length
              ? zh
                ? "不部署到网站"
                : "No sites"
              : selected.map((site) => (
                  <p key={site.id}>
                    {site.name} · {site.listenerId} ·{" "}
                    {modes[site.id] === "auto" ? (zh ? "自动" : "Auto") : zh ? "手动" : "Manual"}
                  </p>
                ))}
          </div>
          {!!automatic.length && (
            <p className={w.warn}>
              {zh
                ? `签发后将替换 ${automatic.length} 个 ALB 监听器的默认证书，影响共用监听器的所有域名。`
                : `Issuance replaces the default certificate on ${automatic.length} ALB listeners for all shared domains.`}
            </p>
          )}
          {error && (
            <p role="alert" className={w.warn}>
              {error}
            </p>
          )}
          <button className={s.submit} disabled={!valid || pending} onClick={submit}>
            {pending ? (zh ? "提交中…" : "Submitting…") : zh ? "确认并申请" : "Confirm and request"}
          </button>
        </aside>
      </div>
    </div>
  );
}
