import type { useLocale } from "@/components/providers/locale-provider";

const labels = {
  scan: "monitor.scan",
  worker: "monitor.worker",
  channel: "monitor.channel",
  overdue: "monitor.overdue",
  renewal_risk: "monitor.renewalRisk",
} as const;

const stages = {
  renewal: "monitor.renewal",
  delivery: "monitor.delivery",
  expiry: "monitor.expiry",
  inspection: "monitor.inspection",
} as const;

type Translate = ReturnType<typeof useLocale>["t"];
export function stageLabel(stage: string, t: Translate) {
  return Object.hasOwn(stages, stage) ? t(stages[stage as keyof typeof stages]) : stage;
}

export function monitorTitle(payload: { kind?: string; name?: string }, t: Translate) {
  const kind = payload.kind || "";
  const name = payload.name || "";
  const title = Object.hasOwn(labels, kind) ? t(labels[kind as keyof typeof labels]) : kind;
  if (kind === "worker") return title;
  return [title, kind === "scan" ? stageLabel(name, t) : name].filter(Boolean).join(" · ");
}
