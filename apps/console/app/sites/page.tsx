import { getDeploymentTargets, getCloudCredentials } from "@/lib/api";
import { ApiUnavailableWarning } from "@/components/ui/api-unavailable-warning";
import { SiteManager } from "./site-manager";
export default async function SitesPage() {
  const [targets, credentials] = await Promise.all([getDeploymentTargets(), getCloudCredentials()]);
  return (
    <>
      {targets.unavailable || credentials.unavailable ? <ApiUnavailableWarning /> : null}
      <SiteManager
        sites={targets.data.data}
        credentials={credentials.credentials.filter((c) => c.provider === "aliyun" && c.status === "active")}
      />
    </>
  );
}
