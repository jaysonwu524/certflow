export type Dashboard = {
  activeCertificates: number;
  expiringSoon: number;
  runningJobs: number;
  failedExecutions: number;
};

export type CurrentUser = {
  id: string;
  email: string;
  role: "admin" | "user";
  status: string;
};

export type AdminDashboard = {
  metrics: {
    activeUsers: number;
    newUsers30d: number;
    certificatesTotal: number;
    certificatesIssued: number;
    certificatesExpiring7d: number;
    certificatesExpiring30d: number;
    jobsQueued: number;
    jobsRunning: number;
    failedExecutions24h: number;
    executionFailureRate30d: number;
    invalidCloudCredentials: number;
    invalidDNSAccounts: number;
    invalidACMEAccounts: number;
    smtpConfigured: boolean;
  };
  executionTrend: Array<{ date: string; succeeded: number; failed: number; active: number }>;
  expiryDistribution: Array<{ bucket: string; count: number }>;
  automationHealth: { healthy: number; paused: number; attention: number };
  riskCertificates: Array<{
    id: string;
    name: string;
    ownerEmail: string;
    status: string;
    notAfter: string | null;
    lastError: string;
  }>;
  failedExecutions: Array<{
    id: string;
    kind: string;
    certificate: string;
    ownerEmail: string;
    startedAt: string | null;
    errorCode: string;
    error: string;
  }>;
  resourceOwners: Array<{
    userId: string;
    email: string;
    certificateCount: number;
    automationCount: number;
    failedExecutions30d: number;
    lastActiveAt: string | null;
  }>;
};

export type AdminObservability = {
  startedAt: string;
  uptimeSeconds: number;
  databaseReady: boolean;
  databaseLatencyMs: number;
  queueDepth: number;
  jobsInFlight: Array<{ kind: string; count: number }>;
  certificatesExpiring7: number;
  certificatesExpiring30: number;
  lastSchedulerRun: { status: string; queued: number; finishedAt: string };
};

export type Certificate = {
  autoRenew: boolean;
  siteCount: number;
  id: string;
  name: string;
  domains: string[];
  status: string;
  keyAlgorithm: string;
  validationMode: string;
  notAfter: string | null;
  fingerprint: string;
  lastIssuedAt: string | null;
  lastError: string;
  lastErrorCode: string;
  createdAt: string;
};

export type CertificateVersion = {
  id: string;
  serialNumber: string;
  fingerprint: string;
  notBefore: string;
  notAfter: string;
  issuedAt: string;
  revokedAt: string | null;
  revocationReason: string;
  isCurrent: boolean;
};

export type CertificateResourceReference = {
  id: string;
  name: string;
  status: string;
};

export type CertificateAutomationReference = {
  nextRunAt: string;
  id: string;
  name: string;
  actionType: "renew_certificate" | "upload_ssl" | "deploy_alb";
  enabled: boolean;
  lastStatus: string;
};

export type CertificateDeploymentReference = {
  errorCode: string;
  hostname: string;
  status: string;
  fingerprint: string;
  verification: string;
  verifiedAt: string | null;
  id: string;
  targetId: string;
  targetName: string;
  enabled: boolean;
  autoDeploy: boolean;
  lastDeployedAt: string | null;
  lastError: string;
  lastErrorCode: string;
};

export type CertificateRelations = {
  acmeAccount: CertificateResourceReference | null;
  dnsAccount: CertificateResourceReference | null;
  automations: CertificateAutomationReference[];
  deployments: CertificateDeploymentReference[];
};

export type Execution = {
  id: string;
  kind: string;
  status: string;
  trigger: string;
  certificate: string;
  target: string;
  startedAt: string | null;
  finishedAt: string | null;
  errorCode: string;
  error: string;
};

export type CloudCredential = {
  id: string;
  name: string;
  description: string;
  provider: string;
  accessKeyId: string;
  credentialHint: string;
  status: string;
  lastVerifiedAt: string | null;
  lastError: string;
  lastErrorCode: string;
  createdAt: string;
};

export type ACMEAccount = {
  id: string;
  name: string;
  directoryUrl: string;
  accountUrl: string;
  email: string;
  privateKeyAlgorithm: string;
  status: string;
  lastVerifiedAt: string | null;
  lastError: string;
  lastErrorCode: string;
  certificateCount: number;
  automationCount: number;
  createdAt: string;
};

export type DNSAccount = {
  id: string;
  name: string;
  description: string;
  provider: string;
  cloudCredentialId: string;
  allowedZones: string[];
  status: string;
  lastVerifiedAt: string | null;
  lastError: string;
  lastErrorCode: string;
  verifiedCredentialVersionId: string;
  createdAt: string;
};

export type DeploymentTarget = {
  certificateId: string;
  certificateName: string;
  autoDeploy: boolean;
  syncStatus: string;
  verification: string;
  notAfter: string | null;
  installedUntil: string | null;
  deployedAt: string | null;
  checkedAt: string | null;
  errorCode: string;

  listenerBound: boolean;
  hostname: string;
  id: string;
  name: string;
  cloudCredentialId: string;
  regionId: string;
  loadBalancerId: string;
  listenerId: string;
  listenerProtocol: string;
  status: string;
  createdAt: string;
};

