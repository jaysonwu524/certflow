"use client";

import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";
import { useEffect, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import {
  Button,
  Form,
  TextArea,
  TextField,
  Label,
  Link as HeroLink,
  Checkbox,
  Alert,
  Switch,
  ListBox,
  Input,
} from "@heroui/react";
import { Globe, RefreshCw, ShieldCheck } from "lucide-react";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import { validateDomains } from "@/lib/certificate-domains";
import { apiRequest } from "@/lib/api-client";
import type { ACMEAccount, DNSAccount, DeploymentTarget } from "@/lib/api";
import { useLocale } from "@/components/providers/locale-provider";

type Props = { acmeAccounts: ACMEAccount[]; dnsAccounts: DNSAccount[]; targets: DeploymentTarget[] };

export function CertificateWorkflow(props: Props) {
  const open = useSearchParams().get("modal") === "create";
  return open ? <RequestForm {...props} /> : null;
}

function RequestForm({ acmeAccounts, dnsAccounts, targets }: Props) {
  const router = useRouter();
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const [text, setText] = useState("");
  const [acme, setAcme] = useState("");
  const [dns, setDNS] = useState("");
  const [manual, setManual] = useState(false);
  const [renew, setRenew] = useState(true);
  const [days, setDays] = useState("30");
  const [selected, setSites] = useState<string[]>([]);
  useEffect(() => {
    const refresh = () => router.refresh();
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, [router]);
  const sites = selected.filter((id) => targets.some((site) => site.id === id && !site.listenerBound));
  const staleSelection = sites.length !== selected.length;
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const domains = text
    .split(/[\n,，\s]+/)
    .map((d) => d.toLowerCase())
    .filter(Boolean);
  const domainError = validateDomains(domains, t);
  const matches = dnsAccounts.filter((account) =>
    domains.every((domain) =>
      account.allowedZones?.some((zone) => {
        const name = "_acme-challenge." + domain.replace(/^\*\./, "");
        const suffix = zone.toLowerCase().replace(/\.$/, "");
        return name === suffix || name.endsWith("." + suffix);
      }),
    ),
  );
  const acmeAccountId = acme || (acmeAccounts.length === 1 ? acmeAccounts[0].id : "");
  const defaultDnsAccountId = manual
    ? ""
    : matches.find((a) => a.id === dns)?.id || (matches.length === 1 ? matches[0].id : "");
  const autoRenew = renew && !manual;
  const uncovered = targets.filter(
    (site) =>
      sites.includes(site.id) &&
      site.hostname &&
      !domains.some(
        (domain) => domain === site.hostname || domain === "*." + site.hostname.split(".").slice(1).join("."),
      ),
  );
  const missing = staleSelection || !acmeAccountId || (!manual && !defaultDnsAccountId);
  const close = () => {
    if (!pending) router.replace("/certificates", { scroll: false });
  };
  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || missing || uncovered.length > 0 || domainError || !domains.length) return;
    const data = new FormData(event.currentTarget);
    setError("");
    setPending(true);
    try {
      const result = await apiRequest<{ id: string }>("/api/certificates", {
        method: "POST",
        body: {
          name: String(data.get("name")).trim() || domains[0],
          domains,
          acmeAccountId,
          defaultDnsAccountId,
          keyAlgorithm: data.get("keyAlgorithm"),
          validationMode: manual ? "manual" : "auto",
          autoRenew,
          renewBeforeDays: autoRenew ? Number(days) : 30,
          deploymentTargetIds: sites,
        },
      });
      router.replace("/certificates?selected=" + result.id, { scroll: false });
      router.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("certificate.createFailed"));
      setPending(false);
    }
  }
  return (
    <ResourceModal
      isOpen
      onOpenChange={(open) => {
        if (!open) close();
      }}
      title={t("certificate.create")}
      size="wide"
      footer={
        <>
          <ModalCancelButton onPress={close} />
          <Button
            variant="primary"
            type="submit"
            form="request-certificate"
            isDisabled={pending || missing || uncovered.length > 0 || !!domainError || !domains.length}
          >
            <ShieldCheck size={16} />
            {pending
              ? t("certificate.creating")
              : autoRenew
                ? zh
                  ? "申请并自动续期"
                  : "Request and auto-renew"
                : t("certificate.create")}
          </Button>
        </>
      }
    >
      <Form id="request-certificate" className="flow-stack" onSubmit={submit}>
        <TextField className="field" isRequired>
          <Label>
            <strong>{t("certificate.domains")}</strong>
          </Label>
          <TextArea
            rows={3}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={"example.com\n*.example.com"}
          />
          <small>
            {domainError ||
              (zh
                ? "每行一个域名。通配符不包含根域名。"
                : "One per line. Wildcards exclude the root domain.")}
          </small>
        </TextField>
        <section>
          <div className="flow-heading">
            <h2>
              {zh ? "同步到网站" : "Sync to sites"} · {sites.length}
            </h2>
            <HeroLink href="/sites?new=1" target="_blank" rel="noreferrer">
              {zh ? "连接网站 ↗" : "Connect site ↗"}
            </HeroLink>
          </div>
          {targets.length === 0 ? (
            <small>{zh ? "可先申请证书，之后再绑定网站。" : "You can link a site after issuance."}</small>
          ) : (
            targets.map((site) => (
              <Checkbox
                key={site.id}

                isDisabled={
                  site.listenerBound ||
                  (!sites.includes(site.id) &&
                    targets.some((other) => sites.includes(other.id) && other.listenerId === site.listenerId))
                }
                isSelected={sites.includes(site.id)}
                onChange={(checked) =>
                  setSites(checked ? [...sites, site.id] : sites.filter((id) => id !== site.id))
                }
              >
                <Checkbox.Content className="flow-row">
                  <Globe size={17} />
                  <div>
                    <strong>{site.name}</strong>
                    <small>
                      {site.hostname || site.listenerId} · {site.regionId}
                      {site.listenerBound ? (zh ? " · 已绑定证书" : " · Already linked") : null}
                    </small>
                  </div>
                  <Checkbox.Control>
                    <Checkbox.Indicator />
                  </Checkbox.Control>
                </Checkbox.Content>
              </Checkbox>
            ))
          )}
          {staleSelection ? (
            <Alert status="danger" role="alert" className="form-error">
              <Alert.Content>
                {zh
                  ? "部分已选网站已不可用，请确认剩余网站。"
                  : "Some sites are no longer available. Review your selection."}
                <Button variant="ghost" type="button" className="flow-link" onPress={() => setSites(sites)}>
                  {zh ? "确认" : "Confirm"}
                </Button>
              </Alert.Content>
            </Alert>
          ) : null}
          {uncovered.length ? (
            <Alert status="danger" role="alert" className="form-error">
              <Alert.Content>
                {zh
                  ? "申请域名未覆盖以下网站，请补充域名或取消勾选。"
                  : "Add the missing domains or uncheck these sites. "}
                {uncovered.map((s) => s.hostname).join(", ")}
              </Alert.Content>
            </Alert>
          ) : null}
          {sites.length > 0 ? (
            <small>
              {zh
                ? "将替换所选 ALB 监听器的默认证书，影响共享监听器的所有网站。"
                : "This replaces the default certificate for all sites sharing each selected ALB listener."}
            </small>
          ) : null}
        </section>
        <Switch isDisabled={manual} isSelected={autoRenew} onChange={(checked) => setRenew(checked)}>
          <Switch.Content className="flow-row flow-policy">
            <ShieldCheck size={19} />
            <div>
              <strong>{zh ? "自动续期" : "Auto-renew"}</strong>
              <small>
                {manual
                  ? zh
                    ? "手动 DNS 需要人工验证，无法自动续期。"
                    : "Manual DNS requires human verification."
                  : autoRenew
                    ? zh
                      ? `每天检查，到期前 ${days} 天续签，签发后同步到所选网站。`
                      : `Check daily, renew ${days} days before expiry and sync after issuance.`
                    : zh
                      ? "仅在签发后同步，需手动续签。"
                      : "Sync after issuance only. Renew manually."}
              </small>
            </div>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
          </Switch.Content>
        </Switch>
        <Expandable
          open={missing || undefined}
          title={
            <>
              {zh ? "签发设置" : "Issuance settings"} ·{" "}
              {acmeAccounts.find((a) => a.id === acmeAccountId)?.name || t("nav.acme")} /{" "}
              {manual
                ? t("certificate.validationManualShort")
                : matches.find((a) => a.id === defaultDnsAccountId)?.name || "DNS"}
            </>
          }
        >
          <div className="field-grid">
            <div className="field">
              <SelectField
                value={acmeAccountId}
                onChange={(value) => setAcme(value)}
                label={t("nav.acme")}
                placeholder={t("certificate.acmeRequired")}
              >
                {acmeAccounts.map((a) => (
                  <ListBox.Item key={a.id} id={a.id} textValue={a.name}>
                    {a.name}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
              <HeroLink href="/acme-accounts" target="_blank" rel="noreferrer">
                {zh ? "配置签发账户 ↗" : "Set up ACME ↗"}
              </HeroLink>
            </div>
            <div className="field">
              <SelectField
                value={manual ? "manual" : defaultDnsAccountId}
                onChange={(value) => {
                  setManual(value === "manual");
                  setDNS(value);
                }}
                label={t("nav.dns")}
                placeholder={t("certificate.dnsRequired")}
              >
                {matches.map((a) => (
                  <ListBox.Item key={a.id} id={a.id} textValue={a.name}>
                    {a.name}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
                <ListBox.Item id="manual" textValue={t("certificate.validationManual")}>
                  {t("certificate.validationManual")}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              </SelectField>
              <HeroLink href="/dns-accounts" target="_blank" rel="noreferrer">
                {zh ? "配置 DNS 账户 ↗" : "Set up DNS ↗"}
              </HeroLink>
            </div>
            <TextField className="field" name="name">
              <Label>{t("common.name")}</Label>
              <Input placeholder={domains[0] || "example.com"} />
            </TextField>
            <div className="field">
              <SelectField
                name="keyAlgorithm"
                label={t("certificate.keyAlgorithm")}
                defaultValue="ecdsa_p256"
              >
                <ListBox.Item id="ecdsa_p256" textValue="ECDSA P-256">
                  {"ECDSA P-256"}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
                <ListBox.Item id="ecdsa_p384" textValue="ECDSA P-384">
                  {"ECDSA P-384"}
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
            {autoRenew ? (
              <div className="field">
                <Label htmlFor="renewal-days">{t("certificate.renewBeforeDays")}</Label>
                <Input
                  id="renewal-days"
                  type="number"
                  required
                  min={1}
                  max={90}
                  value={days}
                  onChange={(e) => setDays(e.target.value)}
                />
              </div>
            ) : null}
          </div>
        </Expandable>
        <Button variant="ghost" type="button" className="flow-link" onPress={() => router.refresh()}>
          <RefreshCw size={14} />
          {zh ? "已完成配置，刷新账户和网站" : "Refresh accounts and sites"}
        </Button>
        {error ? (
          <Alert status="danger" className="form-error" role="alert">
            <Alert.Content>{error}</Alert.Content>
          </Alert>
        ) : null}
      </Form>
    </ResourceModal>
  );
}
