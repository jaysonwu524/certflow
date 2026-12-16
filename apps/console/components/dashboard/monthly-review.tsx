"use client";

import { Alert, Button, Card, Chip, Form, Input, Label, ListBox, TextField } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useLocale } from "@/components/providers/locale-provider";
import { SelectField } from "@/components/ui/select-field";
import { Expandable } from "@/components/ui/expandable";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import { quote, type Allowance, type defaults } from "./pricing";
import { CostEvidence, type CostSources } from "./cost-sources";
import type { Review } from "./pilot-review";

type Plan = {
  month: string;
  metric: string;
  annual: boolean;
  price: number;
  premium: number | null;
  discount: number;
  increment: number;
  conversion: number;
};
type Entry = Plan & {
  revision: number;
  free: number;
  offer: string;
  benefits: string;
  interviewed: number;
  interested: number;
  objection: string;
  incidents: string;
  decision: string;
};
type Snapshot = {
  input: Entry;
  asOf: string;
  usage: Allowance | null;
  cost: { sources?: CostSources; total: number | null; covered: number; days: number };
  review: Review;
};

const path = "/api/admin/operations/reviews";
const queryKey = ["admin-operations", "reviews"];
const cents = (value: string) => Math.round(Number(value) * 100);

function Choice({
  title,
  options,
  value,
  onChange,
}: {
  title: string;
  options: Record<string, string>;
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <SelectField label={title} value={value} onChange={onChange}>
      {Object.entries(options).map(([id, text]) => (
        <ListBox.Item key={id} id={id} textValue={text}>
          {text}
          <ListBox.ItemIndicator />
        </ListBox.Item>
      ))}
    </SelectField>
  );
}