export type CertificateDeployment = {
  id: string;
  certificateId: string;
  targetId: string;
  targetName: string;
  autoDeploy: boolean;
  enabled: boolean;
  lastDeployedAt: string | null;
  lastError: string;
  lastErrorCode: string;
};

export type AutomationTask = {
  id: string;
  name: string;
  certificateId: string;
  certificateName: string;
  actionType: "renew_certificate" | "upload_ssl" | "deploy_alb";
  intervalMinutes: number;
  enabled: boolean;
  nextRunAt: string | null;
  lastRunAt: string | null;
  lastStatus: string;
  lastError: string;
  lastErrorCode: string;
  targetCount: number;
  cloudCredentialId: string;
  targetIds: string[];
  createdAt: string;
};

export type AutomationRun = {
  id: string;
  automationTaskId: string;
  certificateId: string;
  certificateVersionId: string;
  triggerType: "manual" | "scheduler" | "certificate_issued";
  status: string;
  totalJobs: number;
  succeededJobs: number;
  failedJobs: number;
  startedAt: string | null;
  finishedAt: string | null;
  lastError: string;
  lastErrorCode: string;
  createdAt: string;
};

export type ALBRegion = { id: string; name: string };
export type ALBLoadBalancer = { id: string; name: string; status: string; dnsName: string };
export type ALBListener = { id: string; port: number; protocol: string; description: string; status: string };

const apiBaseUrl = process.env.CERTFLOW_API_URL ?? "http://localhost:8080";

async function apiGet<T>(path: string, fallback: T): Promise<{ data: T; unavailable: boolean }> {
  try {
    const cookie = (await cookies()).toString();
    const locale = (await cookies()).get("certflow_locale")?.value === "en" ? "en" : "zh-CN";
    const response = await fetch(`${apiBaseUrl}/api/v1${path}`, {
      cache: "no-store",
      headers: { ...(cookie ? { cookie } : {}), "X-CertFlow-Locale": locale },
    });
    if (!response.ok) {
      return { data: fallback, unavailable: true };
    }
    return { data: (await response.json()) as T, unavailable: false };
  } catch {
    return { data: fallback, unavailable: true };
  }
}

export function getDashboard() {
  return apiGet<Dashboard>("/dashboard", {
    activeCertificates: 0,
    expiringSoon: 0,
    runningJobs: 0,
    failedExecutions: 0,
  });
}

export function getCurrentUser() {
  return apiGet<CurrentUser | null>("/auth/me", null);
}

export function getAdminDashboard() {
  return apiGet<AdminDashboard>("/admin/dashboard", {
    metrics: {
      activeUsers: 0,
      newUsers30d: 0,
      certificatesTotal: 0,
      certificatesIssued: 0,
      certificatesExpiring7d: 0,
      certificatesExpiring30d: 0,
      jobsQueued: 0,
      jobsRunning: 0,
      failedExecutions24h: 0,
      executionFailureRate30d: 0,
      invalidCloudCredentials: 0,
      invalidDNSAccounts: 0,
      invalidACMEAccounts: 0,
      smtpConfigured: false,
    },
    executionTrend: [],
    expiryDistribution: [],
    automationHealth: { healthy: 0, paused: 0, attention: 0 },
    riskCertificates: [],
    failedExecutions: [],
    resourceOwners: [],
  });
}

export function getAdminObservability() {
  return apiGet<AdminObservability>("/admin/observability", {
    startedAt: "",
    uptimeSeconds: 0,
    databaseReady: false,
    databaseLatencyMs: 0,
    queueDepth: 0,
    jobsInFlight: [],
    certificatesExpiring7: 0,
    certificatesExpiring30: 0,
    lastSchedulerRun: { status: "unknown", queued: 0, finishedAt: "" },
  });
}

export async function getCertificates(scope?: "mine") {
  const response = await apiGet<{ data: Certificate[] }>(
    `/certificates${scope === "mine" ? "?scope=mine" : ""}`,
    { data: [] },
  );
  return { certificates: response.data.data, unavailable: response.unavailable };
}

export async function getExecutions(scope?: "mine") {
  const response = await apiGet<{ data: Execution[] }>(
    `/executions${scope === "mine" ? "?scope=mine" : ""}`,
    { data: [] },
  );
  return { executions: response.data.data, unavailable: response.unavailable };
}

export async function getCloudCredentials(scope?: "mine") {
  const response = await apiGet<{ data: CloudCredential[] }>(scope ? "/cloud-credentials?scope=mine" : "/cloud-credentials", { data: [] });
  return { credentials: response.data.data, unavailable: response.unavailable };
}

