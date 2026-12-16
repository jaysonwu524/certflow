"use client";

import { Button, Card, Chip, Input, Label, ListBox, Table, TextField } from "@heroui/react";
import { useState } from "react";
import { useLocale } from "@/components/providers/locale-provider";
import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";

type Activation = {
  eligible: number;
  pending: number;
  unknown: number;
  issued: number;
  delivered: number;
  verified: number;
  renewalOnly: number;
  medianHours: number | null;
};
type Allowance = {
  metric: string;
  free: number;
  accounts: number;
  candidates: number;
  established: number;
  transient: number;
  unmapped: number;
};
export type AssessmentReport = {
  activation: Activation;
  allowances: Allowance[] | null;
  cost: { month: string; total: number | null; covered: number; days: number };
};

export function ActivationFunnel({ data: a }: { data: Activation }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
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
        <Chip size="sm">
          {zh ? "观察中 " : "Pending "}
          {a.pending}
        </Chip>
        <Chip size="sm">
          {zh ? "历史不足 " : "Missing history "}
          {a.unknown}
        </Chip>
        <Chip size="sm">
          {zh ? "仅续期路径 " : "Renewal only "}
          {a.eligible ? a.renewalOnly : "—"}
        </Chip>
      </div>
      <small>
        {a.medianHours != null
          ? (zh ? "注册至自动部署中位耗时 " : "Median time from registration to deployment ") +
            a.medianHours.toLocaleString(locale, { maximumFractionDigits: 1 }) +
            (zh ? " 小时。" : " h. ")
          : ""}
        {zh
          ? "仅统计已观察满 7 天的启用账号。签出后仅开启自动续期的账号单列。缺少公网验证记录的目标不计入验证通过。"
          : "Only enabled accounts with a full 7-day window are included. Renewal-only accounts are shown separately. Public verification requires positive evidence."}
      </small>
    </Card>
  );
}

const defaults = { price: "39", conversion: "25", increment: "5" };
export function PricingSimulation({ report: { allowances, cost } }: { report: AssessmentReport }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [metric, setMetric] = useState("sites");
  const [terms, setTerms] = useState(defaults);
  const fields = [
    ["price", zh ? "月价（元）" : "Price / month (CNY)"],
    ["conversion", zh ? "假设转化率（%）" : "Conversion (%)"],
    ["increment", zh ? "每付费账号增量成本（元）" : "Extra cost per payer (CNY)"],
  ] as const;
  const valid =
    Object.values(terms).every((v) => /^[0-9]{1,6}([.][0-9]{1,2})?$/.test(v)) &&
    Number(terms.conversion) <= 100;
  const price = Math.round(Number(terms.price) * 100);
  const contribution = price - Math.round(Number(terms.increment) * 100);
  const conversion = Math.round(Number(terms.conversion) * 100);
  const money = (cents: number) =>
    (cents / 100).toLocaleString(locale, { style: "currency", currency: "CNY" });
  const accounts = allowances?.[0]?.accounts ?? 0;
  const options = [
    ["sites", zh ? "托管网站" : "Managed sites"],
    ["targets", zh ? "自动部署目标" : "Automatic targets"],
    ["addon", zh ? "高级服务附加包" : "Service add-on"],
  ];
  const plans =
    metric === "addon"
      ? [{ free: 0, candidates: accounts, established: 0, transient: 0 }]
      : (allowances?.filter((a) => a.metric === metric) ?? []);
  const scenarios = [{ free: -1, candidates: 0 }, ...plans].map((row) => {
    const expected = (row.candidates * conversion) / 10000;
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
      payers: expected.toLocaleString(locale, { maximumFractionDigits: 2 }),
      revenue: money(Math.round(expected * price)),
      net: cost.total == null ? "—" : money(Math.round(expected * contribution) - cost.total),
    };
  });
  const needed = cost.total != null && contribution > 0 ? Math.ceil(cost.total / contribution) : null;
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "付费方案试算" : "Pricing simulator"}</h2>
          <small>
            {cost.month} · {zh ? "上月托管账号 " : "Managed last month "}
            {allowances == null ? "—" : accounts}
          </small>
        </div>
        <Chip color="accent" variant="soft">
          {zh ? "仅试算" : "Simulation only"}
        </Chip>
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
                setMetric("sites");
              }}
            >
              {zh ? "重置假设" : "Reset"}
            </Button>
          </div>
          {valid ? (
            <>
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
              {metric !== "addon" ? (
                <Expandable title={zh ? "查看候选账号构成" : "Candidate breakdown"}>
                  {plans.map((p) => (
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
                ? "请输入非负金额，最多两位小数，转化率为 0 到 100。"
                : "Use nonnegative amounts with up to two decimals and conversion between 0 and 100."}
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
  );
}
