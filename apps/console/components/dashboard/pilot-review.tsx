"use client";

import { Card, Chip } from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";
import type { Allowance } from "./pricing";

export type Review = {
  months: number;
  eligible: number;
  retained: number;
  missing: number;
  owners: number;
  due: number;
  onTime: number;
  days: number;
};

export function PilotReview({
  review: r,
  plans,
  profitable,
}: {
  review: Review;
  plans: Allowance[];
  profitable: boolean | null;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const rate = (a: number, b: number) =>
    b ? (a / b).toLocaleString(locale, { style: "percent", maximumFractionDigits: 2 }) : "—";
  const observed = r.eligible - r.missing;
  const checks: [string, string, boolean | null][] = [
    [
      zh ? "90 日留存" : "Day 90 retention",
      zh
        ? r.months +
          " 批 · 留存 " +
          r.retained +
          " / " +
          observed +
          "（" +
          rate(r.retained, observed) +
          "）· 缺样 " +
          r.missing +
          "。参考值为 2 批、30 个账号、60%。"
        : r.months +
          " cohorts · " +
          r.retained +
          " / " +
          observed +
          " retained (" +
          rate(r.retained, observed) +
          ") · " +
          r.missing +
          " missing. Target 2 cohorts, 30 accounts, 60%.",
      r.months < 2 || observed < 30 || r.missing > 0 ? null : r.retained / observed >= 0.6,
    ],
    [
      zh ? "自动续期覆盖" : "Automatic renewals",
      zh
        ? "近 90 日有 " + r.owners + " 个账号完成自动续期，参考值为 10 个。"
        : r.owners + " accounts renewed in 90 days. Target 10.",
      r.days < 90 ? null : r.owners >= 10,
    ],
    [
      zh ? "按期续期" : "On-time renewal",
      zh
        ? r.onTime +
          " / " +
          r.due +
          " 轮（" +
          rate(r.onTime, r.due) +
          "）· 日快照 " +
          r.days +
          " / 90。参考值为 30 轮、99%。"
        : r.onTime +
          " / " +
          r.due +
          " cycles (" +
          rate(r.onTime, r.due) +
          ") · " +
          r.days +
          " / 90 days observed. Target 30 cycles, 99%.",
      r.days < 90 || r.due < 30 ? null : r.onTime / r.due >= 0.99,
    ],
    ...plans.map((p): [string, string, boolean | null] => [
      zh ? "免费 " + p.free + " 个" : p.free + " included",
      zh
        ? "前月 " +
          (p.previous ?? "—") +
          " 个 · 上月 " +
          p.candidates +
          " 个。参考值为连续两个月各 10 个超额账号。"
        : "Previous " +
          (p.previous ?? "—") +
          " · last month " +
          p.candidates +
          ". Target 10 above limit in each month.",
      p.previous == null ? null : p.previous >= 10 && p.candidates >= 10,
    ]),
    [
      zh ? "新增付费账号的净贡献" : "Contribution per payer",
      zh
        ? "按当前方案最低付费档折算，单价应高于每账号增量成本。"
        : "The lowest paid tier should cover incremental costs after discounts.",
      profitable,
    ],
  ];
  return (
    <Card className="flow-panel flow-stack">
      <div className="flow-heading">
        <h2>{zh ? "付费试点条件" : "Pilot readiness"}</h2>
        <Chip variant="soft">{zh ? "内部评估" : "Internal review"}</Chip>
      </div>
      <small>
        {zh
          ? "按首次观测到托管的自然月分批，整批满 90 天后纳入。续期取最近 90 个完整日。以下门槛为初始假设。"
          : "Cohorts enter once their full first-observed month has aged 90 days. Renewals cover 90 completed days. Thresholds are provisional."}
      </small>
      {checks.map(([title, description, pass]) => (
        <div key={title} className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <strong className="text-sm">{title}</strong>
            <small>{description}</small>
          </div>
          <Chip size="sm" variant="soft" color={pass === null ? "default" : pass ? "success" : "warning"}>
            {pass === null
              ? zh
                ? "继续观察"
                : "Observe"
              : pass
                ? zh
                  ? "达到参考值"
                  : "Met"
                : zh
                  ? "未达到"
                  : "Below"}
          </Chip>
        </div>
      ))}
      <small>
        {zh
          ? "试点前还需核实严重事故已解决，并访谈至少 5 个独立账号，其中至少 3 个愿按同一报价和权益试用。超额记录只能说明用量，付费意愿仍待确认。"
          : "Review unresolved critical incidents and interview at least five independent accounts. Confirm interest from three at the same price and terms. Usage alone cannot establish demand."}
      </small>
    </Card>
  );
}
