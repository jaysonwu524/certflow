"use client";

import { Alert, Button, Card, Chip, EmptyState, ListBox, Spinner, Table } from "@heroui/react";
import { ActivationFunnel, PricingSimulation, type AssessmentReport } from "./assessment";
import { Economics, type EconomicsReport } from "./economics";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useRouter, useSearchParams } from "next/navigation";
import dynamic from "next/dynamic";
import { ArrowUpRight, RefreshCw } from "lucide-react";
import Link from "@/components/ui/app-link";
import { Expandable } from "@/components/ui/expandable";
import { SelectField } from "@/components/ui/select-field";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import { formatDateTime } from "@/lib/presentation";

const Trend = dynamic(
  () => import("@/components/charts/admin-dashboard-charts").then((m) => m.ManagedTrend),
  { ssr: false, loading: () => <Spinner /> },
);
type Delivery = {
  paused: number;
  detached: number;
  product: string;
  mature: number;
  automatic: number;
  manual: number;
  late: number;
  pending: number;
  versions: number;
  complete: number;
  previous: number;
  previousAutomatic: number;
};
type Report = EconomicsReport &
  AssessmentReport & {
    delivery: Delivery[];
    asOf: string;
    start: string;
    end: string;
    firstDay: string | null;
    enabled: number;
    loggedIn: number;
    excluded: number;
    managed: number;
    renewalOnly: number;
    sites: number;
    unmapped: number;
    targets: number;
    urgent: number;
    invalid: number;
    unscheduled: number;
    unresolved: number;
    atRisk: number;
    incidents: number;
    openIncidents: number;
    oldestIncidentMinutes: number | null;
    manualRenewals: number;
    registered: number;
    renewed: number;
    owners: number;
    due: number;
    onTime: number;
    products: { product: string; targets: number; aligned: number }[];
    days: { day: string; managed: number | null; sites: number | null; targets: number | null }[];
  };

export function BusinessOverview() {
  const zh = useLocale().locale === "zh-CN";
  const params = useSearchParams();
  const router = useRouter();
  const period = params.get("period") ?? "30";
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ["admin-operations", period],
    gcTime: 0,
    retry: false,
    refetchInterval: 60000,
    queryFn: ({ signal }) =>
      apiRequest<Report>("/api/admin/operations?period=" + encodeURIComponent(period), {
        signal,
        cache: "no-store",
      }),
  });
  return (
    <div className="flow-stack health tabular-nums">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "运营概览" : "Service adoption"}</h2>
          <small>{zh ? "当前实例 · 按北京时间统计" : "This instance · UTC+8 reporting days"}</small>
        </div>
        <div className="flex items-center gap-2">
          <SelectField
            aria-label={zh ? "统计周期" : "Reporting period"}
            value={period}
            onChange={(value) =>
              router.replace("/dashboard?view=operations&period=" + value, { scroll: false })
            }
          >
            {["7", "30", "90", "month"].map((v) => {
              const label =
                v === "month"
                  ? zh
                    ? "上个自然月"
                    : "Last month"
                  : zh
                    ? "近 " + v + " 天"
                    : "Last " + v + " days";
              return (
                <ListBox.Item key={v} id={v} textValue={label}>
                  {label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              );
            })}
          </SelectField>
          <Button
            variant="secondary"
            isIconOnly
            aria-label={zh ? "刷新运营数据" : "Refresh report"}
            isDisabled={isFetching}
            onPress={() => void refetch()}
          >
            <RefreshCw size={16} />
          </Button>
        </div>
      </div>
      {isError ? (
        <Alert status="danger">
          <Alert.Content>
            {zh
              ? "无法读取运营数据，请检查管理员权限并刷新。"
              : "Unable to load data. Check administrator access and refresh."}
          </Alert.Content>
        </Alert>
      ) : data ? (
        <Summary report={data} />
      ) : (
        <Spinner />
      )}
    </div>
  );
}

