export type Site = {
  id: number;
  primaryDomain: string;
  protocol: string;
  status: string;
  parentSite: string;
  childSites: string[] | null;
  sslDomainMismatch: boolean;
  domains: { domain: string; port: number; ssl: boolean }[];
};
export type Certificate = {
  id: number;
  primaryDomain: string;
  domains: string;
  provider: string;
  status: string;
  expireDate: string | null;
  fingerprint?: string;
  pushNode: boolean | null;
  nodes?: string;
  replicas?: string[];
  masterSslId: number | null;
  pushDir: boolean | null;
  execShell: boolean | null;
  autoRenew: boolean | null;
  websites: { id: number; primaryDomain: string }[];
};
type Inventory = { sites: Site[]; certificates: Certificate[] };
export type Panel = {
  id: string;
  name: string;
  origin: string;
  revision: number;
  checked: string;
  attempted: string;
  failedStep: string;
  snapshot: Inventory & { nodes?: (Inventory & { name: string })[] };
};
