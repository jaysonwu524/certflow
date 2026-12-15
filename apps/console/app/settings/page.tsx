import { getCurrentUser } from "@/lib/api";
import { SettingsLinks } from "./settings-links";
export default async function SettingsPage() {
  const { data } = await getCurrentUser();
  return <SettingsLinks admin={data?.role === "admin"} />;
}
