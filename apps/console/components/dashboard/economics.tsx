"use client";

import { Alert, Button, Card, Chip, Form, Input, Label, ListBox, TextField } from "@heroui/react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useLocale } from "@/components/providers/locale-provider";
import { Expandable } from "@/components/ui/expandable";
import { apiRequest } from "@/lib/api-client";
import { SelectField } from "@/components/ui/select-field";
import { CostEvidence, records, sourceLabels, type CostSources } from "./cost-sources";
import { ApiError } from "@/lib/api-error";

type Cost = {
  sources?: CostSources;
  month: string;
  revision: number;
  days: number;
  covered: number;
  accountDays: number;
  fixed: number | null;
  variable: number | null;
  minutes: number | null;
  hourly: number | null;
  total: number | null;
  perAccount: number | null;
};
type Cohort = { week: string; horizon: number; eligible: number; missing: number; retained: number };
type MembershipDay = {
  day: string;
  complete: boolean;
  first: number;
  left: number;
  returned: number;
  sameDay: number;
};
export type EconomicsReport = {
  membership: MembershipDay[];
  days: { day: string; managed: number | null; sites: number | null; targets: number | null }[];
  cohorts: Cohort[];
  distribution: { metric: string; band: string; accounts: number; units: number }[] | null;
  growth: {
    first: number;
    returned: number;
    lost: number;
    addedSites: number;
    lostSites: number;
    existingSites: number;
    existingTargets: number;
    expanding: number;
  } | null;
  cost: Cost;
};

export function Economics({ report }: { report: EconomicsReport }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const { cohorts, growth: g, distribution, cost } = report;
  const signed = (n: number) => n.toLocaleString(locale, { signDisplay: "exceptZero" });
  const other = zh ? "小样本合并" : "Small groups";
  const rate = (n: number, d: number) =>
    d ? (n / d).toLocaleString(locale, { style: "percent", maximumFractionDigits: 1 }) : "—";
  return (
    <>
      <div className="health-grid">
        <Card className="flow-panel flow-stack content-start">
          <h2>{zh ? "持续托管" : "Managed account retention"}</h2>
          {[30, 90].map((h) => {
            const rows = cohorts.filter((r) => r.horizon === h);
            const due = rows.reduce((n, r) => n + r.eligible, 0);
            const missing = rows.reduce((n, r) => n + r.missing, 0);
            const retained = rows.reduce((n, r) => n + r.retained, 0);
            return (
              <div className="flow-row" key={h}>
                <div>
                  {zh ? h + " 日留存" : "Day " + h}
                  <small>
                    {!due
                      ? zh
                        ? "本期暂无到期样本"
                        : "No observations due"
                      : (zh ? "仍托管 " : "Retained ") +
                        retained +
                        " / " +
                        (due - missing) +
                        (zh ? " · 缺样 " : " · Missing ") +
                        missing}
                  </small>
                </div>
                <strong>{rate(retained, due - missing)}</strong>
              </div>
            );
          })}
          {cohorts.length > 0 && (
            <Expandable title={zh ? "按首次托管周查看" : "First observed week"}>
              {cohorts.map((c) => (
                <div key={c.week + c.horizon} className="flow-row">
                  <div>
                    {c.week === "other" ? other : c.week} · {zh ? c.horizon + " 日" : "Day " + c.horizon}
                    <small>
                      {c.retained} / {c.eligible - c.missing} · {zh ? "缺样 " : "Missing "}
                      {c.missing}
                    </small>
                  </div>
                  <strong>{rate(c.retained, c.eligible - c.missing)}</strong>
                </div>
              ))}
            </Expandable>
          )}
          <small>
            {zh
              ? "从首次观测到托管开始计时，统计本期满 30 或 90 天的账号。退出账号计入分母，观察日缺样单列。"
              : "Measured from the first observed managed day. Includes exits. Missing observations are shown separately."}
          </small>
        </Card>
        <Card className="flow-panel flow-stack content-start">
          <h2>{zh ? "增长来源" : "Sources of growth"}</h2>
          {g ? (
            <>
              {[
                [
                  zh ? "首次观测 / 回流 / 退出" : "First seen / returned / left",
                  [g.first, g.returned, g.lost].join(" / "),
                ],
                [
                  zh ? "新增及回流账号带来的网站" : "Sites from new and returning accounts",
                  signed(g.addedSites),
                ],
                [zh ? "退出账号减少的网站" : "Sites lost to departures", signed(-g.lostSites)],
                [zh ? "存量账号网站净增" : "Site change on existing accounts", signed(g.existingSites)],
                [zh ? "存量账号目标净增" : "Target change on existing accounts", signed(g.existingTargets)],
              ].map(([k, v]) => (
                <div key={k} className="flow-row">
                  <div>{k}</div>
                  <strong>{v}</strong>
                </div>
              ))}
              <small>
                {zh
                  ? "对比期初、期末快照。存量账号中有 " + g.expanding + " 个增加了网站。"
                  : "Compared at period endpoints. Existing accounts adding sites · " + g.expanding}
              </small>
            </>
          ) : (
            <small>{zh ? "需要期初与期末的完整快照。" : "Both endpoint samples are required."}</small>
          )}
          <MembershipHistory report={report} zh={zh} />
          {distribution?.length ? (
            <Expandable title={zh ? "期末用量分布" : "Usage at period end"}>
              {distribution.map((row) => (
                <div key={row.metric + row.band} className="flow-row">
                  <div>
                    {row.metric === "sites" ? (zh ? "网站" : "Sites") : zh ? "目标" : "Targets"} ·{" "}
                    {row.band === "other" ? other : row.band}
                    <small>
                      {zh ? "合计 " : "Total "}
                      {row.units}
                    </small>
                  </div>
                  <strong>
                    {row.accounts}
                    {zh ? " 个账号" : " accounts"}
                  </strong>
                </div>
              ))}
            </Expandable>
          ) : null}
        </Card>
      </div>
      <MonthlyCosts key={cost.month} cost={cost} />
    </>
  );
}

