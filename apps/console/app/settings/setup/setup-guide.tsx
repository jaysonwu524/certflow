"use client";
import { Card } from "@heroui/react";
import Link from "@/components/ui/app-link";
import { CheckCircle2 } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { CloudCredentialManager } from "@/features/credentials/components/cloud-credential-manager";
import { DNSAccountManager } from "@/features/credentials/components/dns-account-manager";
import { ACMEAccountManager } from "@/features/credentials/components/acme-account-manager";
import { SiteManager } from "@/app/sites/site-manager";
import type { CloudCredential, ACMEAccount, DNSAccount, DeploymentTarget } from "@/lib/api";

export function SetupGuide({
  credentials,
  dns,
  acme,
  sites,
}: {
  credentials: CloudCredential[];
  dns: DNSAccount[];
  acme: ACMEAccount[];
  sites: DeploymentTarget[];
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const active = credentials.filter((c) => c.provider === "aliyun" && c.status === "active");
  const ready = [
    !!active.length,
    dns.some(
      (a) =>
        a.status === "active" &&
        !!a.verifiedCredentialVersionId &&
        active.some((c) => c.id === a.cloudCredentialId),
    ),
    acme.some((a) => a.status === "active"),
    sites.some((s) => s.status === "active" && (!s.listenerBound || !!s.certificateId)),
  ];
  const steps = zh
    ? ["阿里云凭证", "验证 DNS", "签发账户", "连接网站"]
    : ["Aliyun", "Verify DNS", "ACME account", "Connect a site"];
  const step = ready.indexOf(false);
  const hints = zh
    ? [
        "添加用于管理 DNS 和 ALB 的阿里云凭证，验证通过后自动进入下一步。",
        "选择托管域名并验证 TXT 记录的写入和清理权限。",
        "添加 ACME 签发账户，用于申请和续签证书。",
        "选择 HTTPS 或 QUIC 监听器。也可以先申请证书，稍后绑定网站。",
      ]
    : [
        "Connect an Aliyun credential for DNS and ALB. The guide advances after verification.",
        "Choose managed zones and verify TXT record creation and cleanup.",
        "Add the ACME account used to issue and renew certificates.",
        "Choose an HTTPS or QUIC listener. You can also link a site after issuance.",
      ];
  return (
    <div className="flow-stack">
      <Card className="flow-panel flow-stack">
        <div className="flow-heading">
          <h2>{zh ? "自动续期接入向导" : "Auto-renewal setup"}</h2>
          <Link href="/settings">{t("nav.settings")}</Link>
        </div>
        <ol className="setup-progress">
          {steps.map((name, i) => (
            <li key={name} aria-current={i === step ? "step" : undefined} data-ready={ready[i]}>
              {ready[i] ? <CheckCircle2 size={16} /> : i + 1} {name}
            </li>
          ))}
        </ol>
        <p role="status">
          {step < 0
            ? zh
              ? "配置已就绪，可以申请证书。已绑定的网站可在证书详情中管理。"
              : "Ready to issue. Manage linked sites in certificate details."
            : hints[step]}
        </p>
        {step < 0 || step === 3 ? (
          <Link href="/certificates?modal=create">
            {step === 3
              ? zh
                ? "跳过网站，直接申请 →"
                : "Skip site and request →"
              : t("certificate.create") + " →"}
          </Link>
        ) : null}
      </Card>
      {step === 0 ? (
        <CloudCredentialManager credentials={credentials} />
      ) : step === 1 ? (
        <DNSAccountManager accounts={dns} cloudCredentials={active} />
      ) : step === 2 ? (
        <ACMEAccountManager accounts={acme} />
      ) : step === 3 ? (
        <SiteManager sites={sites} credentials={active} />
      ) : null}
    </div>
  );
}
