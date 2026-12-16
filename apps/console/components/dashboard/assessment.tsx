"use client";

import { Button, Card, Chip, Input, Label, ListBox, Table, TextField } from "@heroui/react";
import { CostEvidence, type CostSources } from "./cost-sources";
import { MonthlyReview } from "./monthly-review";
import { PilotReview, type Review } from "./pilot-review";
import { defaults, quote, type Allowance } from "./pricing";
import { useState } from "react";
import { useLocale } from "@/components/providers/locale-provider";
import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";

type Milestones = {
  eligible: number;
  issued: number;
  delivered: number;
  verified: number;
  renewalOnly: number;
};
type Activation = Milestones & {
  pending: number;
  unknown: number;
  entries?: (Milestones & { entry: string })[];
  entryStartedAt?: string;
  medianHours: number | null;
};
export type AssessmentReport = {
  review: Review;
  activation: Activation;
  allowances: Allowance[] | null;
  cost: { sources?: CostSources; month: string; total: number | null; covered: number; days: number };
};

export function ActivationFunnel({ data }: { data: Activation }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [selected, setSelected] = useState("all");
  const groups = data.entries ?? [];
  const group = groups.find((row) => row.entry === selected);
  const a = group ?? data;
  const names: Record<string, string> = zh
    ? {
        application: "新申请",
        takeover: "已有网站接管",
        observe: "只读观察",
        history: "来源采集前注册",
        unrecorded: "未记录接入动作",
      }
    : {
        application: "New application",
        takeover: "Existing site takeover",
        observe: "Read-only observation",
        history: "Before tracking",
        unrecorded: "No recorded action",
      };
  const percent = (n: number) =>
    a.eligible
      ? (n / a.eligible).toLocaleString(locale, { style: "percent", maximumFractionDigits: 1 })
      : "—";
  const stages = [
    [zh ? "满 7 天的注册账号" : "Eligible registrations", a.eligible],
    [zh ? "成功签出证书" : "Issued a certificate", a.issued],
    [zh ? "完成自动部署" : "Automatic deployment", a.delivered],
    [zh ? "公网验证通过" : "Public TLS verified", a.verified],
  ] as const;
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <h2>{zh ? "7 日接入漏斗" : "First 7 days after signup"}</h2>
        <small>{zh ? "按所选周期内的注册账号统计" : "Accounts registered in the selected period"}</small>
      </div>
      {groups.length > 0 && (
        <div className="health-grid items-center">
          <SelectField
            label={zh ? "首次接入方式" : "First action"}
            value={group?.entry ?? "all"}
            onChange={setSelected}
          >
            <ListBox.Item id="all" textValue={zh ? "全部账号" : "All accounts"}>
              {zh ? "全部账号" : "All accounts"} · {data.eligible}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {groups.map((row) => (
              <ListBox.Item key={row.entry} id={row.entry} textValue={names[row.entry]}>
                {names[row.entry]} · {row.eligible}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </SelectField>
          <small>
            {zh
              ? "按首次申请或确认的 ALB、1Panel 计划分组。各阶段统计该组账号在 7 天内的后续行为。只读观察和复用已有证书无需新签发。"
              : "Grouped by first application or confirmed ALB or 1Panel plan. Stages show subsequent account activity within 7 days. Observation and reuse do not require new issuance."}
          </small>
        </div>
      )}
      <div className="health-stats">
        {stages.map(([label, n]) => (
          <div className="grid gap-2" key={label}>
            <small>{label}</small>
            <strong>{a.eligible ? n : "—"}</strong>
            <small>{percent(n)}</small>
          </div>
        ))}
      </div>
      <div className="flex flex-wrap gap-3">
        {!group && (
          <>
            <Chip size="sm">
              {zh ? "观察中 " : "Pending "}
              {data.pending}
            </Chip>
            <Chip size="sm">
              {zh ? "历史不足 " : "Missing history "}
              {data.unknown}
            </Chip>
          </>
        )}
        <Chip size="sm">
          {zh ? "仅续期路径 " : "Renewal only "}
          {a.eligible ? a.renewalOnly : "—"}
        </Chip>
      </div>
      <small>
        {!group && data.medianHours != null
          ? (zh ? "注册至自动部署中位耗时 " : "Median time from registration to deployment ") +
            data.medianHours.toLocaleString(locale, { maximumFractionDigits: 1 }) +
            (zh ? " 小时。" : " h. ")
          : ""}
        {zh
          ? "仅统计已观察满 7 天的启用账号。签出后仅开启自动续期的账号单列。缺少公网验证记录的目标不计入验证通过。"
          : "Only enabled accounts with a full 7-day window are included. Renewal-only accounts are shown separately. Public verification requires positive evidence."}
      </small>
      {data.entryStartedAt && (
        <small>
          {zh ? "来源采集开始于 " : "Source tracking started "}
          {new Date(data.entryStartedAt).toLocaleString(locale, { timeZone: "Asia/Shanghai" })} · UTC+8
        </small>
      )}
    </Card>
  );
}

export function PricingSimulation({ report: { allowances, cost, review } }: { report: AssessmentReport }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [metric, setMetric] = useState("sites");
  const [terms, setTerms] = useState(defaults);
  const [billing, setBilling] = useState("monthly");
  const [model, setModel] = useState("flat");
  const tiered = metric !== "addon" && model === "tiers";
  const annual = billing === "annual";
  const pricing = quote(terms, annual, tiered);
  const fields: [keyof typeof defaults, string][] = [
    ["price", zh ? "月价（元）" : "Price / month (CNY)"],
    ["conversion", zh ? "假设转化率（%）" : "Conversion (%)"],
    ["increment", zh ? "每付费账号增量成本（元）" : "Extra cost per payer (CNY)"],
  ];
  if (tiered) fields.push(["premium", zh ? "超过 10 个的月价（元）" : "Over 10 / month (CNY)"]);
  if (annual) fields.push(["discount", zh ? "年付减免（%）" : "Annual discount (%)"]);
  const money = (cents: number) =>
    (cents / 100).toLocaleString(locale, { style: "currency", currency: "CNY" });
  const accounts = allowances?.[0]?.accounts ?? 0;
  const options = [
    ["sites", zh ? "托管网站" : "Managed sites"],
    ["targets", zh ? "自动部署目标" : "Automatic targets"],
    ["addon", zh ? "高级服务附加包" : "Service add-on"],
  ];
  const monthly = allowances?.filter((a) => a.metric === metric) ?? [];
  const plans = metric === "addon" ? [{ free: 0, candidates: accounts, higher: 0 }] : monthly;
  const scenarios = [{ free: -1, candidates: 0, higher: 0 }, ...plans].map((row) => {
    const estimate = pricing?.project(row.candidates, row.higher, cost.total);
    return {
      label:
        row.free === -1
          ? zh
            ? "继续免费"
            : "Free"
          : metric === "addon"
            ? zh
              ? "自愿加购"
              : "Optional add-on"
            : zh
              ? "免费 " + row.free + " 个"
              : row.free + " included",
      candidates: row.candidates,
      payers: estimate?.expected.toLocaleString(locale, { maximumFractionDigits: 2 }),
      revenue: estimate ? money(estimate.revenue) : "—",
      net: estimate?.net == null ? "—" : money(estimate.net),
      estimate,
      upper: tiered ? row.higher : 0,
    };
  });
  const usage = monthly[0];
  const needed = pricing?.project(1, 0, cost.total).needed;
  return (
    <>
      <Card className="flow-panel flow-stack">
        <div className="flow-heading">
          <div>
            <h2>{zh ? "付费方案试算" : "Pricing simulator"}</h2>
            <small>
              {cost.month} · {zh ? "上月托管账号 " : "Managed last month "}
              {allowances == null ? "—" : accounts}
            </small>
          </div>
          <div className="flex flex-wrap gap-2">
            <CostEvidence sources={cost.sources} />
            <Chip color="accent" variant="soft">
              {zh ? "仅试算" : "Simulation only"}
            </Chip>
          </div>
        </div>
        {accounts ? (
          <>
            <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
              <SelectField label={zh ? "计价方式" : "Model"} value={metric} onChange={setMetric}>
                {options.map(([id, label]) => (
                  <ListBox.Item key={id} id={id} textValue={label}>
                    {label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </SelectField>
              {metric !== "addon" && (
                <SelectField label={zh ? "付费档位" : "Pricing tiers"} value={model} onChange={setModel}>
                  {["flat", "tiers"].map((v, i) => {
                    const name = i
                      ? zh
                        ? "两档 · 以 10 为界"
                        : "Two tiers · split at 10"
                      : zh
                        ? "单档"
                        : "Single tier";
                    return (
                      <ListBox.Item key={v} id={v} textValue={name}>
                        {name}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    );
                  })}
                </SelectField>
              )}
              <SelectField label={zh ? "付费周期" : "Billing cycle"} value={billing} onChange={setBilling}>
                {["monthly", "annual"].map((v, i) => {
                  const name = i ? (zh ? "年付" : "Annual") : zh ? "月付" : "Monthly";
                  return (
                    <ListBox.Item key={v} id={v} textValue={name}>
                      {name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  );
                })}
              </SelectField>
              {fields.map(([key, title]) => (
                <TextField
                  key={key}
                  inputMode="decimal"
                  maxLength={9}
                  value={terms[key]}
                  onChange={(value) => setTerms({ ...terms, [key]: value })}
                >
                  <Label>{title}</Label>
                  <Input />
                </TextField>
              ))}
            </div>
            <div className="flow-heading">
              <small>
                {zh
                  ? "初始参数来自演示算例。增量成本包含额外支持与支付费用。"
                  : "Defaults are illustrative. Extra costs include support and payment fees."}
              </small>
              <Button
                size="sm"
                variant="secondary"
                onPress={() => {
                  setTerms(defaults);
                  setModel("flat");
                  setBilling("monthly");
                  setMetric("sites");
                }}
              >
                {zh ? "重置假设" : "Reset"}
              </Button>
            </div>
            {pricing ? (
              <>
                {annual && (
                  <small>
                    {zh ? "年付金额 " : "Annual invoice "}
                    {money(pricing.base)}
                    {tiered ? " / " + money(pricing.high) : ""}
                    {zh ? "，下表按 12 个月分摊。" : " · allocated across 12 months."}
                  </small>
                )}
                <div className="grid gap-3 lg:hidden">
                  {scenarios.map((row) => (
                    <Card key={row.label} className="grid gap-2 p-3" variant="secondary">
                      <div className="flex items-center justify-between gap-2">
                        <strong>{row.label}</strong>
                        <small>
                          {zh ? "月余额 " : "Net "}
                          <b>{row.net}</b>
                        </small>
                      </div>
                      <small>
                        {zh ? "候选 " : "Candidates "}
                        {row.candidates} · {zh ? "预计付费 " : "Expected payers "}
                        {row.payers} · {zh ? "月收入 " : "Revenue "}
                        {row.revenue}
                      </small>
                    </Card>
                  ))}
                </div>
                <div className="hidden lg:block">
                  <Table variant="secondary">
                    <Table.ScrollContainer>
                      <Table.Content aria-label={zh ? "方案对比" : "Scenario comparison"}>
                        <Table.Header>
                          <Table.Column isRowHeader>{zh ? "方案" : "Plan"}</Table.Column>
                          <Table.Column>{zh ? "候选账号" : "Candidates"}</Table.Column>
                          <Table.Column>{zh ? "预计付费账号" : "Expected payers"}</Table.Column>
                          <Table.Column>{zh ? "预计月收入" : "Revenue"}</Table.Column>
                          <Table.Column>{zh ? "预计月余额" : "Net balance"}</Table.Column>
                        </Table.Header>
                        <Table.Body>
                          {scenarios.map((row) => (
                            <Table.Row key={row.label}>
                              <Table.Cell>{row.label}</Table.Cell>
                              <Table.Cell>{row.candidates}</Table.Cell>
                              <Table.Cell>{row.payers}</Table.Cell>
                              <Table.Cell>{row.revenue}</Table.Cell>
                              <Table.Cell>{row.net}</Table.Cell>
                            </Table.Row>
                          ))}
                        </Table.Body>
                      </Table.Content>
                    </Table.ScrollContainer>
                  </Table>
                </div>
                <div className="flow-heading">
                  <strong>
                    {cost.total == null
                      ? zh
                        ? "补录成本后可计算盈亏平衡点"
                        : "Enter costs to calculate break-even"
                      : tiered
                        ? zh
                          ? "按各方案的候选档位比例估算盈亏平衡"
                          : "Break-even uses each plan’s tier mix"
                        : needed == null
                          ? zh
                            ? "每个付费账号的净贡献未转正"
                            : "Non-positive contribution per payer"
                          : zh
                            ? "盈亏平衡至少需要 " + needed + " 个付费账号"
                            : "Break-even requires " + needed + " paying accounts"}
                  </strong>
                  <small>
                    {zh ? "上月服务成本 " : "Service costs "}
                    {cost.total == null ? "—" : money(cost.total)}
                  </small>
                </div>
                <div className="flow-stack">
                  <div className="flow-heading">
                    <h2>{zh ? "大客户影响" : "Concentration"}</h2>
                    {usage && (
                      <small>
                        {zh ? "前五大账号用量占比 " : "Top five usage share "}
                        {usage.volume
                          ? (usage.topFive / usage.volume).toLocaleString(locale, {
                              style: "percent",
                              maximumFractionDigits: 1,
                            })
                          : "—"}
                      </small>
                    )}
                  </div>
                  {scenarios.slice(1).map((row) => (
                    <div key={row.label} className="flow-row">
                      <div>
                        {row.label}
                        <small>
                          {tiered
                            ? zh
                              ? "基础档 " +
                                (row.candidates - row.upper) +
                                " 个 · 高档 " +
                                row.upper +
                                " 个 · "
                              : "Base " + (row.candidates - row.upper) + " · Upper " + row.upper + " · "
                            : ""}
                          {zh ? "盈亏平衡 " : "Break-even "}
                          {row.estimate?.needed == null
                            ? "—"
                            : row.estimate.needed + (zh ? " 个" : " payers")}
                        </small>
                      </div>
                      <div className="text-right">
                        <small>{zh ? "移除最高价候选后月余额" : "Net without one top payer"}</small>
                        <strong>
                          {row.estimate?.withoutLargest == null ? "—" : money(row.estimate.withoutLargest)}
                        </strong>
                      </div>
                    </div>
                  ))}
                  <small>
                    {zh
                      ? "用量按上月逐日累加。移除一名最高价候选时，基线成本保持不变。分档取第 7 高的日用量。"
                      : "Usage sums daily counts. Removing one highest-priced candidate keeps baseline costs fixed. Tier assignment uses the seventh-highest day."}
                  </small>
                </div>
                {metric !== "addon" ? (
                  <Expandable title={zh ? "查看候选账号构成" : "Candidate breakdown"}>
                    {monthly.map((p) => (
                      <div className="flow-row" key={p.free}>
                        <div>
                          {zh ? "免费 " + p.free + " 个" : p.free + " included"}
                          <small>
                            {zh
                              ? "此前已托管 " +
                                p.established +
                                " 个 · 上月首次观测 " +
                                (p.candidates - p.established) +
                                " 个 · 短期超额已排除 " +
                                p.transient +
                                " 个"
                              : "Previously managed " +
                                p.established +
                                " · First observed " +
                                (p.candidates - p.established) +
                                " · Briefly over limit " +
                                p.transient}
                          </small>
                        </div>
                        <strong>
                          {(p.candidates / accounts).toLocaleString(locale, {
                            style: "percent",
                            maximumFractionDigits: 1,
                          })}
                        </strong>
                      </div>
                    ))}
                  </Expandable>
                ) : null}
                <small>
                  {metric === "addon"
                    ? zh
                      ? "附加包以全部托管账号为潜在受众，需求尚待访谈验证。"
                      : "The add-on assumes all managed accounts are potential buyers. Demand is unverified."
                    : zh
                      ? "上月至少 7 天超过免费额度才计入候选。"
                      : "Accounts must exceed the limit on at least 7 days. "}
                  {metric === "sites" && allowances?.[0]?.unmapped
                    ? zh
                      ? "有 " + allowances[0].unmapped + " 个账号含未映射目标，网站用量可能偏低。"
                      : allowances[0].unmapped + " accounts have unmapped targets. "
                    : ""}
                  {zh
                    ? "预计人数按期望值计算，不会生成订单或改变权益。"
                    : "Expected counts may be fractional. Simulation does not create orders or change access."}
                </small>
              </>
            ) : (
              <small role="alert">
                {zh
                  ? "请输入非负金额，最多两位小数。高档月价不得低于基础档，百分比为 0 到 100。"
                  : "Use nonnegative prices with up to two decimals. Upper price must be at least the base. Percentages range from 0 to 100."}
              </small>
            )}
          </>
        ) : (
          <small>
            {allowances == null
              ? zh
                ? "上月快照覆盖 " + cost.covered + " / " + cost.days + " 天，待完整月份后试算。"
                : "Waiting for a complete month. Days covered " + cost.covered + " / " + cost.days
              : zh
                ? "上月没有托管账号，暂无可试算样本。"
                : "No managed accounts last month."}
          </small>
        )}
      </Card>
      <PilotReview review={review} plans={monthly} profitable={pricing?.profitable ?? null} />
      <MonthlyReview
        key={cost.month}
        month={cost.month}
        metric={metric}
        tiered={tiered}
        annual={annual}
        terms={terms}
        valid={!!pricing}
      />
    </>
  );
}