function MembershipHistory({ report, zh }: { report: EconomicsReport; zh: boolean }) {
  const samples = report.membership ?? [];
  const periodDays = report.days.length - 1;
  const complete = samples.filter((row) => row.complete).length;
  const totals = samples.reduce(
    (sum, row) => ({
      first: sum.first + row.first,
      left: sum.left + row.left,
      returned: sum.returned + row.returned,
      sameDay: sum.sameDay + row.sameDay,
    }),
    { first: 0, left: 0, returned: 0, sameDay: 0 },
  );
  const counts = (row: typeof totals) => [row.first, row.left, row.returned, row.sameDay].join(" / ");
  if (!samples.length)
    return (
      <small>
        {zh
          ? "本期暂无托管变更采样，历史日快照仅用于期初和期末对比。"
          : "No change samples in this period. Older daily snapshots only support endpoint comparisons."}
      </small>
    );
  return (
    <>
      <div className="flow-row">
        <div>
          {zh ? "日内回流次数" : "Same-day returns"}
          <small>
            {zh ? "采样完整天数" : "Days with full coverage"} · {complete} / {periodDays}
          </small>
        </div>
        <strong>{complete || totals.sameDay ? totals.sameDay : "—"}</strong>
      </div>
      <Expandable title={zh ? "托管变更明细" : "Managed account changes"}>
        <small>
          {zh
            ? "依次为首次观测、退出、回流、其中日内回流的次数。每 10 分钟采样，短暂变化可能遗漏，缺样日只计已观测次数。"
            : "First seen / exits / returns / same-day returns. Ten-minute samples can miss brief changes. Partial days include observed events only."}
        </small>
        <div className="flow-row">
          <div>{zh ? "已观测合计" : "Total observed"}</div>
          <strong>{counts(totals)}</strong>
        </div>
        {periodDays > samples.length && (
          <small>
            {zh ? "未采样天数" : "Days without samples"} · {periodDays - samples.length}
          </small>
        )}
        <div
          className="max-h-80 overflow-y-auto"
          role="region"
          tabIndex={0}
          aria-label={zh ? "每日托管变更" : "Daily managed account changes"}
        >
          {samples.map((row) => (
            <div className="flow-row" key={row.day}>
              <div>
                {row.day}
                {!row.complete && <small>{zh ? "部分采样" : "Partial"}</small>}
              </div>
              <strong>{counts(row)}</strong>
            </div>
          ))}
        </div>
      </Expandable>
    </>
  );
}