function Summary({ report: r }: { report: Report }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const days = r.days.slice(1);
  const covered = days.filter((d) => d.managed !== null).length;
  const first = r.days[0].managed;
  const last = days.at(-1)?.managed;
  const delta = first != null && last != null ? last - first : null;
  const count = (value: number) => value.toLocaleString(locale);
  const plural = (n: number, noun: string) => count(n) + " " + noun + (n === 1 ? "" : "s");
  const minutes = r.oldestIncidentMinutes;
  const age =
    minutes == null
      ? null
      : minutes < 60
        ? zh
          ? minutes + " 分钟"
          : minutes + " min"
        : minutes < 1440
          ? zh
            ? Math.floor(minutes / 60) + " 小时 " + (minutes % 60) + " 分钟"
            : Math.floor(minutes / 60) + " h " + (minutes % 60) + " min"
          : zh
            ? Math.floor(minutes / 1440) + " 天 " + Math.floor((minutes % 1440) / 60) + " 小时"
            : Math.floor(minutes / 1440) + " d " + Math.floor((minutes % 1440) / 60) + " h";
  const aligned = r.products.reduce((n, p) => n + p.aligned, 0);
  const percent = (a: number, b: number) =>
    b ? (a / b).toLocaleString(locale, { style: "percent", maximumFractionDigits: 1 }) : "—";
  const metrics = [
    [
      zh ? "托管账号" : "Managed accounts",
      r.managed,
      zh ? "仅自动续期 " + r.renewalOnly + " 个账号" : r.renewalOnly + " renewal only",
    ],
    [
      zh ? "托管网站" : "Managed sites",
      r.sites,
      zh ? r.unmapped + " 个目标待映射" : plural(r.unmapped, "target") + " unmapped",
    ],
    [
      zh ? "自动部署目标" : "Automatic targets",
      r.targets,
      zh ? aligned + " 个已同步当前版本" : aligned + " on the current version",
    ],
    [
      zh ? "启用账号" : "Enabled accounts",
      r.enabled,
      zh ? "近 30 天登录 " + r.loggedIn + " 个" : r.loggedIn + " signed in within 30 days",
    ],
  ] as const;
  return (
    <>
      <Card className="flow-panel flow-stack">
        <div className="flow-heading">
          <h2>{zh ? "当前托管规模" : "Current adoption"}</h2>
          <small>
            {formatDateTime(r.asOf, locale)} ·{" "}
            {zh
              ? "已排除 " + r.excluded + " 个内部账号"
              : plural(r.excluded, "internal account") + " excluded"}
          </small>
        </div>
        <div className="health-stats">
          {metrics.map(([title, value, caption]) => (
            <div key={title} className="grid content-start gap-2">
              <small>{title}</small>
              <strong>{count(value)}</strong>
              <small>{caption}</small>
            </div>
          ))}
        </div>
      </Card>
      <div className="flow-heading">
        <Chip color={r.urgent + r.openIncidents ? "warning" : "success"} variant="soft">
          {zh ? "当前风险" : "Current risks"}
        </Chip>
        <div className="flex-1 min-w-40 text-sm">
          {zh ? (
            <>
              7 天内到期且续期受阻 <b>{r.urgent}</b> 张，涉及 <b>{r.atRisk}</b> 个账号 · ALB 部署异常{" "}
              <b>{r.incidents}</b> 项
            </>
          ) : (
            <>
              {plural(r.urgent, "certificate")} at risk within 7 days across {plural(r.atRisk, "account")} ·{" "}
              {plural(r.incidents, "ALB deployment incident")}
            </>
          )}
          {age != null && (
            <small>
              {zh
                ? "续期、ALB 部署与网站验证共 " + r.openIncidents + " 项异常未恢复，最长已持续 " + age + "。"
                : "Open renewal, ALB and verification incidents · " +
                  r.openIncidents +
                  " · Longest open " +
                  age}
            </small>
          )}
        </div>
        <Link href="/workspace/activity">
          {zh ? "查看活动记录" : "View activity"} <ArrowUpRight size={16} />
        </Link>
      </div>
      {r.urgent > 0 && (
        <Expandable title={zh ? "查看续期受阻原因" : "Renewal risk breakdown"}>
          {[
            [zh ? "当前版本无效" : "Invalid current version", r.invalid],
            [zh ? "未启用自动续期" : "Automatic renewal disabled", r.unscheduled],
            [zh ? "续期异常未恢复" : "Open renewal incident", r.unresolved],
          ].map(([label, value]) => (
            <div key={label} className="flow-row">
              <div>{label}</div>
              <strong>{value}</strong>
            </div>
          ))}
          <small>
            {zh
              ? "按以上顺序归类，每张证书只计一次。"
              : "Each certificate is counted once, in the order shown."}
          </small>
        </Expandable>
      )}
      <div className="health-grid">
        <Card className="flow-panel flow-stack content-start">
          <div className="flow-heading">
            <h2>{zh ? "托管账号趋势" : "Managed account trend"}</h2>
            <Chip size="sm" color={covered === days.length ? "success" : "default"}>
              {zh ? "覆盖 " : "Coverage "}
              {covered}/{days.length}
              {zh ? " 天" : " days"}
            </Chip>
          </div>
          <small>
            {r.start} — {r.end} · {zh ? "净增" : "Net change"}{" "}
            {delta == null ? "—" : (delta > 0 ? "+" : "") + delta}
          </small>
          {covered ? (
            <>
              <Trend
                dates={days.map((d) => d.day)}
                values={days.map((d) => d.managed)}
                label={zh ? "托管账号" : "Managed accounts"}
              />
              <Expandable title={zh ? "每日数据" : "Daily data"}>
                <Table variant="secondary">
                  <Table.ScrollContainer className="max-h-64">
                    <Table.Content aria-label={zh ? "每日数据" : "Daily data"}>
                      <Table.Header>
                        <Table.Column isRowHeader>{zh ? "日期" : "Date"}</Table.Column>
                        <Table.Column>{zh ? "账号" : "Accounts"}</Table.Column>
                        <Table.Column>{zh ? "网站" : "Sites"}</Table.Column>
                        <Table.Column>{zh ? "目标" : "Targets"}</Table.Column>
                      </Table.Header>
                      <Table.Body>
                        {days.map((d) => (
                          <Table.Row key={d.day}>
                            <Table.Cell>{d.day.slice(5)}</Table.Cell>
                            <Table.Cell>{d.managed ?? "—"}</Table.Cell>
                            <Table.Cell>{d.sites ?? "—"}</Table.Cell>
                            <Table.Cell>{d.targets ?? "—"}</Table.Cell>
                          </Table.Row>
                        ))}
                      </Table.Body>
                    </Table.Content>
                  </Table.ScrollContainer>
                </Table>
              </Expandable>
            </>
          ) : (
            <EmptyState className="py-8">
              <p className="text-sm">
                {zh ? "所选周期还没有日末快照。" : "No day-end samples in this period."}
              </p>
            </EmptyState>
          )}
          <small>
            {r.firstDay ? (zh ? "最早快照 " : "First sample ") + r.firstDay + " · " : ""}
            {zh
              ? "缺失日期留空。净增需要期初与期末快照。"
              : "Gaps are missing samples. Net change requires both endpoints."}
          </small>
        </Card>
        <Card className="flow-panel content-start">
          <h2>{zh ? "注册与续期" : "Registrations and renewals"}</h2>
          <small>
            {r.start} — {r.end}
          </small>
          {[
            [zh ? "新增启用账号" : "New enabled accounts", r.registered],
            [zh ? "完成自动续期的账号" : "Accounts with automatic renewals", r.owners],
            [zh ? "自动签出的新版本" : "Auto-renewed versions", r.renewed],
            [zh ? "自动按期续期" : "Automatic on time", r.due ? r.onTime + " / " + r.due : "—"],
            [zh ? "人工触发按期续期" : "Manual on time", r.due ? r.manualRenewals + " / " + r.due : "—"],
            [
              zh ? "未观测到按期续期" : "No on-time renewal recorded",
              r.due ? r.due - r.onTime - r.manualRenewals : "—",
            ],
          ].map(([k, v]) => (
            <div key={k} className="flow-row">
              <div>{k}</div>
              <strong>{v}</strong>
            </div>
          ))}
          <small>
            {zh
              ? "按原证书到期日统计已观测轮次，以首次成功续期的任务来源归类。无记录时显示横线。"
              : "Observed cycles are grouped by original expiry and the first successful renewal trigger. A dash means no sample."}
          </small>
        </Card>
      </div>
      <ActivationFunnel data={r.activation} />
      <Economics report={r} />
      <PricingSimulation report={r} />
      <DeliveryQuality rows={r.delivery} start={r.start} end={r.end} />
      <Card className="flow-panel">
        <div className="flow-heading">
          <h2>{zh ? "各产品同步情况" : "Delivery by product"}</h2>
          <small>
            {zh ? "当前版本同步占比" : "Current version coverage"} · {percent(aligned, r.targets)}
          </small>
        </div>
        {r.products.length ? (
          r.products.map((p) => (
            <div key={p.product} className="flow-row">
              <div>{p.product === "1panel" ? "1Panel" : p.product.toUpperCase()}</div>
              <small>
                {p.aligned} / {p.targets}
              </small>
              <strong className="min-w-20 text-right">{percent(p.aligned, p.targets)}</strong>
            </div>
          ))
        ) : (
          <small>{zh ? "暂无自动部署目标" : "No automatic targets yet"}</small>
        )}
        <Expandable title={zh ? "统计口径" : "How to read this report"}>
          <small>
            {zh
              ? "仅统计当前启用的普通账号，排除已标记的内部账号。托管要求有效证书、自动续期和至少一个跟随部署目标。网站按账号和具体域名去重。同步依据平台记录，公网生效情况请查网站验证。"
              : "Live counts cover enabled users excluding marked internal accounts. Management requires a valid certificate, automatic renewal and an automatic target. Sites are unique per account and hostname. Check public TLS separately."}
          </small>
        </Expandable>
      </Card>
    </>
  );
}

