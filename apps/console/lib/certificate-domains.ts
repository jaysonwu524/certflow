import type { useLocale } from "@/components/providers/locale-provider";

export function validateDomains(domains: string[], t: ReturnType<typeof useLocale>["t"]) {
  const unique = new Set<string>();
  const wildcards = new Map<string, string>();
  for (const domain of domains) {
    if (unique.has(domain)) return t("certificate.domainDuplicate", { domain });
    unique.add(domain);
    if (domain.length > 253 || !/^(\*\.)?([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i.test(domain))
      return t("certificate.domainInvalid", { domain });
    if (domain.startsWith("*.")) wildcards.set(domain.slice(2), domain);
  }
  for (const domain of domains) {
    if (domain.startsWith("*.")) continue;
    const [, ...parentLabels] = domain.split(".");
    const wildcard = wildcards.get(parentLabels.join("."));
    if (wildcard) return t("certificate.domainCovered", { domain, wildcard });
  }
  return "";
}

export function coversHost(domains: string[], hostname: string) {
  const host = hostname.toLowerCase().replace(/\.$/, "");
  return domains.some(
    (domain) =>
      domain.toLowerCase().replace(/\.$/, "") === host ||
      domain.toLowerCase().replace(/\.$/, "") === "*." + host.split(".").slice(1).join("."),
  );
}
