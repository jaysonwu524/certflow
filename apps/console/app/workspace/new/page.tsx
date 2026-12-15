import { getACMEAccounts, getDNSAccounts, getDeploymentTargets, getCloudCredentials } from "@/lib/api";
import { Application } from "./application";

export default async function NewCertificatePage() {
  const [acme, dns, sites, cloud] = await Promise.all([
    getACMEAccounts("mine"),
    getDNSAccounts("mine"),
    getDeploymentTargets("mine"),
    getCloudCredentials("mine"),
  ]);
  const active = new Map(cloud.credentials.filter((c) => c.status === "active").map((c) => [c.id, c.name]));
  return (
    <Application
      unavailable={[acme, dns, sites, cloud].some((result) => result.unavailable)}
      issuers={acme.accounts.filter((a) => a.status === "active").map(({ id, name }) => ({ id, name }))}
      accounts={dns.accounts
        .filter(
          (a) => a.status === "active" && a.verifiedCredentialVersionId && active.has(a.cloudCredentialId),
        )
        .map(({ id, name, allowedZones }) => ({ id, name, allowedZones }))}
      sites={sites.data.data.map((site) => ({ ...site, cloud: active.get(site.cloudCredentialId) }))}
    />
  );
}