function MonthlyCosts({ cost: c }: { cost: Cost }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const client = useQueryClient();
  const [draft, setDraft] = useState<Cost | null>(null);
  const labels = sourceLabels(zh);
  const fields = [
    ["fixed", zh ? "实例固定成本（元）" : "Fixed cost (CNY)"],
    ["variable", zh ? "变动成本（元）" : "Variable cost (CNY)"],
    ["minutes", zh ? "支持工时（分钟）" : "Support time (minutes)"],
    ["hourly", zh ? "每小时成本（元）" : "Hourly cost (CNY)"],
  ] as const;
  const save = useMutation({
    mutationFn: (body: Record<string, unknown>) =>
      apiRequest("/api/admin/operations/cost", { method: "PUT", body }),
    onSuccess: async () => {
      setDraft(null);
      await client.invalidateQueries({ queryKey: ["admin-operations"] });
    },
    onError: (error) => {
      if (error instanceof ApiError && [403, 409].includes(error.status))
        void client.invalidateQueries({ queryKey: ["admin-operations"] });
    },
    retry: false,
  });
  const money = (n: number | null) =>
    n == null ? "—" : (n / 100).toLocaleString(locale, { style: "currency", currency: "CNY" });
  const filled = fields.filter(([k]) => c[k] != null).length;
  const full = c.covered === c.days;
  const conflict = draft && draft.revision !== c.revision;
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "上月服务成本" : "Last month’s service costs"}</h2>
          <small>
            {c.month} · {zh ? "平台承担 · 人民币" : "Operator expenses · CNY"}
          </small>
        </div>
        {!draft && (
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              save.reset();
              setDraft(c);
            }}
          >
            {zh ? "录入成本" : "Enter costs"}
          </Button>
        )}
      </div>
      <div className="health-stats">
        {[
          [zh ? "月总成本" : "Monthly total", money(c.total)],
          [zh ? "每托管账号" : "Per managed account", money(c.perAccount)],
          [zh ? "成本项覆盖" : "Cost inputs", filled + " / 4"],
          [zh ? "日快照覆盖" : "Days covered", c.covered + " / " + c.days],
        ].map(([k, v]) => (
          <div className="grid gap-2 content-start" key={k}>
            <small>{k}</small>
            <strong className="break-all">{v}</strong>
          </div>
        ))}
      </div>
      <small>
        {[
          c.total == null ? (zh ? "待补录成本或工时。" : "Cost inputs missing.") : null,
          !full
            ? zh
              ? "当月日快照不完整，暂不分摊。"
              : "Incomplete month. Allocation unavailable."
            : !c.accountDays
              ? zh
                ? "当月无托管账号。"
                : "No managed accounts."
              : zh
                ? "月总成本按当月日均托管账号数分摊。"
                : "Total divided by daily average managed accounts.",
        ].join(" ")}
      </small>
      <div className="flex flex-wrap items-center gap-2">
        <CostEvidence sources={(draft ?? c).sources} />
        <small>
          {zh
            ? "由管理员手动核对。估算和未核对金额仍计入试算。"
            : "Operator reported. Estimates and unchecked amounts still count in simulations."}
        </small>
      </div>
      {!draft && c.revision > 0 && (
        <Expandable title={zh ? "查看金额与来源" : "Amounts and sources"}>
          {fields.map(([k, title]) => (
            <div key={k} className="flow-row">
              <div>
                {title}
                <small>{labels[c.sources?.[k] || "unknown"]}</small>
              </div>
              <strong>{k === "minutes" ? (c.minutes ?? "—") : money(c[k])}</strong>
            </div>
          ))}
        </Expandable>
      )}
      {draft ? (
        <Form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            const body: Record<string, unknown> = {
              month: draft.month,
              revision: draft.revision,
              sources: draft.sources,
            };
            for (const [k] of fields) body[k] = draft[k];
            save.mutate(body);
          }}
        >
          <div className="health-grid">
            {fields.map(([key, title]) => (
              <div key={key} className="grid gap-2">
                <TextField
                  onChange={(value) =>
                    setDraft({
                      ...draft,
                      [key]: value === "" ? null : Math.round(Number(value) * (key === "minutes" ? 1 : 100)),
                      sources: { ...draft.sources, [key]: "" },
                    })
                  }
                  name={key}
                  defaultValue={draft[key] == null ? "" : String(draft[key] / (key === "minutes" ? 1 : 100))}
                  inputMode={key === "minutes" ? "numeric" : "decimal"}
                  maxLength={key === "minutes" ? 7 : 13}
                  isDisabled={save.isPending}
                  pattern={key === "minutes" ? "[0-9]+" : "[0-9]+([.][0-9]{1,2})?"}
                >
                  <Label>{title}</Label>
                  <Input placeholder={zh ? "待补录" : "Unreported"} />
                </TextField>
                <SelectField
                  aria-label={title + (zh ? "来源" : " source")}
                  value={draft.sources?.[key] || "unknown"}
                  isDisabled={save.isPending || draft[key] == null || !Number.isFinite(draft[key])}
                  onChange={(v) =>
                    setDraft({ ...draft, sources: { ...draft.sources, [key]: v === "unknown" ? "" : v } })
                  }
                >
                  {["unknown", records[key], "estimate"].map((source) => (
                    <ListBox.Item key={source} id={source} textValue={labels[source]}>
                      {labels[source]}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </SelectField>
              </div>
            ))}
          </div>
          <small>
            {zh
              ? "仅录入平台承担的费用。确认无费用填 0，留空会清除来源。修改数值后请重新核对来源。"
              : "Operator costs only. Enter 0 for confirmed zero. Blank values clear sources. Check sources again after editing amounts."}
          </small>
          {(conflict || save.isError) && (
            <Alert status="danger">
              <Alert.Content>
                {conflict || (save.error instanceof ApiError && save.error.status === 409)
                  ? zh
                    ? "数据已更新，请取消并重新打开。"
                    : "Costs changed. Cancel and reopen the form."
                  : zh
                    ? "保存失败，请检查金额与工时。"
                    : "Unable to save. Check the amounts and minutes."}
              </Alert.Content>
            </Alert>
          )}
          <div className="flex gap-2">
            <Button type="submit" isDisabled={!!conflict || save.isPending}>
              {zh ? "保存成本" : "Save costs"}
            </Button>
            <Button
              type="button"
              variant="secondary"
              isDisabled={save.isPending}
              onPress={() => {
                save.reset();
                setDraft(null);
              }}
            >
              {zh ? "取消" : "Cancel"}
            </Button>
          </div>
        </Form>
      ) : save.isSuccess ? (
        <Chip color="success">{zh ? "成本已保存" : "Costs saved"}</Chip>
      ) : null}
    </Card>
  );
}