export function MonthlyReview({
  month,
  metric,
  annual,
  tiered,
  terms,
  valid,
}: {
  month: string;
  metric: string;
  annual: boolean;
  tiered: boolean;
  terms: typeof defaults;
  valid: boolean;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const client = useQueryClient();
  const [offset, setOffset] = useState(0);
  const history = useQuery({
    queryKey: [...queryKey, offset],
    gcTime: 0,
    retry: false,
    refetchInterval: 60000,
    queryFn: ({ signal }) =>
      apiRequest<{ items: Snapshot[] }>(path + "?offset=" + offset, { signal, cache: "no-store" }),
  });
  const items = history.data?.items ?? [];
  const [draft, setDraft] = useState<(Plan & { revision: number }) | null>(null);
  const [free, setFree] = useState("3");
  const [objection, setObjection] = useState("unknown");
  const [incidents, setIncidents] = useState("unknown");
  const [decision, setDecision] = useState("observe");
  const [invalid, setInvalid] = useState(false);
  const save = useMutation({
    mutationFn: (body: Entry) => apiRequest(path, { method: "POST", body }),
    onSuccess: async () => {
      setDraft(null);
      await client.invalidateQueries({ queryKey });
    },
    onError: () => {
      void client.invalidateQueries({ queryKey });
    },
    retry: false,
  });
  const objections: Record<string, string> = {
    none: zh ? "无" : "None",
    price: zh ? "价格偏高" : "Price",
    benefits: zh ? "权益不匹配" : "Benefits",
    need: zh ? "暂无需求" : "No need",
    trust: zh ? "可靠性顾虑" : "Reliability",
    unknown: zh ? "尚不明确" : "Unknown",
  };
  const risks: Record<string, string> = {
    unknown: zh ? "待核实" : "Not reviewed",
    clear: zh ? "已核实，无未解决事故" : "Reviewed, none open",
    open: zh ? "仍有未解决事故" : "Open incidents",
  };
  const decisions: Record<string, string> = {
    observe: zh ? "继续观察" : "Observe",
    revise: zh ? "调整方案" : "Revise",
    discuss: zh ? "提交试点评审" : "Discuss pilot",
  };
  const money = (n: number | null | undefined) =>
    n == null ? "—" : (n / 100).toLocaleString(locale, { style: "currency", currency: "CNY" });
  const describe = (p: Plan) => {
    const label =
      p.metric === "addon"
        ? zh
          ? "高级服务附加包"
          : "Service add-on"
        : p.metric === "targets"
          ? zh
            ? "自动部署目标"
            : "Automatic targets"
          : zh
            ? "托管网站"
            : "Managed sites";
    return [
      label,
      (zh ? "月价 " : "Monthly ") +
        money(p.price) +
        (p.premium == null ? "" : (zh ? " · 超过 10 个 " : " · Over 10 ") + money(p.premium)),
      p.annual
        ? (zh ? "年付减免 " : "Annual discount ") + p.discount / 100 + "%"
        : zh
          ? "月付"
          : "Monthly billing",
    ].join(" · ");
  };
  function begin() {
    save.reset();
    setInvalid(false);
    setFree("3");
    setDecision("observe");
    setIncidents("unknown");
    setObjection("unknown");
    setDraft({
      month,
      metric,
      annual,
      price: cents(terms.price),
      premium: tiered ? cents(terms.premium) : null,
      conversion: cents(terms.conversion),
      discount: annual ? cents(terms.discount) : 0,
      increment: cents(terms.increment),
      revision: items[0]?.input.month === month ? items[0].input.revision : 0,
    });
  }
  const canSave = valid && Number(terms.price) > 0 && (!annual || Number(terms.discount) < 100);
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <div>
          <h2>{zh ? "访谈与月度复盘" : "Interviews and monthly reviews"}</h2>
          <small>
            {zh
              ? "按上个自然月归档，保存时记录当时的运营数据。"
              : "Snapshots use the previous calendar month and evidence at save time."}
          </small>
        </div>
        {!draft && offset === 0 && (
          <Button
            size="sm"
            variant="secondary"
            isDisabled={!history.isSuccess || !canSave || save.isPending}
            onPress={begin}
          >
            {zh ? "新建复盘" : "New review"}
          </Button>
        )}
      </div>
      {!canSave && !draft && (
        <small>
          {zh ? "请先在试算区填写有效的正价方案。" : "Enter a valid positive price in the simulator first."}
        </small>
      )}
      {history.isError ? (
        <Alert status="danger">
          <Alert.Content>
            {zh
              ? "无法读取历史复盘，请检查管理员权限。"
              : "Cannot read review history. Check administrator access."}
          </Alert.Content>
        </Alert>
      ) : (
        <>
          {draft ? (
            <Form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                const data = new FormData(e.currentTarget);
                const get = (key: string) => String(data.get(key) ?? "").trim();
                const interviewed = Number(get("interviewed")),
                  interested = Number(get("interested"));
                if (
                  !get("offer") ||
                  !get("benefits") ||
                  !get("interviewed") ||
                  !get("interested") ||
                  interested > interviewed ||
                  interviewed > 1000000
                ) {
                  setInvalid(true);
                  return;
                }
                setInvalid(false);
                save.mutate({
                  ...draft,
                  offer: get("offer"),
                  benefits: get("benefits"),
                  interviewed,
                  interested,
                  incidents,
                  decision,
                  objection: interested === interviewed ? "none" : objection,
                  free: draft.metric === "addon" ? 0 : Number(free),
                });
              }}
            >
              <div>
                <strong>
                  {draft.month} · {describe(draft)}
                </strong>
                <small>
                  {zh
                    ? "沿用打开表单时的报价。仅填同一报价与权益下的去重账号数，勿填个人资料。"
                    : "Prices are frozen when opened. Count unique accounts under these terms. Omit personal details."}
                </small>
              </div>
              <div className="health-grid">
                <TextField name="offer" isRequired maxLength={40}>
                  <Label>{zh ? "报价版本" : "Offer version"}</Label>
                  <Input placeholder="V1" />
                </TextField>
                {draft.metric !== "addon" && (
                  <Choice
                    title={zh ? "免费额度" : "Free allowance"}
                    options={{ 1: "1", 3: "3", 5: "5" }}
                    value={free}
                    onChange={setFree}
                  />
                )}
                <TextField name="benefits" maxLength={160} isRequired className="col-span-full">
                  <Label>{zh ? "报价包含的权益" : "Included benefits"}</Label>
                  <Input />
                </TextField>
                {(["interviewed", "interested"] as const).map((name, i) => (
                  <TextField
                    key={name}
                    name={name}
                    isRequired
                    inputMode="numeric"
                    maxLength={7}
                    pattern="[0-9]+"
                  >
                    <Label>
                      {i
                        ? zh
                          ? "愿意试用的账号数"
                          : "Interested accounts"
                        : zh
                          ? "受访账号数"
                          : "Interviewed accounts"}
                    </Label>
                    <Input />
                  </TextField>
                ))}
                <Choice
                  title={zh ? "主要拒绝原因" : "Main objection"}
                  options={Object.fromEntries(Object.entries(objections).filter(([id]) => id !== "none"))}
                  value={objection}
                  onChange={setObjection}
                />
                <Choice
                  title={zh ? "严重事故核查" : "Critical incident review"}
                  options={risks}
                  value={incidents}
                  onChange={setIncidents}
                />
                <Choice
                  title={zh ? "复盘结论" : "Decision"}
                  options={decisions}
                  value={decision}
                  onChange={setDecision}
                />
              </div>
              {invalid && (
                <small role="alert">
                  {zh
                    ? "请填写版本和权益，并确认愿意试用数不超过受访数。"
                    : "Check the offer and benefits. Interest cannot exceed interviews."}
                </small>
              )}
              {save.isError && (
                <small role="alert">
                  {save.error instanceof ApiError && save.error.status === 409
                    ? zh
                      ? "复盘版本或月份已变更，请刷新后重新填写。"
                      : "Review or month changed. Refresh and reopen."
                    : zh
                      ? "保存失败，请检查输入后重试。"
                      : "Save failed. Check your inputs."}
                </small>
              )}
              <div className="flex gap-2">
                <Button type="submit" isDisabled={save.isPending}>
                  {zh ? "保存复盘" : "Save review"}
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  isDisabled={save.isPending}
                  onPress={() => {
                    setDraft(null);
                    save.reset();
                  }}
                >
                  {zh ? "取消" : "Cancel"}
                </Button>
              </div>
            </Form>
          ) : save.isSuccess ? (
            <Chip color="success">{zh ? "复盘已保存" : "Review saved"}</Chip>
          ) : null}
          {history.isSuccess && !items.length && (
            <small>{zh ? "还没有复盘记录。" : "No saved reviews yet."}</small>
          )}
          {items.slice(0, 12).map(({ input: p, usage, cost, review: r, asOf }) => {
            const projection = quote(
              {
                price: String(p.price / 100),
                premium: String((p.premium ?? p.price) / 100),
                conversion: String(p.conversion / 100),
                discount: String(p.discount / 100),
                increment: String(p.increment / 100),
              },
              p.annual,
              p.premium != null,
            );
            const result = usage ? projection?.project(usage.candidates, usage.higher, cost.total) : null;
            const met = p.interviewed >= 5 && p.interested >= 3;
            return (
              <Expandable
                key={p.month + "-" + p.revision}
                title={p.month + " · #" + p.revision + " · " + p.offer + " · " + decisions[p.decision]}
              >
                <div className="grid gap-3 py-2 break-words">
                  <strong>
                    {describe(p)}
                    {p.free ? (zh ? " · 免费 " : " · Included ") + p.free : ""}
                  </strong>
                  <small>{p.benefits}</small>
                  <div className="flex flex-wrap gap-2">
                    <Chip color={met ? "success" : "default"}>
                      {zh ? "愿意试用 " : "Interested "}
                      {p.interested} / {p.interviewed}
                    </Chip>
                    <Chip color={p.incidents === "clear" ? "success" : "warning"}>{risks[p.incidents]}</Chip>
                  </div>
                  <small>
                    {zh ? "主要拒绝原因 " : "Main objection "}
                    {objections[p.objection]} ·{" "}
                    {zh ? "访谈参考值为受访 5 个、愿意试用 3 个。" : "Target 5 interviews, 3 interested."}
                  </small>
                  <small>
                    {zh ? "候选账号 " : "Candidates "}
                    {usage?.candidates ?? "—"} · {zh ? "假设转化率 " : "Conversion "}
                    {p.conversion / 100}% · {zh ? "增量成本 " : "Extra cost "}
                    {money(p.increment)}
                  </small>
                  <CostEvidence sources={cost.sources} />
                  <strong>
                    {zh ? "服务成本 " : "Costs "}
                    {money(cost.total)} · {zh ? "预计月收入 " : "Revenue "}
                    {money(result?.revenue)} · {zh ? "预计月余额 " : "Net "}
                    {money(result?.net)}
                  </strong>
                  <small>
                    {zh ? "90 日留存 " : "Day 90 retention "}
                    {r.retained} / {r.eligible - r.missing} · {zh ? "按期续期 " : "On time "}
                    {r.onTime} / {r.due} · {zh ? "月快照 " : "Days "}
                    {cost.covered} / {cost.days}
                  </small>
                  <small>
                    {new Date(asOf).toLocaleString(locale, { timeZone: "Asia/Shanghai" })} · UTC+8
                  </small>
                </div>
              </Expandable>
            );
          })}
          {!draft && (offset > 0 || items.length > 12) && (
            <div className="flex gap-2">
              <Button isDisabled={!offset} onPress={() => setOffset(offset - 12)}>
                {zh ? "上一页" : "Previous"}
              </Button>
              <Button isDisabled={items.length <= 12} onPress={() => setOffset(offset + 12)}>
                {zh ? "下一页" : "Next"}
              </Button>
            </div>
          )}
        </>
      )}
      <small>
        {zh
          ? "保存仅添加内部记录，不会向受访者发消息或开启收费。"
          : "Saving adds an internal record. No messages or billing are triggered."}
      </small>
    </Card>
  );
}