export async function getACMEAccounts(scope?: "mine") {
  const response = await apiGet<{ data: ACMEAccount[] }>(scope ? "/acme-accounts?scope=mine" : "/acme-accounts", { data: [] });
  return { accounts: response.data.data, unavailable: response.unavailable };
}

export async function getDNSAccounts(scope?: "mine") {
  const response = await apiGet<{ data: DNSAccount[] }>(scope ? "/dns-accounts?scope=mine" : "/dns-accounts", { data: [] });
  return { accounts: response.data.data, unavailable: response.unavailable };
}

export function getDeploymentTargets(scope?: "mine") {
  return apiGet<{ data: DeploymentTarget[] }>(
    scope ? "/deployment-targets?scope=mine" : "/deployment-targets",
    { data: [] },
  );
}

export function getCertificateDeployments() {
  return apiGet<{ data: CertificateDeployment[] }>("/certificate-deployments", { data: [] });
}

export function getAutomations(scope?: "mine") {
  return apiGet<{ data: AutomationTask[] }>(`/automations${scope === "mine" ? "?scope=mine" : ""}`, {
    data: [],
  });
}
import { cookies } from "next/headers";

export type WorkspaceSite = Pick<
  DeploymentTarget,
  | "id"
  | "name"
  | "hostname"
  | "autoDeploy"
  | "syncStatus"
  | "verification"
  | "deployedAt"
  | "installedUntil"
  | "checkedAt"
  | "errorCode"
> & {
  paused: boolean;
  check: SiteCheck | null;
  direct: boolean;
  advanced: boolean;
  listener: string;
  region: string;
  lastError: string;
};
export type WorkspaceCertificate = Pick<
  Certificate,
  "id" | "name" | "domains" | "status" | "keyAlgorithm" | "validationMode" | "notAfter" | "lastError"
> & {
  errorCode: string;
  notBefore: string | null;
  renewBeforeDays: number;
  nextCheck: string | null;
  waitingDNS: boolean;
  attention: boolean;
  expiring: boolean;
  canManage: boolean;
  incidentId: string;
  advancedRenewal: boolean;
  sites: WorkspaceSite[];
};
export type WorkspaceSnapshot = {
  asOf: string;
  page: number;
  pageSize: number;
  counts: { all: number; attention: number; expiring: number };
  data: WorkspaceCertificate[];
};
export function getWorkspace(params: URLSearchParams) {
  return apiGet<WorkspaceSnapshot | null>("/workspace?" + params, null);
}

export type WorkspaceActivity = {
  id: string;
  certificateId: string;
  certificate: string;
  targetId: string;
  site: string;
  kind: string;
  status: string;
  attempt: number;
  nextRun: string;
  updatedAt: string;
  errorCode: string;
  message: string;
};

export function getWorkspaceActivity(params: URLSearchParams) {
  return apiGet<{ data: WorkspaceActivity[] }>("/workspace/activity?" + params, { data: [] });
}

export type Monitoring = {
  heartbeat: string | null;
  worker: string | null;
  leased: number;
  oldestDueSeconds: number;
  stages: null | {
    stage: string;
    startedAt: string | null;
    finishedAt: string | null;
    succeededAt: string | null;
    failures: number;
    affected: number;
    errorCode: string;
  }[];
  incidents: {
    id: string;
    kind: string;
    component: string;
    name: string;
    severity: string;
    certificateId: string;
    openedAt: string;
    closedAt: string | null;
    resolution: string;
  }[];
};

export function getMonitoring(params: URLSearchParams) {
  return apiGet<Monitoring | null>("/workspace/monitor?" + params, null);
}

export type CheckLayer = {
  status: string;
  total: number;
  matched: number;
  addresses: null | {address:string;status:string;fingerprint?:string;until?:string}[];
};
export type SiteCheck = {
  mode: string;
  pending: boolean;
  expired: boolean;
  checked: string|null;
  next: string|null;
  report: null | {binding:string; origin:CheckLayer; public:CheckLayer};
};

export type DiscoveredListener = {
  id: string;
  balancer: string;
  name: string;
  port: number;
  protocol: string;
  status: string;
  missing?: number;
  occupied?: boolean;
};
export type TakeoverPlan = {
  results?: Record<string, { observed: string; blocked: boolean; switched: boolean }>;
  id: string;
  digest: string;
  state: string;
  expires: string;
  next: string | null;
  cert: string;
  spec: {
    region: string;
    credential: string;
    account: string;
    mode: string;
    host: string;
    start: string | null;
    reuse: string;
    repair: boolean;
    input: { domains: string[]; name: string };
    sites: (DiscoveredListener & {
      domains: string[] | null;
      fingerprint: string;
      until: string | null;
      default: string;
    })[];
  };
};
export type LegacyBinding = {
  cert: string;
  name: string;
  listener: string;
  site: string;
  task: string;
  enabled: boolean;
  minutes: number;
  conflict: boolean;
};
export function getTakeovers() {
  return apiGet<{ data: TakeoverPlan[]; legacy: LegacyBinding[] }>("/takeovers", { data: [], legacy: [] });
}
