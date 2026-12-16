"use client";

import { Expandable } from "@/components/ui/expandable";
import Link from "@/components/ui/app-link";
import { useEffect, useMemo, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Button, Input, ListBox, Select, Table, TextArea, Alert, Form, Label, Card, EmptyState, Spinner } from "@heroui/react";
import {
  CheckCircle2,
  CircleAlert,
  Copy,
  ExternalLink,
  FileKey2,
  History,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import { ResourceEmptyState } from "@/components/ui/resource-empty-state";
import { ResourcePagination } from "@/components/ui/resource-pagination";
import { StatusTag } from "@/components/ui/status-tag";
import { TableActions } from "@/components/ui/table-actions";
import { apiRequest } from "@/lib/api-client";
import { Lifecycle } from "./lifecycle";
import { ApiError } from "@/lib/api-error";
import type {
  ACMEAccount,
  Certificate,
  CertificateRelations,
  CertificateVersion,
  DNSAccount,
  DeploymentTarget,
} from "@/lib/api";
import { formatDate } from "@/lib/presentation";
import { useLocale } from "@/components/providers/locale-provider";
import { translateErrorCode } from "@/lib/error-message";

type CertificateDetail = Certificate & {
  acmeAccountId: string;
  defaultDnsAccountId: string;
  renewBeforeDays: number;
};
type Challenge = { domain: string; fqdn: string; value: string };
type ManualChallenge = { certificateId: string; status: string; challenges: Challenge[] };
type ManualDNSCheck = { fqdn: string; expected: string; observed: string[]; matched: boolean; error: string };

export function CertificateList({
  targets,
  certificates,
  acmeAccounts,
  dnsAccounts,
}: {
  targets: DeploymentTarget[];
  certificates: Certificate[];
  acmeAccounts: ACMEAccount[];
  dnsAccounts: DNSAccount[];
}) {
  const router = useRouter();
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const selectedId = searchParams.get("selected");
  const selected = certificates.find((certificate) => certificate.id === selectedId);
  const mode = searchParams.get("mode") ?? "view";
  const [detail, setDetail] = useState<{ id: string; value: CertificateDetail } | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Certificate | null>(null);
  const [issueTarget, setIssueTarget] = useState<Certificate | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [expiryFilter, setExpiryFilter] = useState("all");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);

  const visibleCertificates = useMemo(() => {
    const normalized = query.trim().toLowerCase();
    return certificates.filter((certificate) => {
      const matchesQuery =
        !normalized ||
        [
          certificate.name,
          ...certificate.domains,
          certificate.keyAlgorithm,
          certificate.validationMode,
          certificate.status,
          certificate.fingerprint,
        ]
          .join(" ")
          .toLowerCase()
          .includes(normalized);
      return (
        matchesQuery &&
        (statusFilter === "all" || certificate.status === statusFilter) &&
        matchesExpiry(certificate, expiryFilter)
      );
    });
  }, [certificates, expiryFilter, query, statusFilter]);
  const pageCount = Math.max(1, Math.ceil(visibleCertificates.length / pageSize));
  const currentPage = Math.min(page, pageCount);
  const paginatedCertificates = visibleCertificates.slice(
    (currentPage - 1) * pageSize,
    currentPage * pageSize,
  );

  function open(id: string) {
    const params = new URLSearchParams(searchParams.toString());
    params.set("selected", id);
    params.set("mode", "view");
    router.replace(`${pathname}?${params}`, { scroll: false });
  }

  function openCreate() {
    const params = new URLSearchParams(searchParams.toString());
    params.set("modal", "create");
    router.replace(`${pathname}?${params}`, { scroll: false });
  }

  useEffect(() => {
    if (!selectedId) return;
    let active = true;
    void apiRequest<CertificateDetail>(`/api/certificates/${selectedId}`)
      .then((value) => {
        if (active) setDetail({ id: selectedId, value });
      })
      .catch(() => {
        // The list projection remains a valid fallback when the detail request fails.
      });
    return () => {
      active = false;
    };
  }, [selectedId]);

  function close() {
    setError("");
    const params = new URLSearchParams(searchParams.toString());
    params.delete("selected");
    params.delete("mode");
    params.delete("section");
    router.replace(params.size ? `${pathname}?${params}` : pathname, { scroll: false });
  }

  return (
    <>
      <section className="certificate-section">
        <div className="certificate-actions">
          <div className="resource-operation-bar">
            <Button variant="tertiary" size="sm" onPress={() => router.refresh()}>
              <RefreshCw size={15} />
              {t("common.refresh")}
            </Button>
            <Button variant="primary" size="sm" onPress={openCreate}>
              <Plus size={15} />
              {t("certificate.create")}
            </Button>
          </div>
          <div className="resource-query-bar certificate-query-controls">
            <div className="resource-search">
              <Search size={15} aria-hidden="true" />
              <Input
                aria-label={t("common.search")}
                value={query}
                onChange={(event) => {
                  setQuery(event.target.value);
                  setPage(1);
                }}
                placeholder={t("certificate.searchPlaceholder")}
              />
            </div>
            <div className="certificate-filter-bar" aria-label={t("certificate.filters")}>
              <Select
                className="certificate-filter-select"
                selectedKey={statusFilter}
                onSelectionChange={(key) => {
                  setStatusFilter(String(key));
                  setPage(1);
                }}
                aria-label={t("certificate.statusFilter")}
              >
                <Select.Trigger>
                  <Select.Value />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="all">{t("certificate.allStatuses")}</ListBox.Item>
                    <ListBox.Item id="issued">{t("status.issued")}</ListBox.Item>
                    <ListBox.Item id="pending">{t("status.pending")}</ListBox.Item>
                    <ListBox.Item id="issuing">{t("status.issuing")}</ListBox.Item>
                    <ListBox.Item id="failed">{t("status.failed")}</ListBox.Item>
                    <ListBox.Item id="expired">{t("status.expired")}</ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
              <Select
                className="certificate-filter-select"
                selectedKey={expiryFilter}
                onSelectionChange={(key) => {
                  setExpiryFilter(String(key));
                  setPage(1);
                }}
                aria-label={t("certificate.expiryFilter")}
              >
                <Select.Trigger>
                  <Select.Value />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="all">{t("certificate.allValidity")}</ListBox.Item>
                    <ListBox.Item id="expired">{t("status.expired")}</ListBox.Item>
                    <ListBox.Item id="7">{t("certificate.expiring7")}</ListBox.Item>
                    <ListBox.Item id="30">{t("certificate.expiring30")}</ListBox.Item>
                    <ListBox.Item id="unissued">{t("certificate.unissued")}</ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>
          </div>
        </div>
        {error && !deleteTarget && !selected ? (
          <Alert status="danger" className="form-error" role="alert"><Alert.Content>
            {error}
          </Alert.Content></Alert>
        ) : null}
        <div className="certificate-compact">
          {paginatedCertificates.map((c) => (
            <Button variant="ghost" className="flow-panel" key={c.id} onPress={() => open(c.id)}>
              <span className="flow-heading">
                <strong>{c.name}</strong>
                <StatusTag status={c.status} />
              </span>
              <small>{c.domains.join(", ")}</small>
              <div className="flow-row">
                <div>
                  {c.notAfter ? formatDate(c.notAfter, locale) : t("dashboard.pendingIssuance")}
                  <small>{c.notAfter ? expiryLabel(c.notAfter, t) : null}</small>
                </div>
                <div>
                  {c.autoRenew && c.validationMode === "auto"
                    ? locale === "zh-CN"
                      ? "自动续期"
                      : "Auto-renew"
                    : locale === "zh-CN"
                      ? "需手动处理"
                      : "Manual"}
                  <small>
                    {t("nav.sites")} · {c.siteCount}
                  </small>
                </div>
              </div>
              {c.lastError ? (
                <small className="table-error">{translateErrorCode(c.lastErrorCode, c.lastError, t)}</small>
              ) : null}
            </Button>
          ))}
        </div>
        <div className="certificate-desktop">
          <Table className="table-pinned-columns">
            <Table.ScrollContainer>
              <Table.Content aria-label={t("nav.certificates")} className="min-w-[860px]">
                <Table.Header>
                  <Table.Column isRowHeader>{t("common.name")}</Table.Column>
                  <Table.Column>{t("certificate.domains")}</Table.Column>
                  <Table.Column>{locale === "zh-CN" ? "自动续期" : "Auto-renew"}</Table.Column>
                  <Table.Column>{t("nav.sites")}</Table.Column>
                  <Table.Column>{t("common.status")}</Table.Column>
                  <Table.Column>{t("certificate.expiresAt")}</Table.Column>

                  <Table.Column>{t("common.actions")}</Table.Column>
                </Table.Header>
                <Table.Body>
                  {paginatedCertificates.map((certificate) => (
                    <Table.Row key={certificate.id}>
                      <Table.Cell>
                        <Button variant="ghost" className="flow-link" onPress={() => open(certificate.id)}>
                          {certificate.name}
                        </Button>
                      </Table.Cell>
                      <Table.Cell>
                        <span className="domain-list" title={certificate.domains.join(", ")}>
                          {certificate.domains.join(", ")}
                        </span>
                      </Table.Cell>
                      <Table.Cell>
                        {certificate.validationMode === "manual"
                          ? locale === "zh-CN"
                            ? "手动验证"
                            : "Manual DNS"
                          : certificate.autoRenew
                            ? locale === "zh-CN"
                              ? "已开启"
                              : "On"
                            : locale === "zh-CN"
                              ? "未开启"
                              : "Off"}
                      </Table.Cell>
                      <Table.Cell>{certificate.siteCount}</Table.Cell>
                      <Table.Cell>
                        <div className="table-status-stack">
                          <StatusTag status={certificate.status} />
                          {certificate.lastError ? (
                            <span className="table-error">
                              {translateErrorCode(certificate.lastErrorCode, certificate.lastError, t)}
                            </span>
                          ) : null}
                        </div>
                      </Table.Cell>
                      <Table.Cell>
                        <div className="certificate-expiry">
                          <span>
                            {certificate.notAfter
                              ? formatDate(certificate.notAfter, locale)
                              : t("dashboard.pendingIssuance")}
                          </span>
                          {certificate.notAfter ? (
                            <small className={expiryTone(certificate.notAfter)}>
                              {expiryLabel(certificate.notAfter, t)}
                            </small>
                          ) : null}
                        </div>
                      </Table.Cell>
                      <Table.Cell>
                        <TableActions
                          actions={[
                            {
                              id: "details",
                              label: t("common.details"),
                              onPress: () => open(certificate.id),
                            },
                            ...(certificate.validationMode === "manual"
                              ? [
                                  {
                                    id: "manual",
                                    label: t("certificate.manualValidation"),
                                    onPress: () => openManual(certificate.id),
                                  },
                                ]
                              : []),
                            {
                              id: "edit",
                              label: t("dns.editAction"),
                              onPress: () => openMode(certificate.id, "edit"),
                            },
                            {
                              id: "issue",
                              label:
                                certificate.status === "failed"
                                  ? t("common.retry")
                                  : t("certificate.reissue"),
                              onPress: () => {
                                setError("");
                                setIssueTarget(certificate);
                              },
                              isDisabled: isIssuanceInProgress(certificate.status),
                            },
                            {
                              id: "delete",
                              label: t("dns.deleteAction"),
                              onPress: () => {
                                setError("");
                                setDeleteTarget(certificate);
                              },
                              tone: "danger",
                            },
                          ]}
                        />
                      </Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>
        </div>
        {visibleCertificates.length > 0 ? (
          <ResourcePagination
            page={currentPage}
            pageCount={pageCount}
            total={visibleCertificates.length}
            pageSize={pageSize}
            onPageChange={setPage}
            onPageSizeChange={(nextPageSize) => {
              setPageSize(nextPageSize);
              setPage(1);
            }}
          />
        ) : null}
        {certificates.length === 0 ? (
          <ResourceEmptyState
            icon={FileKey2}
            title={t("certificate.empty")}
            description={t("certificate.emptyDescription")}
            primaryAction={{ label: t("certificate.create"), icon: Plus, onPress: openCreate }}
          />
        ) : null}
        {certificates.length > 0 && visibleCertificates.length === 0 ? (
          <ResourceEmptyState
            icon={Search}
            title={t("certificate.noResults")}
            description={t("certificate.noResultsDescription")}
            primaryAction={{
              label: t("execution.clearFilters"),
              onPress: () => {
                setQuery("");
                setStatusFilter("all");
                setExpiryFilter("all");
                setPage(1);
              },
            }}
            variant="filtered"
          />
        ) : null}
      </section>
      <ResourceModal
        isOpen={Boolean(selected)}
        onOpenChange={(isOpen) => !isOpen && close()}
        title={
          mode === "manual-validation"
            ? zh
              ? "手动 DNS 验证"
              : "Manual DNS verification"
            : mode === "edit"
              ? zh
                ? `编辑${selected?.name ?? "证书"}`
                : `Edit ${selected?.name ?? "certificate"}`
              : (selected?.name ?? (zh ? "证书详情" : "Certificate details"))
        }
        description={
          mode === "manual-validation"
            ? zh
              ? "添加 TXT 记录并确认生效后继续签发"
              : "Add the TXT records and confirm propagation to continue."
            : mode === "edit"
              ? zh
                ? "调整证书配置后保存，敏感信息不会回显"
                : "Update settings without displaying sensitive values."
              : zh
                ? "查看证书身份、验证方式和签发状态"
                : "Review certificate identity, verification and issuance."
        }
        footer={
          mode === "edit" ? (
            <>
              <ModalCancelButton onPress={close} />
              <Button form="certificate-edit-form" type="submit" variant="primary" isDisabled={pending}>
                {pending ? (zh ? "正在保存" : "Saving") : zh ? "保存修改" : "Save changes"}
              </Button>
            </>
          ) : null
        }
      >
        {selected && mode === "edit" ? (
          detail?.id === selected.id ? (
            <CertificateEditPanel
              key={detail.value.id}
              certificate={detail.value}
              acmeAccounts={acmeAccounts}
              dnsAccounts={dnsAccounts}
              onSubmit={saveEdit}
              error={error}
            />
          ) : (
            <EmptyState className="empty-state"><Spinner size="sm" />{zh ? "正在加载证书配置。" : "Loading certificate\u2026"}</EmptyState>
          )
        ) : null}
        {selected && mode !== "manual-validation" && mode !== "edit" ? (
          <CertificateOverview targets={targets} key={selected.id} certificate={selected} />
        ) : null}
        {selected && mode !== "manual-validation" && selected.validationMode === "manual" ? (
          <div className="resource-detail-actions">
            <Button variant="primary" onPress={() => openManual(selected.id)}>
              <ExternalLink size={16} />
              {zh ? "打开手动验证" : "Open manual verification"}
            </Button>
          </div>
        ) : null}
        {selected && mode === "view" ? (
          <div className="resource-detail-actions">
            <Button
              variant="primary"
              isDisabled={isIssuanceInProgress(selected.status)}
              onPress={() => {
                setError("");
                setIssueTarget(selected);
              }}
            >
              <RefreshCw size={16} />
              {selected.status === "failed"
                ? zh
                  ? "重试签发"
                  : "Retry issuance"
                : zh
                  ? "立即重新签发"
                  : "Reissue now"}
            </Button>
            <Button variant="secondary" onPress={() => openMode(selected.id, "edit")}>
              <Pencil size={16} />
              {zh ? "编辑" : "Edit"}
            </Button>
            <Button
              variant="danger"
              onPress={() => {
                setError("");
                setDeleteTarget(selected);
              }}
            >
              <Trash2 size={16} />
              {zh ? "删除" : "Delete"}
            </Button>
          </div>
        ) : null}
        {selected && mode === "manual-validation" ? (
          <ManualValidationPanel certificateId={selected.id} />
        ) : null}
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(issueTarget)}
        onOpenChange={(isOpen) => !isOpen && setIssueTarget(null)}
        size="compact"
        title={
          issueTarget?.status === "failed"
            ? zh
              ? "重试签发证书"
              : "Retry issuance"
            : zh
              ? "立即重新签发"
              : "Reissue now"
        }
        description={
          zh
            ? `将以当前配置签发“${issueTarget?.name ?? ""}”的新版本。`
            : `Issue a new version of ${issueTarget?.name ?? ""} with the current settings.`
        }
        footer={
          <>
            <ModalCancelButton onPress={() => setIssueTarget(null)} />
            <Button variant="primary" onPress={issueCertificate} isDisabled={pending}>
              <RefreshCw size={16} />
              {pending ? (zh ? "正在排队" : "Queueing") : zh ? "确认签发" : "Confirm issuance"}
            </Button>
          </>
        }
      >
        <p className="confirm-copy">
          {zh
            ? "签发成功后会替换当前证书版本，并自动同步到已启用同步的网站和云端证书管理服务。"
            : "The new certificate will replace the current version and sync to automated sites and cloud services."}
        </p>
        {error ? (
          <Alert status="danger" className="form-error" role="alert"><Alert.Content>
            {error}
          </Alert.Content></Alert>
        ) : null}
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(deleteTarget)}
        onOpenChange={(isOpen) => !isOpen && setDeleteTarget(null)}
        size="compact"
        title={zh ? "删除证书" : "Delete certificate"}
        description={
          zh
            ? `将删除“${deleteTarget?.name ?? ""}”。此操作无法撤销。`
            : `Delete ${deleteTarget?.name ?? ""}? This cannot be undone.`
        }
        footer={
          <>
            <ModalCancelButton onPress={() => setDeleteTarget(null)} />
            <Button variant="danger" onPress={deleteCertificate} isDisabled={pending}>
              {pending ? (zh ? "正在删除" : "Deleting") : zh ? "确认删除" : "Confirm deletion"}
            </Button>
          </>
        }
      >
        <p className="confirm-copy">
          {zh
            ? "请先关闭自动续期、解绑网站并移除其他关联任务。删除证书不会移除网站已安装的证书。"
            : "Disable auto-renewal, unlink sites and remove linked tasks first. Installed certificates will remain in place."}
        </p>
        {error ? (
          <Alert status="danger" className="form-error" role="alert"><Alert.Content>
            {error}
          </Alert.Content></Alert>
        ) : null}
      </ResourceModal>
    </>
  );

  function openManual(id: string) {
    openMode(id, "manual-validation");
  }

  function openMode(id: string, nextMode: "view" | "edit" | "manual-validation") {
    const params = new URLSearchParams(searchParams.toString());
    params.set("selected", id);
    params.set("mode", nextMode);
    setError("");
    router.replace(`${pathname}?${params}`, { scroll: false });
  }

  async function saveEdit(payload: CertificateEditPayload) {
    if (!selected) return;
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${selected.id}`, { method: "PATCH", body: payload });
      setPending(false);
      setIssueTarget(selected);
      close();
      router.refresh();
    } catch (cause) {
      setPending(false);
      setError(
        cause instanceof Error ? cause.message : zh ? "无法保存证书" : "Could not save the certificate",
      );
    }
  }

  async function deleteCertificate() {
    if (!deleteTarget) return;
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${deleteTarget.id}`, { method: "DELETE" });
      setPending(false);
      setDeleteTarget(null);
      if (selectedId === deleteTarget.id) close();
      router.refresh();
    } catch (cause) {
      setPending(false);
      setError(
        cause instanceof ApiError && cause.status === 409
          ? zh
            ? "该证书仍被自动化或部署配置引用，无法删除。"
            : "Unlink sites and tasks and wait for active jobs to finish."
          : cause instanceof Error
            ? cause.message
            : zh
              ? "无法删除证书"
              : "Could not delete the certificate",
      );
    }
  }

  async function issueCertificate() {
    if (!issueTarget) return;
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${issueTarget.id}/issue`, { method: "POST" });
      setIssueTarget(null);
      router.refresh();
    } catch (cause) {
      setError(
        cause instanceof ApiError && cause.status === 409
          ? zh
            ? "该证书已有正在进行的签发或续期任务。"
            : "Issuance or renewal is already in progress."
          : cause instanceof Error
            ? cause.message
            : zh
              ? "无法发起签发任务"
              : "Could not queue issuance",
      );
    } finally {
      setPending(false);
    }
  }
}

type CertificateEditPayload = {
  name: string;
  acmeAccountId: string;
  defaultDnsAccountId: string;
  validationMode: string;
  domains: string[];
  keyAlgorithm: string;
  renewBeforeDays: number;
};

function CertificateEditPanel({
  certificate,
  acmeAccounts,
  dnsAccounts,
  onSubmit,
  error,
}: {
  certificate: CertificateDetail;
  acmeAccounts: ACMEAccount[];
  dnsAccounts: DNSAccount[];
  onSubmit: (payload: CertificateEditPayload) => void;
  error: string;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [name, setName] = useState(certificate.name);
  const [domainsText, setDomainsText] = useState(certificate.domains.join("\n"));
  const [keyAlgorithm, setKeyAlgorithm] = useState(certificate.keyAlgorithm);
  const [acmeAccountId, setAcmeAccountId] = useState(certificate.acmeAccountId);
  const [dnsAccountId, setDnsAccountId] = useState(certificate.defaultDnsAccountId);
  const [validationMode, setValidationMode] = useState(certificate.validationMode);
  const [renewBeforeDays, setRenewBeforeDays] = useState(String(certificate.renewBeforeDays || 30));
  const [validationError, setValidationError] = useState("");

  function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const domains = domainsText
      .split(/[\n,]/)
      .map((domain) => domain.trim().toLowerCase())
      .filter(Boolean);
    if (!name.trim()) return setValidationError(zh ? "请输入证书名称" : "Enter a certificate name");
    if (domains.length === 0)
      return setValidationError(zh ? "至少填写一个域名" : "Enter at least one domain");
    const domainError = validateDomains(domains, zh);
    if (domainError) return setValidationError(domainError);
    if (!acmeAccountId) return setValidationError(zh ? "请选择 ACME 账户" : "Select an ACME account");
    if (validationMode === "auto" && !dnsAccountId)
      return setValidationError(
        zh ? "自动 DNS 模式需要选择 DNS 账户" : "Select a DNS account for automatic verification",
      );
    setValidationError("");
    onSubmit({
      name: name.trim(),
      domains,
      keyAlgorithm,
      acmeAccountId,
      defaultDnsAccountId: validationMode === "auto" ? dnsAccountId : "",
      validationMode,
      renewBeforeDays: Number(renewBeforeDays) || 30,
    });
  }

  return (
    <Form id="certificate-edit-form" className="drawer-form" onSubmit={submit}>
      <div className="field-grid">
        <div className="field field-wide">
          <Label htmlFor="certificate-edit-name">{zh ? "名称" : "Name"}</Label>
          <Input
            id="certificate-edit-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
          />
        </div>
        <div className="field field-wide">
          <Label htmlFor="certificate-edit-domains">{zh ? "域名与 SAN" : "Domains and SANs"}</Label>
          <TextArea
            id="certificate-edit-domains"
            value={domainsText}
            onChange={(event) => setDomainsText(event.target.value)}
            required
          />
          <span className="field-help">
            {zh
              ? "每行一个域名。通配符只覆盖一层子域，三级域名需要单独添加对应通配符。"
              : "One domain per line. Wildcards cover exactly one subdomain level."}
          </span>
        </div>
        <div className="field">
          <Label>{zh ? "密钥算法" : "Key algorithm"}</Label>
          <Select
            selectedKey={keyAlgorithm}
            onSelectionChange={(key) => setKeyAlgorithm(String(key))}
            aria-label={zh ? "密钥算法" : "Key algorithm"}
          >
            <Select.Trigger>
              <Select.Value />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="ecdsa_p256">ECDSA P-256</ListBox.Item>
                <ListBox.Item id="ecdsa_p384">ECDSA P-384</ListBox.Item>
                <ListBox.Item id="rsa_2048">RSA 2048</ListBox.Item>
                <ListBox.Item id="rsa_4096">RSA 4096</ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>
        </div>
        <div className="field">
          <Label>{zh ? "提前续期天数" : "Days before expiry"}</Label>
          <Input
            type="number"
            min={1}
            max={90}
            value={renewBeforeDays}
            onChange={(event) => setRenewBeforeDays(event.target.value)}
          />
        </div>
        <div className="field">
          <Label>{zh ? "ACME 账户" : "ACME account"}</Label>
          <Select
            selectedKey={acmeAccountId || null}
            onSelectionChange={(key) => setAcmeAccountId(String(key))}
            aria-label={zh ? "ACME 账户" : "ACME account"}
          >
            <Select.Trigger>
              <Select.Value />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {acmeAccounts.map((account) => (
                  <ListBox.Item id={account.id} key={account.id}>
                    {account.name}
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
        </div>
        <div className="field">
          <Label>{zh ? "DNS 账户" : "DNS account"}</Label>
          <Select
            selectedKey={dnsAccountId || null}
            isDisabled={validationMode === "manual"}
            onSelectionChange={(key) => setDnsAccountId(String(key))}
            aria-label={zh ? "DNS 账户" : "DNS account"}
          >
            <Select.Trigger>
              <Select.Value />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {dnsAccounts.map((account) => (
                  <ListBox.Item id={account.id} key={account.id}>
                    {account.name}
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
        </div>
        <div className="field field-wide">
          <Label>{zh ? "DNS-01 验证方式" : "DNS-01 verification"}</Label>
          <Select
            selectedKey={validationMode}
            onSelectionChange={(key) => setValidationMode(String(key))}
            aria-label={zh ? "DNS-01 验证方式" : "DNS-01 verification"}
          >
            <Select.Trigger>
              <Select.Value />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                <ListBox.Item id="auto">{zh ? "自动更新 DNS TXT" : "Automatic DNS TXT"}</ListBox.Item>
                <ListBox.Item id="manual">{zh ? "手动添加 DNS TXT" : "Manual DNS TXT"}</ListBox.Item>
              </ListBox>
            </Select.Popover>
          </Select>
        </div>
      </div>
      {validationError || error ? (
        <Alert status="danger" className="form-error" role="alert"><Alert.Content>
          {validationError || error}
        </Alert.Content></Alert>
      ) : null}
    </Form>
  );
}

function ManualValidationPanel({ certificateId }: { certificateId: string }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [challenge, setChallenge] = useState<ManualChallenge | null>(null);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [checkingDNS, setCheckingDNS] = useState(false);
  const [checks, setChecks] = useState<ManualDNSCheck[] | null>(null);

  useEffect(() => {
    void apiRequest<ManualChallenge>(`/api/certificates/${certificateId}/manual-challenge`)
      .then(setChallenge)
      .catch((cause: Error) => setError(cause.message));
  }, [certificateId]);

  async function copy(value: string) {
    await navigator.clipboard.writeText(value);
  }

  async function copyAll() {
    if (!challenge) return;
    await copy(challenge.challenges.map((item) => `${item.fqdn}\tTXT\t${item.value}`).join("\n"));
  }

  async function continueValidation() {
    setPending(true);
    setError("");
    try {
      await apiRequest(`/api/certificates/${certificateId}/manual-challenge/continue`, { method: "POST" });
      setChallenge((current) => (current ? { ...current, status: "approved" } : current));
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : zh ? "无法继续验证" : "Could not continue validation",
      );
    } finally {
      setPending(false);
    }
  }

  async function checkDNS() {
    setCheckingDNS(true);
    setError("");
    try {
      const response = await apiRequest<{ data: ManualDNSCheck[] }>(
        `/api/certificates/${certificateId}/manual-challenge/check`,
      );
      setChecks(response.data);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : zh ? "无法检查 DNS 解析" : "DNS lookup failed");
    } finally {
      setCheckingDNS(false);
    }
  }

  if (error)
    return (
      <Alert status="danger" className="form-error" role="alert"><Alert.Content>
        {error}
      </Alert.Content></Alert>
    );
  if (!challenge)
    return (
      <EmptyState className="empty-state"><Spinner size="sm" />{zh ? "正在加载验证记录。" : "Loading validation records\u2026"}</EmptyState>
    );
  return (
    <div className="manual-validation">
      <div className="manual-validation-header">
        <div>
          <h2>{zh ? "待验证记录" : "Pending records"}</h2>
          <p>
            {zh ? "状态" : "Status"} ·{" "}
            {challenge.status === "waiting_user"
              ? zh
                ? "等待 DNS 生效"
                : "Waiting for DNS"
              : zh
                ? "已提交验证"
                : "Submitted"}
          </p>
        </div>
        <Button variant="secondary" onPress={copyAll}>
          <Copy size={16} />
          {zh ? "复制全部 TXT" : "Copy all TXT records"}
        </Button>
      </div>
      <Table className="table-pinned-columns">
        <Table.ScrollContainer>
          <Table.Content
            aria-label={zh ? "手动 DNS TXT 验证记录" : "Manual DNS TXT records"}
            className="min-w-[720px]"
          >
            <Table.Header>
              <Table.Column isRowHeader>{zh ? "域名" : "Domain"}</Table.Column>
              <Table.Column>{zh ? "记录名" : "Record name"}</Table.Column>
              <Table.Column>{zh ? "TXT 值" : "TXT value"}</Table.Column>
              <Table.Column>{zh ? "操作" : "Actions"}</Table.Column>
            </Table.Header>
            <Table.Body>
              {challenge.challenges.map((item) => (
                <Table.Row key={`${item.fqdn}-${item.value}`}>
                  <Table.Cell>{item.domain}</Table.Cell>
                  <Table.Cell>
                    <code className="dns-value">{item.fqdn}</code>
                  </Table.Cell>
                  <Table.Cell>
                    <code className="dns-value">{item.value}</code>
                  </Table.Cell>
                  <Table.Cell>
                    <TableActions
                      actions={[{ id: "copy", label: zh ? "复制" : "Copy", onPress: () => copy(item.value) }]}
                    />
                  </Table.Cell>
                </Table.Row>
              ))}
            </Table.Body>
          </Table.Content>
        </Table.ScrollContainer>
      </Table>
      <div className="manual-validation-check">
        <Button variant="secondary" isDisabled={checkingDNS} onPress={checkDNS}>
          <CircleAlert size={16} />
          {checkingDNS ? (zh ? "正在检查" : "Checking") : zh ? "检查 DNS 解析" : "Check DNS"}
        </Button>
        {checks ? (
          <div className="manual-dns-check-results">
            {checks.map((item) => (
              <div
                className={item.matched ? "manual-dns-check-ok" : "manual-dns-check-pending"}
                key={`${item.fqdn}-${item.expected}`}
              >
                <strong>{item.fqdn}</strong>
                <span>
                  {item.matched
                    ? zh
                      ? "已解析到预期 TXT 值"
                      : "Expected TXT value found"
                    : item.error
                      ? zh
                        ? "暂时无法查询到 TXT 记录"
                        : "TXT lookup unavailable"
                      : zh
                        ? "尚未解析到预期 TXT 值"
                        : "Expected TXT value not yet found"}
                </span>
              </div>
            ))}
            <p>
              {zh
                ? "服务器查询结果与公网 DNS 可能因传播延迟而不同。"
                : "Public DNS results may differ while records propagate."}
            </p>
          </div>
        ) : null}
      </div>
      {challenge.status === "waiting_user" ? (
        <div className="form-actions">
          <Button variant="primary" isDisabled={pending} onPress={continueValidation}>
            <CheckCircle2 size={17} />
            {pending
              ? zh
                ? "正在提交"
                : "Submitting"
              : zh
                ? "TXT 已生效，继续验证"
                : "TXT is live, continue"}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function CertificateOverview({
  certificate,
  targets,
}: {
  certificate: Certificate;
  targets: DeploymentTarget[];
}) {
  const showVersions = useSearchParams().get("section") === "versions";
  const [revision, reload] = useState(0);
  const router = useRouter();
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const [versions, setVersions] = useState<CertificateVersion[] | null>(null);
  const [relations, setRelations] = useState<CertificateRelations | null>(null);
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let active = true;
    void Promise.all([
      apiRequest<{ data: CertificateVersion[] }>(`/api/certificates/${certificate.id}/versions`),
      apiRequest<CertificateRelations>(`/api/certificates/${certificate.id}/relations`),
    ])
      .then(([versionResponse, relationResponse]) => {
        if (!active) return;
        setLoadError("");
        setVersions(versionResponse.data);
        setRelations(relationResponse);
      })
      .catch((cause: Error) => {
        if (active) setLoadError(cause.message);
      });
    return () => {
      active = false;
    };
  }, [certificate.id, certificate.fingerprint, revision]);
  useEffect(() => {
    if (isIssuanceInProgress(certificate.status)) {
      const timer = setTimeout(() => {
        router.refresh();
        reload((n) => n + 1);
      }, 5000);
      return () => clearTimeout(timer);
    }
    if (!relations?.deployments.some((d) => ["queued", "running"].includes(d.status))) return;
    const timer = setTimeout(() => reload((n) => n + 1), 4000);
    return () => clearTimeout(timer);
  }, [relations, revision, certificate.status, router]);
  return (
    <div className="certificate-detail">
      <Link className="flow-link" href={"/workspace?selected=" + certificate.id}>
        {zh ? "在证书托管中查看" : "Open in workspace"} →
      </Link>
      {relations ? (
        <Lifecycle
          versions={versions}
          certificate={certificate}
          relations={relations}
          targets={targets}
          reload={() => reload((n) => n + 1)}
        />
      ) : null}
      <dl className="resource-details">
        <div>
          <dt>{zh ? "状态" : "Status"}</dt>
          <dd>
            <StatusTag status={certificate.status} />
          </dd>
        </div>
        <div>
          <dt>{zh ? "密钥算法" : "Key algorithm"}</dt>
          <dd>{certificate.keyAlgorithm}</dd>
        </div>
        <div>
          <dt>{zh ? "验证方式" : "Verification"}</dt>
          <dd>
            {certificate.validationMode === "manual"
              ? zh
                ? "手动 DNS TXT"
                : "Manual DNS TXT"
              : zh
                ? "自动 DNS"
                : "Automatic DNS"}
          </dd>
        </div>
        <div>
          <dt>{zh ? "到期时间" : "Expires"}</dt>
          <dd>
            {certificate.notAfter ? (
              <>
                <span>{formatDate(certificate.notAfter, locale)}</span>
                <small className={expiryTone(certificate.notAfter)}>
                  {expiryLabel(certificate.notAfter, t)}
                </small>
              </>
            ) : zh ? (
              "待签发"
            ) : (
              "Pending issuance"
            )}
          </dd>
        </div>
        <div className="certificate-detail-wide">
          <dt>{zh ? "SAN 与通配符域名" : "SANs and wildcard domains"}</dt>
          <dd>
            <ul className="certificate-domain-list">
              {certificate.domains.map((domain) => (
                <li key={domain}>
                  <code>{domain}</code>
                  <span>
                    {domain.startsWith("*.")
                      ? zh
                        ? "覆盖一层子域"
                        : "One subdomain level"
                      : zh
                        ? "精确域名"
                        : "Exact domain"}
                  </span>
                </li>
              ))}
            </ul>
          </dd>
        </div>
        <div className="certificate-detail-wide">
          <dt>{zh ? "SHA-256 指纹" : "SHA-256 fingerprint"}</dt>
          <dd className="dns-value">
            {certificate.fingerprint || (zh ? "签发后生成" : "Available after issuance")}
          </dd>
        </div>
        <div>
          <dt>{zh ? "最近签发" : "Last issued"}</dt>
          <dd>
            {certificate.lastIssuedAt ? formatDate(certificate.lastIssuedAt, locale) : zh ? "暂无" : "None"}
          </dd>
        </div>
        <div>
          <dt>{zh ? "创建时间" : "Created"}</dt>
          <dd>{formatDate(certificate.createdAt, locale)}</dd>
        </div>
      </dl>
      {certificate.lastError ? (
        <Alert status="danger" className="form-error" role="alert"><Alert.Content>
          {translateErrorCode(certificate.lastErrorCode, certificate.lastError, t)}
        </Alert.Content></Alert>
      ) : null}
      {loadError ? (
        <Alert status="danger" className="form-error" role="alert"><Alert.Content>
          {zh ? "无法加载版本与关联资源" : "Unable to load versions and resources"} · {loadError}
        </Alert.Content></Alert>
      ) : null}
      <Expandable className="flow-stack" open={showVersions} title={locale === "zh-CN" ? "版本历史与关联资源" : "Version history and resources"}>

        <CertificateVersionHistory versions={versions} />
        <CertificateRelationSummary relations={relations} />
      </Expandable>
    </div>
  );
}

function CertificateVersionHistory({ versions }: { versions: CertificateVersion[] | null }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  return (
    <section className="certificate-subsection" aria-labelledby="certificate-version-heading">
      <div className="certificate-subsection-heading">
        <History size={17} aria-hidden="true" />
        <div>
          <h2 id="certificate-version-heading">{zh ? "版本历史" : "Version history"}</h2>
          <p>
            {zh
              ? "仅展示版本元数据，私钥与证书内容不会在页面回显。"
              : "Only version metadata is shown. Private keys and certificate contents stay hidden."}
          </p>
        </div>
      </div>
      {versions === null ? (
        <div className="certificate-inline-loading" role="status">
          <Spinner size="sm" />
          {zh ? "正在加载版本历史。" : "Loading version history\u2026"}
        </div>
      ) : versions.length === 0 ? (
        <EmptyState className="certificate-inline-empty">{zh ? "尚无已签发版本。" : "No versions issued yet."}</EmptyState>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content
              aria-label={zh ? "证书版本历史" : "Certificate version history"}
              className="min-w-[680px]"
            >
              <Table.Header>
                <Table.Column isRowHeader>{zh ? "版本" : "Version"}</Table.Column>
                <Table.Column>{zh ? "有效期" : "Validity"}</Table.Column>
                <Table.Column>{zh ? "签发时间" : "Issued"}</Table.Column>
                <Table.Column>{zh ? "状态" : "Status"}</Table.Column>
              </Table.Header>
              <Table.Body>
                {versions.map((version) => (
                  <Table.Row key={version.id}>
                    <Table.Cell>
                      <div className="version-cell">
                        <strong>
                          {version.isCurrent ? (zh ? "当前版本" : "Current") : zh ? "历史版本" : "Previous"}
                        </strong>
                        <code>{version.serialNumber || version.fingerprint || version.id}</code>
                      </div>
                    </Table.Cell>
                    <Table.Cell>
                      {formatDate(version.notBefore, locale)} – {formatDate(version.notAfter, locale)}
                    </Table.Cell>
                    <Table.Cell>{formatDate(version.issuedAt, locale)}</Table.Cell>
                    <Table.Cell>
                      {version.revokedAt ? (
                        <StatusTag status="revoked" />
                      ) : version.isCurrent ? (
                        <StatusTag status="issued" />
                      ) : (
                        <span className="muted">{zh ? "已归档" : "Archived"}</span>
                      )}
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}
    </section>
  );
}

function CertificateRelationSummary({ relations }: { relations: CertificateRelations | null }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  return (
    <section className="certificate-subsection" aria-labelledby="certificate-relations-heading">
      <div className="certificate-subsection-heading">
        <div>
          <h2 id="certificate-relations-heading">{zh ? "关联资源" : "Linked resources"}</h2>
          <p>
            {zh
              ? "证书重新签发成功后，已启用的自动化会按其配置继续执行。"
              : "Enabled tasks will run after a successful reissue."}
          </p>
        </div>
      </div>
      {relations === null ? (
        <div className="certificate-inline-loading" role="status">
          <Spinner size="sm" />
          {zh ? "正在加载关联资源。" : "Loading resources\u2026"}
        </div>
      ) : (
        <div className="certificate-relations-grid">
          <RelationCard
            title={zh ? "ACME 账户" : "ACME account"}
            resource={relations.acmeAccount}
            empty={zh ? "未找到关联账户" : "No linked account"}
          />
          <RelationCard
            title={zh ? "DNS 账户" : "DNS account"}
            resource={relations.dnsAccount}
            empty={zh ? "手动验证或未配置 DNS 账户" : "Manual verification or no DNS account"}
          />
          <RelationCard
            title={zh ? "自动化任务" : "Automation tasks"}
            count={relations.automations.length}
            detail={
              relations.automations.length
                ? relations.automations
                    .map((item) => `${item.name} · ${automationActionLabel(item.actionType, zh)}`)
                    .join(", ")
                : zh
                  ? "尚未配置"
                  : "Not configured"
            }
          />
          <RelationCard
            title={zh ? "部署目标" : "Deployment targets"}
            count={relations.deployments.length}
            detail={
              relations.deployments.length
                ? relations.deployments.map((item) => item.targetName).join(", ")
                : zh
                  ? "尚未配置"
                  : "Not configured"
            }
          />
        </div>
      )}
    </section>
  );
}

function RelationCard({
  title,
  resource,
  empty,
  count,
  detail,
}: {
  title: string;
  resource?: { name: string; status: string } | null;
  empty?: string;
  count?: number;
  detail?: string;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  return (
    <Card className="certificate-relation-card">
      <span>{title}</span>
      <strong>
        {resource ? resource.name : count === undefined ? empty : zh ? `${count} 个` : `${count}`}
      </strong>
      <small>{resource ? resource.status : detail}</small>
    </Card>
  );
}

function automationActionLabel(
  action: CertificateRelations["automations"][number]["actionType"],
  zh: boolean,
) {
  return action === "renew_certificate"
    ? zh
      ? "定期续期"
      : "Scheduled renewal"
    : action === "upload_ssl"
      ? zh
        ? "上传 SSL"
        : "SSL upload"
      : zh
        ? "更新 ALB"
        : "ALB update";
}

function isIssuanceInProgress(status: string) {
  return ["pending", "issuing", "renewing"].includes(status);
}

function matchesExpiry(certificate: Certificate, filter: string) {
  if (filter === "all") return true;
  if (!certificate.notAfter) return filter === "unissued";
  const remaining = Math.ceil((new Date(certificate.notAfter).getTime() - Date.now()) / 86_400_000);
  if (filter === "expired") return remaining < 0;
  if (filter === "7") return remaining >= 0 && remaining <= 7;
  if (filter === "30") return remaining >= 0 && remaining <= 30;
  return false;
}

function expiryLabel(value: string, t: ReturnType<typeof useLocale>["t"]) {
  const remaining = Math.ceil((new Date(value).getTime() - Date.now()) / 86_400_000);
  if (remaining < 0) return t("certificate.expiredDays", { days: Math.abs(remaining) });
  if (remaining === 0) return t("certificate.expiresToday");
  return t("certificate.daysRemaining", { days: remaining });
}

function expiryTone(value: string) {
  const remaining = Math.ceil((new Date(value).getTime() - Date.now()) / 86_400_000);
  if (remaining < 0) return "certificate-expiry-danger";
  if (remaining <= 7) return "certificate-expiry-warning";
  return "certificate-expiry-neutral";
}

function validateDomains(domains: string[], zh: boolean) {
  const unique = new Set<string>();
  const wildcards = new Map<string, string>();
  for (const domain of domains) {
    if (unique.has(domain)) return zh ? `域名重复：${domain}` : `Duplicate domain: ${domain}`;
    unique.add(domain);
    if (
      domain.length > 253 ||
      !/^(\*\.)?([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i.test(domain)
    ) {
      return zh ? `域名格式无效：${domain}` : `Invalid domain: ${domain}`;
    }
    if (domain.startsWith("*.")) wildcards.set(domain.slice(2), domain);
  }
  for (const domain of domains) {
    if (domain.startsWith("*.")) continue;
    const [, ...parentLabels] = domain.split(".");
    const wildcard = wildcards.get(parentLabels.join("."));
    if (wildcard)
      return zh
        ? `域名 ${domain} 已被 ${wildcard} 覆盖，请移除精确域名`
        : `Remove ${domain}, already covered by ${wildcard}`;
  }
  return "";
}
