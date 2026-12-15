import { getWorkspace, getCurrentUser } from "@/lib/api";
import { Workspace } from "./workspace";

export default async function WorkspacePage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const input = await searchParams;
  const params = new URLSearchParams();
  for (const key of ["q", "filter", "selected", "page", "scope"]) {
    const value = input[key];
    if (typeof value === "string" && value) params.set(key, value);
  }
  const [snapshot, user] = await Promise.all([getWorkspace(params), getCurrentUser()]);
  return <Workspace snapshot={snapshot.data} admin={user.data?.role === "admin"} />;
}