function DeliveryQuality({ rows, start, end }: { rows: Delivery[]; start: string; end: string }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [product, setProduct] = useState("all");
  const current = rows.find((row) => row.product === product) ?? rows[0];
  const label = (key: string) =>
    key === "all" ? (zh ? "全部产品" : "All products") : key === "1panel" ? "1Panel" : key.toUpperCase();
  const rate = (value: number, total: number) =>
    total ? (value / total).toLocaleString(locale, { style: "percent", maximumFractionDigits: 1 }) : "—";
  const delta =
    current?.mature && current.previous
      ? (
          (current.automatic / current.mature - current.previousAutomatic / current.previous) *
          100
        ).toLocaleString(locale, { maximumFractionDigits: 1, signDisplay: "exceptZero" })
      : null;
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "24 小时交付质量" : "Delivery within 24 hours"}</h2>
          <small>
            {start} — {end} · {zh ? "按签出日期统计" : "By issue date"}
          </small>
        </div>
        {current && (
          <div className="min-w-36">
            <SelectField
              aria-label={zh ? "交付产品" : "Delivery product"}
              value={current.product}
              onChange={setProduct}
            >
              {rows.map((row) => (
                <ListBox.Item key={row.product} id={row.product} textValue={label(row.product)}>
                  {label(row.product)}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </SelectField>
          </div>
        )}
      </div>
      {current ? (
        <>
          <div className="health-stats">
            <div className="grid content-start gap-2">
              <small>{zh ? "自动交付率" : "Automatic delivery"}</small>
              <strong>{rate(current.automatic, current.mature)}</strong>
              <small>
                {current.automatic} / {current.mature} {zh ? "个目标" : "targets"}
              </small>
            </div>
            <div className="grid content-start gap-2">
              <small>{zh ? "较上期（百分点）" : "Change (pp)"}</small>
              <strong>{delta ?? "—"}</strong>
              <small>
                {zh ? "上期 " : "Prior "}
                {current.previousAutomatic} / {current.previous}
              </small>
            </div>
            <div className="grid content-start gap-2">
              <small>{zh ? "全部目标自动完成" : "All targets automatic"}</small>
              <strong>
                {current.complete} / {current.versions}
              </strong>
              <small>{zh ? "证书版本" : "Certificate versions"}</small>
            </div>
            <div className="grid content-start gap-2">
              <small>{zh ? "观察中" : "Still observing"}</small>
              <strong>{current.pending}</strong>
              <small>{zh ? "签出未满 24 小时" : "Under 24 hours old"}</small>
            </div>
          </div>
          <Expandable title={zh ? "查看交付异常明细" : "Delivery exceptions"}>
            {[
              [zh ? "24 小时内人工同步" : "Manually synced within 24 hours", current.manual],
              [zh ? "超过 24 小时才完成" : "Completed after 24 hours", current.late],
              [zh ? "签出后曾暂停，尚无回执" : "Paused after issuance, no receipt", current.paused],
              [zh ? "签出后解绑或停止，尚无回执" : "Detached or stopped, no receipt", current.detached],
              [
                zh ? "其他缺少成功回执的目标" : "Other missing receipts",
                current.mature -
                  current.automatic -
                  current.manual -
                  current.late -
                  current.paused -
                  current.detached,
              ],
            ].map(([name, n]) => (
              <div key={name} className="flow-row">
                <div>{name}</div>
                <strong>{n}</strong>
              </div>
            ))}
          </Expandable>
          <small>
            {zh
              ? "只计入签出时已启用的自动目标。满 24 小时后纳入成功率。暂停或解绑仍计入总数，收到回执后按实际交付时间归类。回执反映平台交付结果，公网生效请查看网站验证。"
              : "Counts automatic targets at issuance after a full 24 hours. Paused and detached targets stay in the total. A receipt takes precedence. Check public TLS separately."}
          </small>
        </>
      ) : (
        <small>
          {zh
            ? "所选周期暂无交付记录。启用采集后，从新签出的证书版本开始统计。"
            : "No delivery records. Tracking starts with versions issued after collection begins."}
        </small>
      )}
    </Card>
  );
}
