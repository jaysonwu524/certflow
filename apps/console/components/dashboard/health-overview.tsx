"use client";

import { Card, Link as HeroLink } from "@heroui/react";
import { Expandable } from "@/components/ui/expandable";
import Link from "@/components/ui/app-link";
import {
  CalendarClock,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  Globe,
  Plus,
  ShieldCheck,
} from "lucide-react";
import type { ReactNode } from "react";
import type { Certificate, DeploymentTarget } from "@/lib/api";
import { formatDate } from "@/lib/presentation";
import { useLocale } from "@/components/providers/locale-provider";
import { StatusTag } from "@/components/ui/status-tag";
import { siteProblem, siteStatus } from "@/lib/site-status";

export function HealthOverview({
  certificates,
  sites,
  now,
  unavailable,
  children,
}: {
  certificates: Certificate[];
  sites: DeploymentTarget[];
  now: string;
  unavailable: boolean;
  children: ReactNode;
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const days = (c: Certificate) =>
    c.notAfter ? Math.ceil((Date.parse(c.notAfter) - Date.parse(now)) / 86400000) : Infinity;
  const sorted = [...certificates].sort((a, b) => days(a) - days(b));
  const urgent = sorted.filter(
    (c) =>
      days(c) <= 30 || !!c.lastError || ["expired", "revoked", "failed", "waiting_user"].includes(c.status),
  );
  const linked = sites.filter((s) => s.certificateId);
  const failures = linked.filter(siteProblem);
  const synced = linked.filter((s) => s.syncStatus === "succeeded" && !siteProblem(s));
  const valid = sorted.filter(
    (c) => c.notAfter && days(c) > 0 && !["revoked", "disabled", "expired"].includes(c.status),
  );
  const setup = !certificates.length && !unavailable;
  return (
    <div className="flow-stack health">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "证书与网站健康概览" : "Certificate and site health"}</h2>
          <small>
            {zh
              ? "到期前 30 天内的证书和同步异常会在这里显示。"
              : "Certificates expiring within 30 days and site issues appear here."}
          </small>
        </div>
        <Link className="health-action" href={setup ? "/settings/setup" : "/certificates?modal=create"}>
          <Plus size={16} />
          {setup ? (zh ? "开始配置" : "Get started") : t("certificate.create")}
        </Link>
      </div>
      <Card className="flow-panel health-stats">
        {[
          {
            label: zh ? "有效证书" : "Valid certificates",
            n: valid.length,
            icon: ShieldCheck,
            href: "/certificates",
            tone: "ok",
          },
          {
            label: zh ? "30 天内到期" : "Expiring within 30 days",
            n: valid.filter((c) => days(c) <= 30).length,
            icon: CalendarClock,
            href: "#expiry",
            tone: "warn",
          },
          {
            label: zh ? "已同步网站" : "Sites in sync",
            n: synced.length,
            icon: Globe,
            href: "/sites",
            tone: "ok",
          },
          {
            label: zh ? "同步异常" : "Site issues",
            n: failures.length,
            icon: CircleAlert,
            href: "#issues",
            tone: "bad",
          },
        ].map(({ label, n, icon: Icon, href, tone }) => (
          <HeroLink key={label} href={href} data-tone={n ? tone : ""}>
            <span>
              <Icon size={16} />
              {label}
            </span>
            <strong>{unavailable ? "—" : n}</strong>
          </HeroLink>
        ))}
      </Card>
      {setup ? (
        <Card className="flow-panel flow-stack">
          <h2>{zh ? "申请第一张自动续期证书" : "Request your first auto-renewing certificate"}</h2>
          <p>
            {zh
              ? "连接阿里云凭证、验证 DNS，再添加签发账户。向导会自动跳过已完成的步骤。"
              : "Connect Aliyun, verify DNS and add an ACME account. Completed steps are skipped."}
          </p>
          <Link href="/settings/setup">{zh ? "进入接入向导 →" : "Open setup guide →"}</Link>
        </Card>
      ) : null}
      {!unavailable && !setup ? (
        <div className="health-grid">
          <Card id="expiry" className="flow-panel">
            <div className="flow-heading">
              <h2>{zh ? "到期与签发" : "Expiry and issuance"}</h2>
              <Link href="/certificates">{zh ? "全部证书" : "All certificates"}</Link>
            </div>
            {urgent.length === 0 ? (
              <p className="health-clear">
                <CircleCheck size={17} />
                {zh ? "近期无到期或签发异常" : "No upcoming expirations or issuance issues"}
              </p>
            ) : null}
            {(urgent.length ? urgent : sorted.slice(0, 4)).map((c) => (
              <Link key={c.id} className="flow-row" href={"/certificates?selected=" + c.id}>
                <div>
                  <strong>{c.name}</strong>
                  <small>
                    {formatDate(c.notAfter, locale)} ·{" "}
                    {c.autoRenew ? (zh ? "自动续期" : "Auto-renew") : zh ? "手动续期" : "Manual renewal"}
                  </small>
                </div>
                {["revoked", "disabled", "waiting_user"].includes(c.status) ? (
                  <StatusTag status={c.status} />
                ) : c.lastError ? (
                  <StatusTag status="failed" />
                ) : days(c) <= 0 ? (
                  <StatusTag status="expired" />
                ) : days(c) <= 30 ? (
                  <span data-tone="warn">
                    {zh ? "剩余 " + days(c) + " 天" : days(c) === 1 ? "1 day left" : days(c) + " days left"}
                  </span>
                ) : (
                  <StatusTag status={c.status} />
                )}
                <ChevronRight size={15} />
              </Link>
            ))}
          </Card>
          <Card id="issues" className="flow-panel">
            <div className="flow-heading">
              <h2>{zh ? "网站同步" : "Site sync"}</h2>
              <Link href="/sites">{zh ? "管理网站" : "Manage sites"}</Link>
            </div>
            {!linked.length ? (
              <Link className="flow-row" href="/sites">
                {zh ? "连接并绑定网站，签发后自动同步" : "Link sites to sync after issuance"}
                <ChevronRight size={16} />
              </Link>
            ) : null}
            {linked.length > 0 && !failures.length ? (
              <p className="health-clear">
                <CircleCheck size={17} />
                {zh ? "未发现同步异常" : "No sync issues detected"}
              </p>
            ) : null}
            {(failures.length ? failures : linked.slice(0, 4)).map((s) => (
              <Link key={s.id} className="flow-row" href={"/workspace?selected=" + s.certificateId + "&site=" + s.id}>
                <Globe size={16} />
                <div>
                  <strong>{s.name}</strong>
                  <small>{s.hostname || s.certificateName}</small>
                </div>
                <span data-tone={siteProblem(s) ? "bad" : ""}>{siteStatus(s, zh)}</span>
                <ChevronRight size={15} />
              </Link>
            ))}
          </Card>
        </div>
      ) : null}
      <Expandable className="health-more" title={zh ? "运行统计与执行记录" : "Operations and execution history"}>

        {children}
      </Expandable>
    </div>
  );
}
