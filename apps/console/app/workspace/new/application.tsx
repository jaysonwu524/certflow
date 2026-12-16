"use client";

import {
  Link as HeroLink,
  Button,
  Alert,
  Fieldset,
  Card,
  TextArea,
  TextField,
  Label,
  ListBox,
  Input,
  Switch,
} from "@heroui/react";
import { SelectField } from "@/components/ui/select-field";
import { useRef, useState } from "react";
import Link from "@/components/ui/app-link";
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
    <HeroLink href={href} target="_blank" rel="noreferrer">
      {text} ↗
    </HeroLink>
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
          <Button variant="ghost" isDisabled={pending} onPress={() => router.refresh()}>
            <RotateCw size={15} />
            {zh ? "刷新账户" : "Refresh accounts"}
          </Button>
        </div>
      </div>
      {unavailable && (
        <Alert status="warning" className={w.warn} role="alert">
          <Alert.Content>
            {zh
              ? "部分账户暂时无法读取，请刷新账户后重试。"
              : "Some resources could not be loaded. Refresh accounts to retry."}
          </Alert.Content>
        </Alert>
      )}
      <div className={s.layout}>
        <Fieldset disabled={pending} className={s.stack}>
          <Card className={s.panel}>
            <h2>{zh ? "域名与验证" : "Domains and validation"}</h2>
            <TextField>
              <Label>{zh ? "证书域名" : "Domain names"}</Label>
              <TextArea
                rows={3}
                value={raw}
                onChange={(e) => setRaw(e.target.value)}
                placeholder={"example.org\n*.example.org"}
                spellCheck={false}
                autoCapitalize="none"
              />
            </TextField>
            <small>
              {zh
                ? "多个域名用换行或逗号分隔。通配符只覆盖一级子域。"
                : "Separate domains by commas or lines. Wildcards cover one subdomain level."}
            </small>
            {invalid && (
              <Alert status="warning" className={w.warn} role="alert">
                <Alert.Content>{invalid}</Alert.Content>
              </Alert>
            )}
            <div className={s.pair}>
              <div>
                <SelectField
                  value={issuer?.id || ""}
                  onChange={(value) => setAcme(value)}
                  label="ACME"
                  placeholder={zh ? "选择签发账户" : "Choose issuer"}
                >
                  {issuers.map((a) => (
                    <ListBox.Item key={a.id} id={a.id} textValue={a.name}>
                      {a.name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </SelectField>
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
                <SelectField
                  value={account?.id || ""}
                  onChange={(value) => setDns(value)}
                  label="DNS"
                  placeholder={zh ? "选择验证账户" : "Choose DNS account"}
                >
                  {accounts.map((a) => (
                    <ListBox.Item key={a.id} id={a.id} textValue={a.name}>
                      {a.name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </SelectField>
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
          </Card>
          <Card className={s.panel}>
            <h2>{zh ? "续期与密钥" : "Renewal and key"}</h2>
            <div className={s.pair}>
              <TextField>
                <Label>{zh ? "证书名称" : "Name"}</Label>
                <Input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={domains[0] || (zh ? "默认使用首个域名" : "First domain")}
                />
              </TextField>
              <SelectField
                value={algorithm}
                onChange={(value) => setAlgorithm(value)}
                label={zh ? "密钥算法" : "Key algorithm"}
              >
                <ListBox.Item id="ecdsa_p256" textValue="ECDSA P-256">
                  {"ECDSA P-256"}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
                <ListBox.Item id="rsa_2048" textValue="RSA 2048">
                  {"RSA 2048"}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
                <ListBox.Item id="rsa_4096" textValue="RSA 4096">
                  {"RSA 4096"}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              </SelectField>
            </div>
            <div className={s.line}>
              <Switch isSelected={renew} onChange={(checked) => setRenew(checked)}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  {zh ? "自动续期" : "Automatic renewal"}
                </Switch.Content>
              </Switch>
              {renew && (
                <div className="number-input">
                  <Label htmlFor="renewal-days">{zh ? "提前续期天数" : "Days before expiry"}</Label>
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
            </div>
          </Card>
          <Card className={s.panel}>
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
                <SelectField
                  aria-label={site.name}
                  value={modes[site.id] || "skip"}
                  isDisabled={!!reason(site) && !modes[site.id]}
                  onChange={(value) => setModes({ ...modes, [site.id]: value === "skip" ? "" : value })}
                >
                  <ListBox.Item id="skip" textValue={zh ? "不关联" : "Skip"}>
                    {zh ? "不关联" : "Skip"}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                  <ListBox.Item id="auto" textValue={zh ? "自动部署" : "Automatic"}>
                    {zh ? "自动部署" : "Automatic"}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                  <ListBox.Item id="manual" textValue={zh ? "手动部署" : "Manual"}>
                    {zh ? "手动部署" : "Manual"}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                </SelectField>
              </div>
            ))}
            <div className={s.tools}>
              {configure("/sites", zh ? "添加网站" : "Add site")}
              {configure("/cloud-credentials", zh ? "管理云账户" : "Cloud accounts")}
            </div>
            {stale && (
              <Button variant="ghost" onPress={() => setModes({})}>
                {zh ? "已选网站有变更，清除选择" : "Sites changed. Clear selection"}
              </Button>
            )}
          </Card>
        </Fieldset>
        <Card className={s.panel}>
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
            <Alert status="warning" role="alert" className={w.warn}>
              <Alert.Content>{error}</Alert.Content>
            </Alert>
          )}
          <Button className={s.submit} isDisabled={!valid || pending} onPress={submit}>
            {pending ? (zh ? "提交中…" : "Submitting…") : zh ? "确认并申请" : "Confirm and request"}
          </Button>
        </Card>
      </div>
    </div>
  );
}
