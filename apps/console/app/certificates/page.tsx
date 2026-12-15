import { CertificateWorkflow } from "@/features/certificates/components/certificate-workflow";
import { CertificateList } from "@/features/certificates/components/certificate-list";
import { ApiUnavailableWarning } from "@/components/ui/api-unavailable-warning";
import { getACMEAccounts, getCertificates, getDNSAccounts, getDeploymentTargets } from "@/lib/api";

export default async function CertificatesPage() {
  const [{ certificates, unavailable }, { accounts: acmeAccounts }, { accounts: dnsAccounts }, targets] =
    await Promise.all([getCertificates(), getACMEAccounts(), getDNSAccounts(), getDeploymentTargets()]);

  return (
    <>
      {unavailable || targets.unavailable ? <ApiUnavailableWarning /> : null}
      <CertificateList
        targets={targets.data.data}
        certificates={certificates}
        acmeAccounts={acmeAccounts}
        dnsAccounts={dnsAccounts}
      />
      <CertificateWorkflow
        targets={targets.data.data.filter((site) => site.status === "active")}
        acmeAccounts={acmeAccounts.filter((account) => account.status === "active")}
        dnsAccounts={dnsAccounts.filter(
          (account) => account.status === "active" && account.verifiedCredentialVersionId,
        )}
      />
    </>
  );
}
