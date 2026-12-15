"use client";
import { Card } from "@heroui/react";
import Link from "@/components/ui/app-link";
import { ChevronRight, Cloud, ShieldCheck, Cable, Mail, History, Workflow, UserCircle, MessagesSquare, Globe, Server } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";

export function SettingsLinks({ admin }: { admin: boolean }) {
  const { t, locale } = useLocale();
  const zh = locale === "zh-CN";
  const groups = [
    {
      title: zh ? "签发与部署" : "Issuance and delivery",
      items: [
        {
          href: "/settings/setup",
          icon: ShieldCheck,
          label: zh ? "首次接入向导" : "Setup guide",
          hint: zh ? "按步骤接入凭证、DNS、签发账户和网站" : "Connect accounts, DNS and your first site",
        },
        {
          href: "/cloud-credentials",
          icon: Cloud,
          label: t("nav.credentials"),
          hint: t("section.credentials"),
        },
        {
          href: "/workspace/edges",
          icon: Globe,
          label: zh ? "阿里云证书部署" : "Aliyun certificate deployment",
          hint: zh ? "管理 CDN、DCDN 和 OSS 自定义域名证书" : "Manage CDN, DCDN and OSS custom domain certificates",
        },
        {
          href: "/settings/servers",
          icon: Server,
          label: zh ? "服务器" : "Servers",
          hint: zh ? "只读查看 1Panel 网站、证书与自动续签状态" : "View 1Panel websites, certificates and renewal settings",
        },
        { href: "/dns-accounts", icon: Cable, label: t("nav.dns"), hint: t("section.dns") },
        { href: "/acme-accounts", icon: ShieldCheck, label: t("nav.acme"), hint: t("section.acme") },
      ],
    },
    {
      title: zh ? "账户与通知" : "Account and notifications",
      items: [
        { href: "/profile", icon: UserCircle, label: t("account.profile"), hint: t("section.profile") },
        {
          href: "/settings/bots",
          icon: MessagesSquare,
          label: zh ? "群机器人通知" : "Chat notifications",
          hint: zh ? "飞书、钉钉、企业微信及投递记录" : "Feishu, DingTalk, WeCom and delivery history",
        },
        ...(admin
          ? [
              {
                href: "/settings/smtp",
                icon: Mail,
                label: zh ? "发件邮箱" : "Outgoing mail",
                hint: zh ? "配置 SMTP 邮件服务" : "Configure SMTP delivery",
              },
            ]
          : []),
      ],
    },
    {
      title: zh ? "高级管理" : "Advanced",
      items: [
        { href: "/automations", icon: Workflow, label: t("nav.automations"), hint: t("section.automations") },
        { href: "/executions", icon: History, label: t("nav.executions"), hint: t("section.executions") },
      ],
    },
  ];
  return (
    <div className="flow-stack">
      {groups.map((group) => (
        <Card key={group.title} className="flow-panel">
          <h2>{group.title}</h2>
          {group.items.map(({ href, icon: Icon, label, hint }) => (
            <Link href={href} key={href} className="flow-row">
              <Icon size={18} />
              <div>
                <strong>{label}</strong>
                <small>{hint}</small>
              </div>
              <ChevronRight size={16} />
            </Link>
          ))}
        </Card>
      ))}
    </div>
  );
}
