import { getCloudCredentials } from "@/lib/api";
import { EdgeWorkspace } from "./edge-workspace";

export default async function EdgePage() {
  const cloud = await getCloudCredentials("mine");
  const accounts = cloud.credentials
    .filter((entry) => entry.provider === "aliyun" && entry.status === "active")
    .map(({ id, name }) => ({ id, name }));
  return <EdgeWorkspace accounts={accounts} unavailable={cloud.unavailable} />;
}
