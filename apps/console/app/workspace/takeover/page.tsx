import { getACMEAccounts, getCloudCredentials, getDNSAccounts, getTakeovers } from "@/lib/api";
import { Takeover } from "./takeover";

export default async function TakeoverPage() {
  const [cloud, issuers, dns, plans] = await Promise.all([
    getCloudCredentials("mine"),
    getACMEAccounts("mine"),
    getDNSAccounts("mine"),
    getTakeovers(),
  ]);
  const active = cloud.credentials.filter((item) => item.status === "active");
  return (
    <Takeover
      accounts={active.filter((item) => item.provider === "aliyun").map(({ id, name }) => ({ id, name }))}
      issuers={issuers.accounts
        .filter((item) => item.status === "active")
        .map(({ id, name }) => ({ id, name }))}
      dns={dns.accounts
        .filter(
          (item) =>
            item.status === "active" &&
            item.verifiedCredentialVersionId &&
            active.some((a) => a.id === item.cloudCredentialId),
        )
        .map(({ id, name }) => ({ id, name }))}
      unavailable={[cloud, issuers, dns, plans].some((item) => item.unavailable)}
      plans={plans.data.data}
      legacy={plans.data.legacy}
    />
  );
}
