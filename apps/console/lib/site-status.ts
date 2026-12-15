import type { DeploymentTarget } from "./api";

export function siteProblem(site: DeploymentTarget) {
  return site.syncStatus === "failed" || ["mismatch", "unavailable"].includes(site.verification);
}
export function siteStatus(s: DeploymentTarget, zh: boolean) {
  if (!s.certificateId)
    return s.listenerBound ? (zh ? "监听器已占用" : "Listener in use") : zh ? "未绑定" : "Unlinked";
  if (s.syncStatus === "running" || s.syncStatus === "queued") return zh ? "同步中" : "Syncing";
  if (s.verification === "mismatch") return zh ? "指纹不符" : "Fingerprint mismatch";
  if (s.verification === "unavailable") return zh ? "HTTPS 无法验证" : "HTTPS unavailable";
  if (s.syncStatus === "failed") return zh ? "同步失败" : "Sync failed";
  if (s.syncStatus === "succeeded")
    return s.verification === "verified"
      ? zh
        ? "HTTPS 已验证"
        : "HTTPS verified"
      : zh
        ? "已部署 · 未验证"
        : "Deployed · Unverified";
  return zh ? "待同步" : "Pending";
}
