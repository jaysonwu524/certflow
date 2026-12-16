"use client";

import { Button, Card, Alert } from "@heroui/react";
import Link from "@/components/ui/app-link";
import { useRouter, useSearchParams } from "next/navigation";
import { useTransition } from "react";
import { RotateCw } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { MonitorPanel } from "./monitor-panel";
import type { WorkspaceActivity, Monitoring } from "@/lib/api";
import { formatDateTime } from "@/lib/presentation";
import { translateErrorCode } from "@/lib/error-message";
import w from "../workspace.module.css";
import s from "../controls.module.css";

export function Activity({
  monitor,
  items,
  unavailable,
}: {
  monitor: Monitoring | null;
  items: WorkspaceActivity[];
  unavailable: boolean;
}) {
  const router = useRouter();
  const params = useSearchParams();
  const [pending, start] = useTransition();
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const states: Record<string, string> = zh
    ? {
        queued: "排队中",
        running: "运行中",
        waiting_user: "等待用户",
        failed: "失败",
        retry: "等待重试",
        recovered: "已恢复",
        succeeded: "成功",
        cancelled: "已取消",
      }
    : {
        queued: "Queued",
        running: "Running",
        waiting_user: "Waiting for you",
        failed: "Failed",
        retry: "Retry scheduled",
        recovered: "Recovered",
        succeeded: "Succeeded",
        cancelled: "Cancelled",
      };
  const kinds: Record<string, string> = zh
    ? { issue: "证书签发", renew: "证书续期", deploy: "网站部署", upload: "证书上传" }
    : { issue: "Issuance", renew: "Renewal", deploy: "Deployment", upload: "Upload" };
  const mine = params.get("scope") === "mine";
  const filtered =
    params.has("incidentId") || params.has("jobId") || params.has("targetId") || params.has("certificateId");
  const root = "/workspace/activity";
  return (
    <div className={w.workspace}>
      <div className={w.heading}>
        <h1>{zh ? "活动记录" : "Activity"}</h1>
        <div className={w.actions}>
          {filtered && (
            <Link href={root + (mine ? "?scope=mine" : "")}>{zh ? "清除筛选" : "Clear filters"}</Link>
          )}
          <Link href="/executions">{zh ? "执行详情" : "Execution log"}</Link>
          <Button variant="ghost" isDisabled={pending} onPress={() => start(() => router.refresh())}>
            <RotateCw size={16} />
            {zh ? "刷新" : "Refresh"}
          </Button>
        </div>
      </div>
      {!params.has("jobId") && !params.has("targetId") && <MonitorPanel data={monitor} />}
      {!params.has("incidentId") && (
        <Card className={s.panel}>
          <h2>
            {filtered
              ? [items[0]?.certificate, params.has("targetId") && items[0]?.site]
                  .filter(Boolean)
                  .join(" / ") || (zh ? "筛选结果" : "Filtered results")
              : mine
                ? zh
                  ? "我的任务"
                  : "My jobs"
                : zh
                  ? "全部任务"
                  : "All jobs"}
          </h2>
          {unavailable ? (
            <Alert status="danger" role="alert">
              <Alert.Content>
                {zh ? "暂时无法读取活动，请刷新重试。" : "Activity unavailable. Refresh to retry."}
              </Alert.Content>
            </Alert>
          ) : !items.length ? (
            <p>{zh ? "暂无匹配的活动" : "No matching activity"}</p>
          ) : (
            <>
              <small>{zh ? "按更新时间显示最近 100 个任务" : "Latest 100 jobs by update time"}</small>
              {items.map((item) => {
                const cert = root + "?certificateId=" + item.certificateId + (mine ? "&scope=mine" : "");
                const target = item.targetId ? "&site=" + item.targetId : "";
                return (
                  <article className={s.event} key={item.id}>
                    <time dateTime={item.updatedAt}>{formatDateTime(item.updatedAt, locale)}</time>
                    <div>
                      <b>{kinds[item.kind] || item.kind}</b>
                      <div className={s.tools}>
                        <Link href={cert}>{item.certificate}</Link>
                        {item.targetId && (
                          <Link href={cert + "&targetId=" + item.targetId}>{item.site || item.targetId}</Link>
                        )}
                      </div>
                      {item.status === "retry" && (
                        <p>
                          {zh ? "下次重试" : "Next retry"} · {formatDateTime(item.nextRun, locale)}
                        </p>
                      )}
                      {item.message && (
                        <p className={w.warn}>{translateErrorCode(item.errorCode, item.message, t)}</p>
                      )}
                      <small>
                        <Link href={root + "?jobId=" + item.id + (mine ? "&scope=mine" : "")}>
                          #{item.id.slice(0, 8)}
                        </Link>{" "}
                        · {zh ? `已尝试 ${item.attempt} 次` : `${item.attempt} attempts`}
                      </small>
                    </div>
                    <b
                      className={
                        ["succeeded", "recovered"].includes(item.status)
                          ? w.ok
                          : ["failed", "waiting_user", "retry"].includes(item.status)
                            ? w.warn
                            : ""
                      }
                    >
                      {states[item.status] || item.status}
                    </b>
                    <Link
                      href={
                        "/workspace?selected=" + item.certificateId + target + (mine ? "&scope=mine" : "")
                      }
                    >
                      {item.targetId ? (zh ? "查看网站" : "View site") : zh ? "查看证书" : "View certificate"}{" "}
                      →
                    </Link>
                  </article>
                );
              })}
            </>
          )}
        </Card>
      )}
    </div>
  );
}
