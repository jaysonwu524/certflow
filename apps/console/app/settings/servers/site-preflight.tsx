"use client";

import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Alert, Button, Spinner } from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";
import { ResourceModal } from "@/components/ui/resource-modal";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";
import type { Certificate, Panel, Site } from "@/lib/panel";
import { formatDateTime } from "@/lib/presentation";

type Result = {
  siteId: number;
  revision: number;
  panelVersion: string;
  supportedVersion: string;
  checked: string;
  issue: "" | "site" | "source" | "external" | "unknown" | "version" | "https";
};

function finding(result: Result, zh: boolean) {
  const version = result.supportedVersion;
  switch (result.issue) {
    case "":
      return zh
        ? "版本和网站 HTTPS 配置符合试点要求。"
        : "Version and site HTTPS settings match the pilot requirements.";
    case "site":
      return zh
        ? "请选择运行中的独立 HTTPS 网站，使用具体域名和标准端口。"
        : "Choose a running, standalone HTTPS site with concrete names and standard ports.";
    case "source":
      return zh
        ? "原证书或续签信息不完整。请核对面板上的证书绑定和状态。"
        : "Check the original certificate binding, status and renewal settings in 1Panel.";
    case "external":
      return zh
        ? "证书涉及节点同步、目录分发或脚本，仅支持观察。"
        : "Node sync, directory distribution or scripts limit this site to observation.";
    case "version":
      return zh ? `当前试点仅支持 1Panel v${version}。` : `The pilot only supports 1Panel v${version}.`;
    case "https":
      return zh
        ? "无法核对 HTTPS 配置。请检查读取权限、证书绑定、443 端口、跳转及 TLS 设置，并确认已关闭 HTTP/3。"
        : "Check HTTPS read access, the binding, port 443, redirects and TLS settings. HTTP/3 must be off.";
    default:
      return zh
        ? "未能确认面板版本。请核对基础设置的读取权限。"
        : "Version unavailable. Check read access to base settings.";
  }
}

export function SitePreflight({
  panel,
  site,
  cert,
  disabled,
}: {
  panel: Panel;
  site: Site;
  cert?: Certificate;
  disabled: boolean;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [open, setOpen] = useState(false);
  const { mutate, isPending, data, error } = useMutation({
    retry: false,
    gcTime: 0,
    networkMode: "always",
    mutationFn: async () => {
      const result = await apiRequest<Result>("/api/panels/" + panel.id, {
        method: "POST",
        body: { action: "preflight", revision: panel.revision, siteId: site.id },
      });
      if (result.revision !== panel.revision || result.siteId !== site.id) throw new Error();
      return result;
    },
  });
  const title = zh ? "只读兼容性检查" : "Read-only compatibility check";
  const shared = cert?.websites.filter((ref) => ref.id !== site.id) ?? [];
  return (
    <>
      <Button
        size="sm"
        variant="secondary"
        isDisabled={disabled || isPending}
        aria-label={(zh ? "只读检查" : "Check compatibility") + " · " + site.primaryDomain}
        onPress={() => {
          setOpen(true);
          mutate();
        }}
      >
        {isPending && <Spinner size="sm" />}
        {zh ? "只读检查" : "Check compatibility"}
      </Button>
      {open && (
        <ResourceModal
          isOpen
          title={title}
          onOpenChange={setOpen}
          footer={
            <>
              {!(error instanceof ApiError && error.status === 409) && (
                <Button variant="secondary" isDisabled={disabled || isPending} onPress={() => mutate()}>
                  {zh ? "重新检查" : "Check again"}
                </Button>
              )}
              <Button onPress={() => setOpen(false)}>{zh ? "关闭" : "Close"}</Button>
            </>
          }
        >
          <div className="flow-stack [overflow-wrap:anywhere]" aria-live="polite">
            <strong>{site.primaryDomain}</strong>
            {isPending && (
              <div className="flex items-center gap-2" role="status">
                <Spinner size="sm" />
                {zh
                  ? "正在核对节点清单、面板版本和网站配置…"
                  : "Checking inventory, panel version and site settings…"}
              </div>
            )}
            {error && (
              <Alert status="danger" role="alert">
                <Alert.Indicator />
                <Alert.Content>
                  {error instanceof ApiError
                    ? error.message
                    : zh
                      ? "检查失败，请重试。"
                      : "Check failed. Please retry."}
                </Alert.Content>
              </Alert>
            )}
            {data && (
              <>
                <small>
                  1Panel{" "}
                  {data.panelVersion === "unknown"
                    ? zh
                      ? "版本未知"
                      : "version unknown"
                    : "v" + data.panelVersion}{" "}
                  · {formatDateTime(data.checked, locale)}
                </small>
                <Alert status={data.issue === "" ? "success" : "warning"}>
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Title>
                      {data.issue === ""
                        ? zh
                          ? "配置兼容"
                          : "Compatible settings"
                        : zh
                          ? "需要核对"
                          : "Review required"}
                    </Alert.Title>
                    <Alert.Description>{finding(data, zh)}</Alert.Description>
                  </Alert.Content>
                </Alert>
                {shared.length > 0 && (
                  <Alert status="warning">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Title>{zh ? "共用证书" : "Shared certificate"}</Alert.Title>
                      <Alert.Description>
                        {zh
                          ? "请为以下网站保留原绑定和续签策略。"
                          : "Keep the original binding and renewal policy for these sites."}
                      </Alert.Description>
                      <p>{shared.map((ref) => ref.primaryDomain).join(" · ")}</p>
                    </Alert.Content>
                  </Alert>
                )}
                {cert && (
                  <small>
                    {zh ? "面板自动续签" : "Panel auto-renewal"} ·{" "}
                    {cert.autoRenew == null
                      ? zh
                        ? "未知"
                        : "Unknown"
                      : cert.autoRenew
                        ? zh
                          ? "已开启"
                          : "On"
                        : zh
                          ? "已关闭"
                          : "Off"}
                  </small>
                )}
                {site.sslDomainMismatch && (
                  <Alert status="warning">
                    <Alert.Indicator />
                    <Alert.Content>
                      {zh ? "面板提示证书与域名不匹配。" : "The panel reports a hostname mismatch."}
                    </Alert.Content>
                  </Alert>
                )}
              </>
            )}
            <small>
              {zh
                ? "本次仅核对配置，不会开启写入、切换证书或重载 OpenResty。源站和公网证书仍需另行验证。"
                : "This check does not enable writes, switch certificates or reload OpenResty. Verify origin and public TLS separately."}
            </small>
          </div>
        </ResourceModal>
      )}
    </>
  );
}
