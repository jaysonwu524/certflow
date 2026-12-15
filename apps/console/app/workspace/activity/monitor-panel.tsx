"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useLocale } from "@/components/providers/locale-provider";
import type { Monitoring } from "@/lib/api";
import { formatDateTime } from "@/lib/presentation";
import { monitorTitle, stageLabel } from "@/lib/monitor";
import s from "../controls.module.css";
import w from "../workspace.module.css";

export function MonitorPanel({ data }: { data: Monitoring | null }) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const params = useSearchParams();
  const detail = params.has("incidentId");
  if (!data) return <p role="alert">{zh ? "暂时无法读取监测记录。" : "Monitoring unavailable."}</p>;
  const system = data.stages && !params.has("certificateId") && !detail;
  if (!data.incidents.length && !system && !detail) return null;
  const time = (stamp: string | null) => formatDateTime(stamp, locale, zh ? "尚无记录" : "No record");
  const open = data.incidents.filter((i) => !i.closedAt);
  const closed = data.incidents.filter((i) => i.closedAt);
  function incident(i: Monitoring["incidents"][number]) {
    const title = monitorTitle(i, t);
    return (
      <article className={s.line} key={i.id}>
        <div>
          {detail ? <b>{title}</b> : <Link href={"/workspace/activity?incidentId=" + i.id}>{title}</Link>}
          <small>
            {time(i.openedAt)}
            {i.closedAt && " → " + time(i.closedAt)}
          </small>
          {i.certificateId && (
            <Link href={"/workspace?selected=" + i.certificateId}>
              {zh ? "查看证书" : "View certificate"} →
            </Link>
          )}
          {i.kind === "overdue" && (
            <small>
              {zh ? "策略" : "Policy"} · {i.component.slice(0, 8)}
            </small>
          )}
        </div>
        <b className={i.closedAt ? w.ok : w.warn}>
          {i.resolution === "disabled"
            ? t("status.disabled")
            : i.closedAt
              ? t("status.recovered")
              : i.severity === "critical"
                ? zh
                  ? "紧急"
                  : "Critical"
                : zh
                  ? "需处理"
                  : "Warning"}
        </b>
      </article>
    );
  }
  return (
    <section className={s.panel}>
      <div className={s.line}>
        <h2>{detail ? (zh ? "告警详情" : "Incident") : zh ? "自动化监测" : "Automation health"}</h2>
        {system && <small>{zh ? "外部监测未确认" : "External monitoring unconfirmed"}</small>}
      </div>
      {detail && !data.incidents.length && <p>{zh ? "未找到可查看的告警。" : "Incident unavailable."}</p>}
      {open.map(incident)}
      {system && (
        <details open={open.some((i) => i.kind === "scan" || i.kind === "worker")}>
          <summary>
            {zh ? "控制面心跳" : "Service heartbeat"} · {time(data.heartbeat)}
          </summary>
          <small>
            {zh ? "最近领取检查" : "Worker poll"} · {time(data.worker)}　{zh ? "有效租约" : "Active leases"} ·{" "}
            {data.leased}　{zh ? "最长排队" : "Oldest due"} · {Math.floor(data.oldestDueSeconds)}s
          </small>
          <div className={s.stages}>
            {data.stages?.map((stage) => (
              <div key={stage.stage}>
                <b>{stageLabel(stage.stage, t)}</b>
                <small>
                  {zh ? "最近成功" : "Last success"} · {time(stage.succeededAt)}
                </small>
                {stage.failures > 0 ? (
                  <span className={w.warn}>
                    {zh ? `连续失败 ${stage.failures} 次` : `${stage.failures} consecutive failures`} ·{" "}
                    {stage.errorCode}
                  </span>
                ) : (
                  stage.finishedAt && (
                    <small>
                      {zh ? "本轮处理" : "Processed"} · {stage.affected}
                    </small>
                  )
                )}
              </div>
            ))}
          </div>
        </details>
      )}
      {detail
        ? closed.map(incident)
        : closed.length > 0 && (
            <details>
              <summary>
                {zh ? "已关闭的告警" : "Closed incidents"} · {closed.length}
              </summary>
              {closed.map(incident)}
            </details>
          )}
    </section>
  );
}
