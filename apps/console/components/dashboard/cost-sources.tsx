"use client";

import { Chip } from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";

export const records = {
  fixed: "bill",
  variable: "bill",
  minutes: "timesheet",
  hourly: "rate",
} as const;
export type CostKey = keyof typeof records;
export type CostSources = Partial<Record<CostKey, string>>;

export const sourceLabels = (zh: boolean): Record<string, string> => ({
  unknown: zh ? "待核对" : "Unchecked",
  bill: zh ? "已核对账单" : "Checked bill",
  timesheet: zh ? "已核对工时记录" : "Checked time log",
  rate: zh ? "已核对人工单价" : "Checked hourly rate",
  estimate: zh ? "估算" : "Estimate",
});

export function CostEvidence({ sources }: { sources?: CostSources }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const keys = Object.keys(records) as CostKey[];
  const checked = keys.filter((k) => sources?.[k] === records[k]).length;
  const estimates = keys.filter((k) => sources?.[k] === "estimate").length;
  return (
    <Chip size="sm" color={checked === keys.length ? "success" : "warning"} variant="soft">
      {zh ? "来源已核对 " : "Sources checked "}
      {checked} / {keys.length}
      {estimates > 0 && (zh ? " · 估算 " : " · Estimated ") + estimates}
    </Chip>
  );
}
