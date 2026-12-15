import { getMonitoring, getWorkspaceActivity } from "@/lib/api";
import { Activity } from "./activity";

export default async function ActivityPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const input = await searchParams;
  const params = new URLSearchParams();
  for (const key of ["certificateId", "targetId", "jobId", "scope"]) {
    const value = input[key];
    if (typeof value === "string" && value) params.set(key, value);
  }
  const query = new URLSearchParams(params);
  if (typeof input.incidentId === "string") query.set("incidentId", input.incidentId);
  const [response, monitor] = await Promise.all([getWorkspaceActivity(params), getMonitoring(query)]);
  return <Activity monitor={monitor.data} items={response.data.data} unavailable={response.unavailable} />;
}
