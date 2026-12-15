import { getWorkspaceActivity } from "@/lib/api";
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
  const response = await getWorkspaceActivity(params);
  return <Activity items={response.data.data} unavailable={response.unavailable} />;
}
