import { getCloudCredentials, getDNSAccounts, getACMEAccounts, getDeploymentTargets } from "@/lib/api";
import { ApiUnavailableWarning } from "@/components/ui/api-unavailable-warning";
import { SetupGuide } from "./setup-guide";

export default async function SetupPage() {
  const [cloud, dns, acme, sites] = await Promise.all([
    getCloudCredentials("mine"),
    getDNSAccounts("mine"),
    getACMEAccounts("mine"),
    getDeploymentTargets("mine"),
  ]);
  if (cloud.unavailable || dns.unavailable || acme.unavailable || sites.unavailable)
    return <ApiUnavailableWarning />;
  return (
    <SetupGuide
      credentials={cloud.credentials}
      dns={dns.accounts}
      acme={acme.accounts}
      sites={sites.data.data}
    />
  );
}
