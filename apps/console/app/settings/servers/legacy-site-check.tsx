"use client";

import { useState } from "react";
import { Alert, Button, Chip, Label, Link, TextArea, TextField } from "@heroui/react";
import { z } from "zod";
import { useLocale } from "@/components/providers/locale-provider";
import { ResourceModal } from "@/components/ui/resource-modal";
import { formatDate } from "@/lib/presentation";

const digest = z
  .string()
  .regex(/^[0-9a-f]{64}$/)
  .nullable();
const reportSchema = z.strictObject({
  format: z.literal("certflow.1panel-v1.site/1"),
  hostname: z
    .string()
    .max(253)
    .regex(/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/),
  checked: z.iso.datetime(),
  siteId: z.int().positive(),
  certificateId: z.int().positive(),
  boundSites: z.int().positive(),
  autoRenew: z.boolean().nullable(),
  expires: z.iso.datetime().nullable(),
  panelSha256: digest,
  localSha256: digest,
});

type Report = z.infer<typeof reportSchema>;

export function LegacySiteCheck() {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [open, setOpen] = useState(false);
  const [report, setReport] = useState<Report>();
  const [invalid, setInvalid] = useState(false);
  function changeOpen(value: boolean) {
    setOpen(value);
    setReport(undefined);
    setInvalid(false);
  }
  function read(input: string) {
    setReport(undefined);
    setInvalid(false);
    if (!input.trim()) return;
    try {
      setReport(reportSchema.parse(JSON.parse(input)));
    } catch {
      setInvalid(true);
    }
  }
  const verified = report?.panelSha256 && report.localSha256;
  const match = report?.panelSha256 === report?.localSha256;
  const unknown = zh ? "未知" : "Unknown";
  const captured = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" });
  return (
    <>
      <Button variant="secondary" onPress={() => changeOpen(true)}>
        {zh ? "核对 1Panel v1 证书" : "Check a 1Panel v1 certificate"}
      </Button>
      {open && (
        <ResourceModal
          isOpen
          title={zh ? "1Panel v1 证书核对" : "1Panel v1 certificate check"}
          onOpenChange={changeOpen}
        >
          <div className="flow-stack min-w-0 [overflow-wrap:anywhere]">
            <Link href="/onepanel_v1_check.py" download="onepanel_v1_check.py">
              {zh ? "下载只读检查脚本" : "Download read-only check script"}
            </Link>
            <p className="text-sm">
              {zh
                ? "将脚本放到面板服务器，替换示例域名后运行。结果仅在此浏览器中查看，关闭后清除。"
                : "Copy the script to the panel server and run it with your hostname. Results stay in this browser and clear when closed."}
            </p>
            <code className="text-sm">python3 onepanel_v1_check.py example.org --check-local</code>
            <TextField className="field" isInvalid={invalid} onChange={read} maxLength={4096}>
              <Label>{zh ? "粘贴检查结果（JSON）" : "Paste check result (JSON)"}</Label>
              <TextArea
                rows={3}
                autoComplete="off"
                spellCheck={false}
                placeholder={
                  zh ? "只粘贴脚本输出，勿粘贴密钥" : "Only paste the script output. Never paste keys."
                }
              />
            </TextField>
            {invalid && (
              <Alert status="danger" role="alert">
                <Alert.Content>
                  {zh
                    ? "无法读取，请粘贴脚本输出的完整 JSON。"
                    : "Paste the complete JSON from the export script."}
                </Alert.Content>
              </Alert>
            )}
            {report && (
              <section className="flow-stack" aria-live="polite">
                <div className="flow-heading">
                  <strong>{report.hostname}</strong>
                  <Chip color={!verified ? "warning" : match ? "success" : "danger"}>
                    {!verified
                      ? zh
                        ? "未核验"
                        : "Unverified"
                      : match
                        ? zh
                          ? "指纹一致"
                          : "Match"
                        : zh
                          ? "指纹不一致"
                          : "Mismatch"}
                  </Chip>
                </div>
                <small>
                  {zh ? "采集时间" : "Captured"} · {captured.format(new Date(report.checked))}
                </small>
                <small>
                  {zh ? "网站" : "Site"} #{report.siteId} · {zh ? "证书" : "Certificate"} #
                  {report.certificateId} · {zh ? "绑定网站" : "Linked sites"} {report.boundSites}
                </small>
                <small>
                  {zh ? "面板自动续签" : "Panel auto-renewal"} ·{" "}
                  {report.autoRenew === null
                    ? unknown
                    : report.autoRenew
                      ? zh
                        ? "已开启"
                        : "On"
                      : zh
                        ? "已关闭"
                        : "Off"}
                </small>
                <small>
                  {zh ? "面板证书到期" : "Panel certificate expires"} ·{" "}
                  {report.expires ? formatDate(report.expires, locale) : unknown}
                </small>
                {report.expires && Date.parse(report.expires) <= Date.parse(report.checked) && (
                  <Chip color="danger">{zh ? "采集时已过期" : "Expired at capture"}</Chip>
                )}
                <small>
                  {zh ? "面板" : "Panel"} SHA-256
                  <br />
                  <code>{report.panelSha256 ?? unknown}</code>
                </small>
                <small>
                  {zh ? "本机" : "Local"} HTTPS SHA-256
                  <br />
                  <code>{report.localSha256 ?? unknown}</code>
                </small>
                <small>
                  {zh
                    ? "仅比较采集时的面板和本机 443 端口。公网入口和下次续签结果需另行核对。"
                    : "Compares the panel and local port 443 at capture time. Check the public endpoint and next renewal separately."}
                </small>
              </section>
            )}
          </div>
        </ResourceModal>
      )}
    </>
  );
}
