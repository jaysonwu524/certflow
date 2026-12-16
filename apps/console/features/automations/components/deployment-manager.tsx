"use client";

import { useEffect, useMemo, useState } from "react";
import { Button, Checkbox, Dropdown, Input, ListBox, Select, Table, Alert, Form, Label } from "@heroui/react";
import { AlertTriangle, Play, Plus, RefreshCw, RotateCw, Search, Trash2 } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { StatusTag } from "@/components/ui/status-tag";
import { ModalCancelButton, ResourceModal } from "@/components/ui/resource-modal";
import { ResourcePagination } from "@/components/ui/resource-pagination";
import { ResourceEmptyState } from "@/components/ui/resource-empty-state";
import { TableActions } from "@/components/ui/table-actions";
import { formatDateTime } from "@/lib/presentation";
import { translateErrorCode } from "@/lib/error-message";
import { useLocale } from "@/components/providers/locale-provider";
import type {
  ALBListener,
  ALBLoadBalancer,
  ALBRegion,
  AutomationRun,
  AutomationTask,
  Certificate,
  CloudCredential,
  DeploymentTarget,
} from "@/lib/api";

type ActionType = "renew_certificate" | "upload_ssl" | "deploy_alb";
function taskLabels(zh: boolean): Record<ActionType, string> {
  return {
    renew_certificate: zh ? "定期续期证书" : "Scheduled renewal",
    upload_ssl: zh ? "上传云证书平台" : "Upload to Certificate Management",
    deploy_alb: zh ? "ALB 配置更新" : "Update ALB",
  };
}

function operationLabels(zh: boolean): Record<string, string> {
  return {
    describe_regions: zh ? "读取 ALB 地域" : "List ALB regions",
    list_load_balancers: zh ? "读取 ALB 列表" : "List load balancers",
    get_load_balancer: zh ? "读取 ALB 属性" : "Read ALB attributes",
    list_listeners: zh ? "读取监听器列表" : "List listeners",
  };
}

class ALBPermissionError extends Error {
  constructor(
    message: string,
    readonly permission: string,
    readonly operation: string,
  ) {
    super(message);
    this.name = "ALBPermissionError";
  }
}

export function DeploymentManager({
  credentials,
  certificates,
  initialTargets,
  initialAutomations,
}: {
  credentials: CloudCredential[];
  certificates: Certificate[];
  initialTargets: DeploymentTarget[];
  initialAutomations: AutomationTask[];
}) {
  const router = useRouter();
  const { t, locale } = useLocale();
  const zh = locale === "zh-CN";
  const actionLabels = useMemo(() => taskLabels(zh), [zh]);
  const albOperationLabels = operationLabels(zh);
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const targets = initialTargets;
  const [automations, setAutomations] = useState(initialAutomations);
  const [automationOpen, setAutomationOpen] = useState(false);
  const [editingAutomationId, setEditingAutomationId] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [regionId, setRegionId] = useState("");
  const [regions, setRegions] = useState<ALBRegion[]>([]);
  const [loadBalancers, setLoadBalancers] = useState<ALBLoadBalancer[]>([]);
  const [loadBalancerId, setLoadBalancerId] = useState("");
  const [listeners, setListeners] = useState<ALBListener[]>([]);
  const [listenerId, setListenerId] = useState("");
  const [taskName, setTaskName] = useState("");
  const [certificateId, setCertificateId] = useState("");
  const [actionType, setActionType] = useState<ActionType>("renew_certificate");
  const [intervalMinutes, setIntervalMinutes] = useState("1440");
  const [uploadCredentialID, setUploadCredentialID] = useState("");
  const [selectedTargetIDs, setSelectedTargetIDs] = useState<string[]>([]);
  const [useExistingTargets, setUseExistingTargets] = useState(false);
  const [taskEnabled, setTaskEnabled] = useState(true);
  const [automationRuns, setAutomationRuns] = useState<AutomationRun[]>([]);
  const [loadedRunsAutomationID, setLoadedRunsAutomationID] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState<{
    kind: "automation";
    id: string;
    name: string;
  } | null>(null);
  const [runConfirmation, setRunConfirmation] = useState<AutomationTask | null>(null);
  const [automationQuery, setAutomationQuery] = useState("");
  const [automationPage, setAutomationPage] = useState(1);
  const [automationPageSize, setAutomationPageSize] = useState(10);
  const [albPermissionError, setALBPermissionError] = useState<ALBPermissionError | null>(null);

  // HeroUI modals manage focus globally. Replace the editor while showing the
  // permission guidance instead of stacking two modal focus traps.
  function showALBPermissionError(nextError: ALBPermissionError) {
    setAutomationOpen(false);
    setALBPermissionError(nextError);
  }

  function dismissALBPermissionError() {
    setALBPermissionError(null);
    setAutomationOpen(true);
  }

  async function reloadAutomations() {
    const response = await fetch("/api/automations");
    if (!response.ok) return false;
    const body = (await response.json()) as { data?: AutomationTask[] };
    setAutomations(body.data ?? []);
    return true;
  }

  useEffect(() => {
    const syncAutomationStatus = (event: Event) => {
      const realtime = event as CustomEvent<{ topic?: string }>;
      if (realtime.detail?.topic !== "execution.status") return;
      void reloadAutomations().catch(() => {
        // The list remains usable with its last known state until the next event or manual refresh.
      });
    };
    window.addEventListener("certflow:realtime", syncAutomationStatus);
    return () => window.removeEventListener("certflow:realtime", syncAutomationStatus);
  }, []);

  const automationDetail = automations.find((item) => item.id === searchParams.get("automation")) ?? null;
  const visibleAutomations = useMemo(() => {
    const query = automationQuery.trim().toLowerCase();
    if (!query) return automations;
    return automations.filter((item) =>
      [item.name, item.certificateName, actionLabels[item.actionType], item.lastStatus]
        .join(" ")
        .toLowerCase()
        .includes(query),
    );
  }, [automationQuery, automations, actionLabels]);
  const automationPageCount = Math.max(1, Math.ceil(visibleAutomations.length / automationPageSize));
  const currentAutomationPage = Math.min(automationPage, automationPageCount);
  const paginatedAutomations = visibleAutomations.slice(
    (currentAutomationPage - 1) * automationPageSize,
    currentAutomationPage * automationPageSize,
  );

  function openAutomation(item: AutomationTask) {
    setAutomationRuns([]);
    setLoadedRunsAutomationID("");
    const params = new URLSearchParams(searchParams.toString());
    params.set("automation", item.id);
    router.replace(`${pathname}?${params}`, { scroll: false });
  }

  function closeAutomationDetail() {
    setAutomationRuns([]);
    setLoadedRunsAutomationID("");
    const params = new URLSearchParams(searchParams.toString());
    params.delete("automation");
    router.replace(params.size ? `${pathname}?${params}` : pathname, { scroll: false });
  }

  function editAutomation(item: AutomationTask) {
    setEditingAutomationId(item.id);
    setTaskName(item.name);
    setCertificateId(item.certificateId);
    setActionType(item.actionType);
    setIntervalMinutes(String(item.intervalMinutes));
    setUploadCredentialID(item.cloudCredentialId ?? "");
    setSelectedTargetIDs(item.targetIds ?? []);
    setUseExistingTargets(item.actionType === "deploy_alb");
    setTaskEnabled(item.enabled);
    closeAutomationDetail();
    setAutomationOpen(true);
  }

  function openNewAutomation(nextAction: ActionType) {
    setEditingAutomationId("");
    setTaskName("");
    setCertificateId("");
    setActionType(nextAction);
    setIntervalMinutes("1440");
    setUploadCredentialID("");
    setSelectedTargetIDs([]);
    setUseExistingTargets(false);
    handleCredentialChange("");
    setTaskEnabled(true);
    setError("");
    setAutomationOpen(true);
  }

  function closeAutomationEditor() {
    setAutomationOpen(false);
    setEditingAutomationId("");
    setError("");
  }

  useEffect(() => {
    if (!credentialId) return;
    const controller = new AbortController();

    void fetch(`/api/cloud-credentials/${credentialId}/alb/regions`, { signal: controller.signal })
      .then(async (response) =>
        response.ok
          ? response.json()
          : Promise.reject(
              await readALBError(response, zh ? "无法读取阿里云地域" : "Could not load Aliyun regions"),
            ),
      )
      .then((body) => {
        if (!controller.signal.aborted) setRegions(body.data ?? []);
      })
      .catch((requestError: unknown) => {
        if (controller.signal.aborted) return;
        if (requestError instanceof ALBPermissionError) {
          showALBPermissionError(requestError);
          return;
        }
        setError(
          requestError instanceof Error
            ? requestError.message
            : zh
              ? "无法读取阿里云地域"
              : "Could not load Aliyun regions",
        );
      });

    return () => controller.abort();
  }, [credentialId, zh]);

  useEffect(() => {
    if (!credentialId || !regionId) return;
    const controller = new AbortController();
    const url = `/api/cloud-credentials/${credentialId}/alb/load-balancers?regionId=${encodeURIComponent(regionId)}`;

    void fetch(url, { signal: controller.signal })
      .then(async (response) =>
        response.ok
          ? response.json()
          : Promise.reject(
              await readALBError(response, zh ? "无法读取 ALB" : "Could not load load balancers"),
            ),
      )
      .then((body) => {
        if (!controller.signal.aborted) setLoadBalancers(body.data ?? []);
      })
      .catch((requestError: unknown) => {
        if (controller.signal.aborted) return;
        if (requestError instanceof ALBPermissionError) {
          showALBPermissionError(requestError);
          return;
        }
        setError(
          requestError instanceof Error
            ? requestError.message
            : zh
              ? "无法读取 ALB"
              : "Could not load load balancers",
        );
      });

    return () => controller.abort();
  }, [credentialId, regionId, zh]);

  useEffect(() => {
    if (!credentialId || !regionId || !loadBalancerId) return;
    const controller = new AbortController();
    const url = `/api/cloud-credentials/${credentialId}/alb/load-balancers/${loadBalancerId}/listeners?regionId=${encodeURIComponent(regionId)}`;

    void fetch(url, { signal: controller.signal })
      .then(async (response) =>
        response.ok
          ? response.json()
          : Promise.reject(await readALBError(response, zh ? "无法读取监听器" : "Could not load listeners")),
      )
      .then((body) => {
        if (!controller.signal.aborted) setListeners(body.data ?? []);
      })
      .catch((requestError: unknown) => {
        if (controller.signal.aborted) return;
        if (requestError instanceof ALBPermissionError) {
          showALBPermissionError(requestError);
          return;
        }
        setError(
          requestError instanceof Error
            ? requestError.message
            : zh
              ? "无法读取监听器"
              : "Could not load listeners",
        );
      });

    return () => controller.abort();
  }, [credentialId, regionId, loadBalancerId, zh]);

  useEffect(() => {
    if (!automationDetail) return;
    const controller = new AbortController();
    const automationID = automationDetail.id;
    void fetch(`/api/automations/${automationID}/runs`, { signal: controller.signal })
      .then((response) =>
        response.ok
          ? response.json()
          : Promise.reject(new Error(zh ? "无法读取运行记录" : "Could not load run history")),
      )
      .then((body) => {
        if (!controller.signal.aborted) {
          setAutomationRuns(body.data ?? []);
          setLoadedRunsAutomationID(automationID);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setAutomationRuns([]);
          setLoadedRunsAutomationID(automationID);
        }
      });
    return () => controller.abort();
  }, [automationDetail, zh]);

  function handleCredentialChange(nextCredentialId: string) {
    setCredentialId(nextCredentialId);
    setRegionId("");
    setRegions([]);
    setLoadBalancers([]);
    setLoadBalancerId("");
    setListeners([]);
    setListenerId("");
    setError("");
    setALBPermissionError(null);
  }

  function handleRegionChange(nextRegionId: string) {
    setRegionId(nextRegionId);
    setLoadBalancers([]);
    setLoadBalancerId("");
    setListeners([]);
    setListenerId("");
    setError("");
  }

  function handleLoadBalancerChange(nextLoadBalancerId: string) {
    setLoadBalancerId(nextLoadBalancerId);
    setListeners([]);
    setListenerId("");
    setError("");
  }

  async function createAutomation(event: React.FormEvent) {
    event.preventDefault();
    setPending(true);
    setError("");
    if (!taskName.trim()) {
      setError(zh ? "请输入任务名称" : "Enter a task name");
      setPending(false);
      return;
    }
    if (!certificateId) {
      setError(zh ? "请选择证书" : "Select a certificate");
      setPending(false);
      return;
    }
    if (actionType === "upload_ssl" && !uploadCredentialID) {
      setError(zh ? "请选择用于上传 SSL 证书的阿里云凭证" : "Choose an Aliyun credential for upload");
      setPending(false);
      return;
    }
    const shouldConfigureInlineTarget = actionType === "deploy_alb" && !useExistingTargets;
    if (shouldConfigureInlineTarget && (!credentialId || !regionId || !loadBalancerId || !listenerId)) {
      setError(zh ? "请完整填写 ALB 配置" : "Complete the ALB settings");
      setPending(false);
      return;
    }
    if (actionType === "deploy_alb" && useExistingTargets && selectedTargetIDs.length === 0) {
      setError(
        zh
          ? "请选择至少一个已配置的 ALB 目标，或改为直接配置监听器"
          : "Select at least one existing ALB target or configure a listener",
      );
      setPending(false);
      return;
    }
    const response = await fetch(
      editingAutomationId ? `/api/automations/${editingAutomationId}` : "/api/automations",
      {
        method: editingAutomationId ? "PATCH" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: taskName.trim(),
          certificateId,
          actionType,
          intervalMinutes: Number(intervalMinutes),
          cloudCredentialId: actionType === "upload_ssl" ? uploadCredentialID : "",
          deploymentTargetIds: actionType === "deploy_alb" && useExistingTargets ? selectedTargetIDs : [],
          inlineDeploymentTarget: shouldConfigureInlineTarget
            ? { cloudCredentialId: credentialId, regionId, loadBalancerId, listenerId }
            : undefined,
          enabled: taskEnabled,
        }),
      },
    );
    if (!response.ok) {
      setError(await readError(response, zh ? "无法创建自动化任务" : "Could not save the automation"));
      setPending(false);
      return;
    }
    await reloadAutomations().catch(() => false);
    closeAutomationEditor();
    setPending(false);
    router.refresh();
  }
  async function runAutomation(id: string) {
    setPending(true);
    setError("");
    try {
      const response = await fetch(`/api/automations/${id}/run`, { method: "POST" });
      if (!response.ok) {
        setError(await readError(response, zh ? "无法立即执行自动化任务" : "Could not start the task"));
        return false;
      }
      const body = (await response.json().catch(() => ({ status: "queued" }))) as {
        status?: string;
        runId?: string;
      };
      setAutomations((items) =>
        items.map((item) =>
          item.id === id
            ? { ...item, lastStatus: body.status === "waiting_for_certificate" ? "skipped" : "queued" }
            : item,
        ),
      );
      router.refresh();
      return true;
    } catch {
      setError(zh ? "无法立即执行自动化任务" : "Could not start the task");
      return false;
    } finally {
      setPending(false);
    }
  }

  async function toggleAutomation(item: AutomationTask) {
    setPending(true);
    setError("");
    try {
      const response = await fetch(`/api/automations/${item.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: item.name,
          certificateId: item.certificateId,
          actionType: item.actionType,
          intervalMinutes: item.intervalMinutes,
          cloudCredentialId: item.cloudCredentialId,
          deploymentTargetIds: item.targetIds,
          enabled: !item.enabled,
        }),
      });
      if (!response.ok) {
        setError(await readError(response, zh ? "无法更新任务状态" : "Could not update task status"));
        return;
      }
      setAutomations((items) =>
        items.map((current) =>
          current.id === item.id ? { ...current, enabled: !current.enabled } : current,
        ),
      );
      router.refresh();
    } catch {
      setError(zh ? "无法更新任务状态" : "Could not update task status");
    } finally {
      setPending(false);
    }
  }

  async function confirmRun() {
    if (!runConfirmation) return;
    if (await runAutomation(runConfirmation.id)) setRunConfirmation(null);
  }

  async function deleteResource() {
    if (!confirmDelete) return;
    setPending(true);
    setError("");
    const response = await fetch(`/api/automations/${confirmDelete.id}`, { method: "DELETE" });
    if (!response.ok) {
      setError(await readError(response, zh ? "无法删除资源" : "Could not delete the resource"));
      setPending(false);
      return;
    }
    setAutomations((items) => items.filter((item) => item.id !== confirmDelete.id));
    closeAutomationDetail();
    setConfirmDelete(null);
    setPending(false);
    router.refresh();
  }

  return (
    <div className="configuration-layout">
      {error ? (
        <Alert status="danger" className="form-error" role="alert"><Alert.Content>
          {error}
        </Alert.Content></Alert>
      ) : null}
      <div className="automation-actions">
        <div className="resource-operation-bar">
          <Button variant="tertiary" size="sm" onPress={() => router.refresh()}>
            <RefreshCw size={15} />
            {zh ? "刷新" : "Refresh"}
          </Button>
          <Dropdown>
            <Button
              className="automation-create-button"
              size="sm"
              variant="primary"
              aria-label={zh ? "新建自动化任务" : "Create automation"}
            >
              <Plus size={15} />
              {zh ? "新建任务" : "New task"}
            </Button>
            <Dropdown.Popover placement="bottom end">
              <Dropdown.Menu
                onAction={(key) => openNewAutomation(String(key) as ActionType)}
                aria-label={zh ? "选择自动化任务类型" : "Choose a task type"}
              >
                <Dropdown.Item id="renew_certificate">{zh ? "证书续期" : "Renew certificate"}</Dropdown.Item>
                <Dropdown.Item id="upload_ssl">
                  {zh ? "上传云证书平台" : "Upload to Certificate Management"}
                </Dropdown.Item>
                <Dropdown.Item id="deploy_alb">ALB {zh ? "配置更新" : "Update ALB"}</Dropdown.Item>
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        </div>
        <div className="resource-query-bar automation-query-controls">
          <div className="resource-search">
            <Search size={15} aria-hidden="true" />
            <Input
              aria-label={zh ? "搜索自动化任务" : "Search automations"}
              value={automationQuery}
              onChange={(event) => {
                setAutomationQuery(event.target.value);
                setAutomationPage(1);
              }}
              placeholder={
                zh ? "搜索任务、证书、动作或状态" : "Search tasks, certificates, actions or status"
              }
            />
          </div>
        </div>
      </div>
      <section className="automation-section">
        {automations.length === 0 ? (
          <ResourceEmptyState
            icon={RotateCw}
            title={zh ? "尚未配置自动化任务" : "No automation tasks"}
            description={
              zh
                ? "创建任务后，可定期续期证书、上传云证书平台或更新 ALB。"
                : "Create tasks to renew certificates, upload them or update ALB."
            }
          />
        ) : null}
        {automations.length > 0 && visibleAutomations.length === 0 ? (
          <ResourceEmptyState
            icon={Search}
            title={zh ? "没有匹配的自动化任务" : "No matching tasks"}
            description={
              zh
                ? "试试调整任务、证书、动作或状态关键词。"
                : "Try a different task, certificate, action or status."
            }
            primaryAction={{
              label: zh ? "清除搜索" : "Clear search",
              onPress: () => {
                setAutomationQuery("");
                setAutomationPage(1);
              },
            }}
            variant="filtered"
          />
        ) : null}
        {visibleAutomations.length > 0 ? (
          <>
            <AutomationTable
              items={paginatedAutomations}
              pending={pending}
              t={t}
              onDelete={(item) => setConfirmDelete({ kind: "automation", id: item.id, name: item.name })}
              onEdit={editAutomation}
              onOpen={openAutomation}
              onRun={setRunConfirmation}
              onToggle={toggleAutomation}
            />
            <ResourcePagination
              page={currentAutomationPage}
              pageCount={automationPageCount}
              total={visibleAutomations.length}
              pageSize={automationPageSize}
              onPageChange={setAutomationPage}
              onPageSizeChange={(pageSize) => {
                setAutomationPageSize(pageSize);
                setAutomationPage(1);
              }}
            />
          </>
        ) : null}
      </section>
      <ResourceModal
        isOpen={automationOpen}
        onOpenChange={(isOpen) => (isOpen ? setAutomationOpen(true) : closeAutomationEditor())}
        title={
          editingAutomationId
            ? zh
              ? `编辑${actionLabels[actionType]}`
              : `Edit ${actionLabels[actionType]}`
            : actionLabels[actionType]
        }
        description={
          actionType === "renew_certificate"
            ? zh
              ? "按设定周期检查证书续期窗口。"
              : "Check whether the certificate is due for renewal on a schedule."
            : actionType === "upload_ssl"
              ? zh
                ? "证书更新后会自动上传至云证书平台。"
                : "Automatically upload new versions to Certificate Management."
              : zh
                ? "证书更新后会自动上传并更新所选 ALB 监听器。"
                : "Automatically upload new versions and update the selected ALB listeners."
        }
        headerIcon={<RotateCw size={20} />}
        size="wide"
      >
        <Form className="drawer-form" onSubmit={createAutomation}>
          <div className="field-grid">
            <div className="field field-wide">
              <Label htmlFor="automation-name">{zh ? "任务名称" : "Task name"}</Label>
              <Input
                id="automation-name"
                value={taskName}
                onChange={(e) => setTaskName(e.target.value)}
                placeholder="production-certificate-sync"
              />
            </div>
            <div className="field">
              <Label htmlFor="automation-certificate">{zh ? "证书" : "Certificate"}</Label>
              <Select
                id="automation-certificate"
                selectedKey={certificateId || null}
                onSelectionChange={(key) => setCertificateId(String(key))}
                placeholder={zh ? "选择证书" : "Select certificate"}
              >
                <Select.Trigger>
                  <Select.Value />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {certificates.map((item) => (
                      <ListBox.Item
                        id={item.id}
                        key={item.id}
                        isDisabled={actionType === "renew_certificate" && item.validationMode === "manual"}
                      >
                        {item.name}
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="automation-interval">
                {actionType === "renew_certificate"
                  ? zh
                    ? "检查周期"
                    : "Check interval"
                  : zh
                    ? "同步周期"
                    : "Sync interval"}
              </Label>
              <Select
                id="automation-interval"
                selectedKey={intervalMinutes}
                onSelectionChange={(key) => setIntervalMinutes(String(key))}
              >
                <Select.Trigger>
                  <Select.Value />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="60">{zh ? "每小时" : "Hourly"}</ListBox.Item>
                    <ListBox.Item id="360">{zh ? "每 6 小时" : "Every 6 hours"}</ListBox.Item>
                    <ListBox.Item id="720">{zh ? "每 12 小时" : "Every 12 hours"}</ListBox.Item>
                    <ListBox.Item id="1440">{zh ? "每天" : "Daily"}</ListBox.Item>
                    <ListBox.Item id="10080">{zh ? "每周" : "Weekly"}</ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
              <span className="field-help">
                {actionType === "renew_certificate"
                  ? zh
                    ? "到达续期窗口才会发起签发；未到窗口时仅记录本次检查。"
                    : "Issue only within the renewal window. Earlier checks are logged."
                  : zh
                    ? "会校验当前证书版本并同步云证书或 ALB 配置；证书更新时仍会立即触发。"
                    : "Check and sync the current version on a schedule and whenever a new version is issued."}
              </span>
            </div>
            {actionType === "upload_ssl" ? (
              <div className="field field-wide">
                <Label htmlFor="upload-credential">{zh ? "阿里云凭证" : "Aliyun credential"}</Label>
                <Select
                  id="upload-credential"
                  selectedKey={uploadCredentialID || null}
                  onSelectionChange={(key) => setUploadCredentialID(String(key))}
                  placeholder={zh ? "选择用于上传的阿里云凭证" : "Select an upload credential"}
                >
                  <Select.Trigger>
                    <Select.Value />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {credentials.map((item) => (
                        <ListBox.Item id={item.id} key={item.id}>
                          {item.name} ({item.credentialHint})
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>
            ) : null}
            {actionType === "deploy_alb" ? (
              <>
                {editingAutomationId ? (
                  <div className="field field-wide">
                    <span className="field-label">{zh ? "已配置 ALB 目标" : "Existing ALB targets"}</span>
                    <div
                      className="target-picker"
                      role="group"
                      aria-label={zh ? "选择 ALB 目标" : "Select ALB targets"}
                    >
                      {targets.map((target) => (
                        <Checkbox
                          className="target-option"
                          isSelected={selectedTargetIDs.includes(target.id)}
                          key={target.id}
                          onChange={(isSelected) =>
                            setSelectedTargetIDs((current) =>
                              isSelected ? [...current, target.id] : current.filter((id) => id !== target.id),
                            )
                          }
                        >
                          <Checkbox.Content>
                            <Checkbox.Control>
                              <Checkbox.Indicator />
                            </Checkbox.Control>
                            <span>
                              {target.name}
                              <small>
                                {target.regionId} · {target.listenerProtocol}
                              </small>
                            </span>
                          </Checkbox.Content>
                        </Checkbox>
                      ))}
                    </div>
                    <span className="field-help">
                      {zh
                        ? "编辑时只能关联已有目标，避免修改被其他任务复用的监听器配置。"
                        : "Select existing targets when editing to preserve listeners used by other tasks."}
                    </span>
                  </div>
                ) : (
                  <>
                    {targets.length > 0 ? (
                      <div className="field field-wide">
                        <Checkbox
                          isSelected={useExistingTargets}
                          onChange={(selected) => {
                            setUseExistingTargets(selected);
                            setSelectedTargetIDs([]);
                          }}
                        >
                          <Checkbox.Content>
                            <Checkbox.Control>
                              <Checkbox.Indicator />
                            </Checkbox.Control>
                            <span>
                              {zh ? "使用已配置的 ALB 目标" : "Use existing ALB targets"}
                              <small>
                                {zh
                                  ? "不使用时，以下配置会直接创建或复用对应监听器目标。"
                                  : "Otherwise, create or reuse the listener below."}
                              </small>
                            </span>
                          </Checkbox.Content>
                        </Checkbox>
                      </div>
                    ) : null}
                    {useExistingTargets ? (
                      <div className="field field-wide">
                        <span className="field-label">{zh ? "已配置 ALB 目标" : "Existing ALB targets"}</span>
                        <div
                          className="target-picker"
                          role="group"
                          aria-label={zh ? "选择 ALB 目标" : "Select ALB targets"}
                        >
                          {targets.map((target) => (
                            <Checkbox
                              className="target-option"
                              isSelected={selectedTargetIDs.includes(target.id)}
                              key={target.id}
                              onChange={(isSelected) =>
                                setSelectedTargetIDs((current) =>
                                  isSelected
                                    ? [...current, target.id]
                                    : current.filter((id) => id !== target.id),
                                )
                              }
                            >
                              <Checkbox.Content>
                                <Checkbox.Control>
                                  <Checkbox.Indicator />
                                </Checkbox.Control>
                                <span>
                                  {target.name}
                                  <small>
                                    {target.regionId} · {target.listenerProtocol}
                                  </small>
                                </span>
                              </Checkbox.Content>
                            </Checkbox>
                          ))}
                        </div>
                      </div>
                    ) : (
                      <>
                        <div className="field">
                          <Label htmlFor="automation-alb-credential">
                            {zh ? "云凭证" : "Cloud credential"}
                          </Label>
                          <Select
                            id="automation-alb-credential"
                            selectedKey={credentialId || null}
                            onSelectionChange={(key) => handleCredentialChange(String(key))}
                            placeholder={zh ? "选择阿里云凭证" : "Select Aliyun credential"}
                          >
                            <Select.Trigger>
                              <Select.Value />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                {credentials.map((item) => (
                                  <ListBox.Item id={item.id} key={item.id}>
                                    {item.name} ({item.credentialHint})
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        </div>
                        <div className="field">
                          <Label htmlFor="automation-alb-region">{zh ? "地域" : "Region"}</Label>
                          <Select
                            id="automation-alb-region"
                            selectedKey={regionId || null}
                            onSelectionChange={(key) => handleRegionChange(String(key))}
                            isDisabled={!regions.length}
                            placeholder={
                              credentialId
                                ? zh
                                  ? "选择地域"
                                  : "Select region"
                                : zh
                                  ? "请先选择云凭证"
                                  : "Select a credential first"
                            }
                          >
                            <Select.Trigger>
                              <Select.Value />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                {regions.map((item) => (
                                  <ListBox.Item id={item.id} key={item.id}>
                                    {item.name} ({item.id})
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        </div>
                        <div className="field">
                          <Label htmlFor="automation-alb-load-balancer">ALB</Label>
                          <Select
                            id="automation-alb-load-balancer"
                            selectedKey={loadBalancerId || null}
                            onSelectionChange={(key) => handleLoadBalancerChange(String(key))}
                            isDisabled={!loadBalancers.length}
                            placeholder={
                              regionId
                                ? zh
                                  ? "选择 ALB"
                                  : "Select ALB"
                                : zh
                                  ? "请先选择地域"
                                  : "Select a region first"
                            }
                          >
                            <Select.Trigger>
                              <Select.Value />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                {loadBalancers.map((item) => (
                                  <ListBox.Item id={item.id} key={item.id}>
                                    {item.name || item.id} · {item.status}
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        </div>
                        <div className="field">
                          <Label htmlFor="automation-alb-listener">
                            HTTPS / QUIC {zh ? "监听器" : "HTTPS / QUIC listener"}
                          </Label>
                          <Select
                            id="automation-alb-listener"
                            selectedKey={listenerId || null}
                            onSelectionChange={(key) => setListenerId(String(key))}
                            isDisabled={!listeners.length}
                            placeholder={
                              loadBalancerId
                                ? zh
                                  ? "选择监听器"
                                  : "Select listener"
                                : zh
                                  ? "请先选择 ALB"
                                  : "Select an ALB first"
                            }
                          >
                            <Select.Trigger>
                              <Select.Value />
                            </Select.Trigger>
                            <Select.Popover>
                              <ListBox>
                                {listeners.map((item) => (
                                  <ListBox.Item
                                    id={item.id}
                                    isDisabled={!["HTTPS", "QUIC"].includes(item.protocol)}
                                    key={item.id}
                                  >
                                    {item.protocol}:{item.port} · {item.description || item.id}
                                  </ListBox.Item>
                                ))}
                              </ListBox>
                            </Select.Popover>
                          </Select>
                        </div>
                        <p className="field-help field-wide">
                          {zh ? "地域读取需要" : "Listing regions requires"} <code>alb:DescribeRegions</code>
                          {zh
                            ? "；保存时会验证监听器，并自动创建或复用该监听器目标。"
                            : ". Saving verifies the listener and creates or reuses its target."}
                        </p>
                      </>
                    )}
                  </>
                )}
              </>
            ) : null}
            <div className="field field-wide">
              <Checkbox isSelected={taskEnabled} onChange={setTaskEnabled}>
                <Checkbox.Content>
                  <Checkbox.Control>
                    <Checkbox.Indicator />
                  </Checkbox.Control>
                  <span>
                    {zh ? "启用此任务" : "Enable task"}
                    <small>
                      {zh
                        ? "暂停后不会触发新运行，已在执行的任务会继续完成。"
                        : "Pausing stops new runs. Active runs continue."}
                    </small>
                  </span>
                </Checkbox.Content>
              </Checkbox>
            </div>
          </div>
          {error ? (
            <Alert status="danger" className="form-error" role="alert">
              <Alert.Content>{error}</Alert.Content>
            </Alert>
          ) : null}
          <div className="form-actions">
            <ModalCancelButton onPress={closeAutomationEditor} />
            <Button type="submit" variant="primary" isDisabled={pending}>
              <RotateCw size={16} />
              {pending ? (zh ? "正在保存" : "Saving…") : zh ? "保存任务" : "Save task"}
            </Button>
          </div>
        </Form>
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(automationDetail)}
        onOpenChange={(isOpen) => !isOpen && closeAutomationDetail()}
        title={automationDetail?.name ?? (zh ? "自动化任务详情" : "Task details")}
        description={
          zh
            ? "查看任务配置、最近状态和执行影响范围"
            : "Review configuration, recent status and affected resources"
        }
        headerIcon={<RotateCw size={20} />}
      >
        {automationDetail ? (
          <div className="resource-detail">
            <dl className="resource-details">
              <div>
                <dt>{zh ? "证书" : "Certificate"}</dt>
                <dd>{automationDetail.certificateName}</dd>
              </div>
              <div>
                <dt>{zh ? "动作" : "Action"}</dt>
                <dd>{actionLabels[automationDetail.actionType]}</dd>
              </div>
              <div>
                <dt>{zh ? "周期" : "Interval"}</dt>
                <dd>
                  {automationDetail.actionType === "renew_certificate"
                    ? formatInterval(automationDetail.intervalMinutes, locale)
                    : zh
                      ? `每 ${formatInterval(automationDetail.intervalMinutes, locale)} 同步（证书更新时立即触发）`
                      : `Sync every ${formatInterval(automationDetail.intervalMinutes, locale)} and after issuance`}
                </dd>
              </div>
              <div>
                <dt>{zh ? "状态" : "Status"}</dt>
                <dd>
                  <StatusTag status={automationDetail.lastStatus} />
                </dd>
              </div>
              <div>
                <dt>{zh ? "任务状态" : "Task status"}</dt>
                <dd>
                  <StatusTag status={automationDetail.enabled ? "active" : "disabled"} />
                </dd>
              </div>
              <div>
                <dt>
                  {automationDetail.actionType === "renew_certificate"
                    ? zh
                      ? "下次检查"
                      : "Next check"
                    : zh
                      ? "下次同步"
                      : "Next sync"}
                </dt>
                <dd>{formatDateTime(automationDetail.nextRunAt, locale)}</dd>
              </div>
              <div>
                <dt>{zh ? "目标数量" : "Target count"}</dt>
                <dd>{automationDetail.targetCount}</dd>
              </div>
              {automationDetail.lastError ? (
                <div className="certificate-detail-wide">
                  <dt>{zh ? "最近错误" : "Latest error"}</dt>
                  <dd className="table-error">
                    {translateErrorCode(automationDetail.lastErrorCode, automationDetail.lastError, t)}
                  </dd>
                </div>
              ) : null}
            </dl>
            <div className="automation-run-history">
              <div className="automation-run-history-heading">
                <strong>{zh ? "最近运行" : "Recent runs"}</strong>
                <span>
                  {loadedRunsAutomationID === automationDetail.id
                    ? zh
                      ? `${automationRuns.length} 条`
                      : `${automationRuns.length}`
                    : zh
                      ? "正在加载"
                      : "Loading…"}
                </span>
              </div>
              {automationRuns.length === 0 && loadedRunsAutomationID === automationDetail.id ? (
                <p>{zh ? "暂无运行记录。" : "No runs yet."}</p>
              ) : null}
              {loadedRunsAutomationID === automationDetail.id
                ? automationRuns.map((run) => (
                    <div className="automation-run-item" key={run.id}>
                      <div>
                        <strong>
                          {run.triggerType === "manual"
                            ? zh
                              ? "手动执行"
                              : "Manual"
                            : run.triggerType === "scheduler"
                              ? zh
                                ? "定时检查"
                                : "Scheduled"
                              : zh
                                ? "证书更新"
                                : "Certificate update"}
                        </strong>
                        <span>{formatDateTime(run.createdAt, locale)}</span>
                      </div>
                      <div>
                        <span>
                          {run.succeededJobs}/{run.totalJobs} {zh ? "完成" : "complete"}
                        </span>
                        <StatusTag status={run.status === "partial_failed" ? "failed" : run.status} />
                      </div>
                      {run.lastError ? (
                        <small className="table-error">
                          {translateErrorCode(run.lastErrorCode, run.lastError, t)}
                        </small>
                      ) : null}
                    </div>
                  ))
                : null}
            </div>
            <div className="resource-detail-actions">
              <Button variant="secondary" onPress={() => editAutomation(automationDetail)}>
                {zh ? "编辑" : "Edit"}
              </Button>
              <Button
                variant="primary"
                isDisabled={!automationDetail.enabled}
                onPress={() => {
                  setRunConfirmation(automationDetail);
                  closeAutomationDetail();
                }}
              >
                {zh ? "立即执行" : "Run now"}
              </Button>
              <Button
                variant="danger"
                onPress={() =>
                  setConfirmDelete({
                    kind: "automation",
                    id: automationDetail.id,
                    name: automationDetail.name,
                  })
                }
              >
                {zh ? "删除" : "Delete"}
              </Button>
            </div>
          </div>
        ) : null}
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(albPermissionError)}
        onOpenChange={(isOpen) => !isOpen && dismissALBPermissionError()}
        size="standard"
        title={zh ? "缺少阿里云 ALB 权限" : "Missing ALB permissions"}
        description={
          zh
            ? "CertFlow 无法继续读取或更新该云凭证下的 ALB 资源。"
            : "CertFlow cannot read or update ALB resources with this credential."
        }
        headerIcon={<AlertTriangle size={20} />}
        footer={
          <div className="form-actions">
            <Button variant="primary" onPress={dismissALBPermissionError}>
              {zh ? "我已了解" : "Got it"}
            </Button>
          </div>
        }
      >
        {albPermissionError ? (
          <div className="resource-detail">
            <dl className="resource-details">
              <div>
                <dt>{zh ? "当前操作" : "Operation"}</dt>
                <dd>
                  {albOperationLabels[albPermissionError.operation] ??
                    (zh ? "读取 ALB 资源" : "Read ALB resources")}
                </dd>
              </div>
              <div>
                <dt>{zh ? "所需 RAM 权限" : "Required RAM permissions"}</dt>
                <dd>
                  <code>{albPermissionError.permission}</code>
                </dd>
              </div>
            </dl>
            <p className="field-help">
              {zh
                ? "请在阿里云 RAM 中为该 AccessKey 对应的用户或角色授予上述权限。完成 ALB 配置和证书部署还需要："
                : "Grant these permissions to the user or role associated with this AccessKey in Aliyun RAM. ALB configuration and certificate deployment also require the following permissions."}
              <code>alb:DescribeRegions</code>、<code>alb:ListLoadBalancers</code>、
              <code>alb:GetLoadBalancerAttribute</code>、<code>alb:ListListeners</code>、
              <code>alb:GetListenerAttribute</code>、<code>alb:UpdateListenerAttribute</code>。
            </p>
          </div>
        ) : null}
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(runConfirmation)}
        onOpenChange={(isOpen) => !isOpen && setRunConfirmation(null)}
        size="compact"
        title={zh ? "确认立即执行" : "Run task now?"}
        description={
          zh
            ? "任务会立刻进入队列，并可能修改外部云资源。"
            : "This queues the task immediately and may change cloud resources."
        }
        headerIcon={<Play size={20} />}
        footer={
          <div className="form-actions">
            <ModalCancelButton onPress={() => setRunConfirmation(null)} />
            <Button variant="primary" isDisabled={pending} onPress={() => void confirmRun()}>
              <Play size={16} />
              {pending ? (zh ? "正在排队" : "Queuing…") : zh ? "确认执行" : "Confirm run"}
            </Button>
          </div>
        }
      >
        {runConfirmation ? (
          <div className="resource-detail">
            <dl className="resource-details">
              <div>
                <dt>{zh ? "任务" : "Task"}</dt>
                <dd>{runConfirmation.name}</dd>
              </div>
              <div>
                <dt>{zh ? "证书" : "Certificate"}</dt>
                <dd>{runConfirmation.certificateName}</dd>
              </div>
              <div>
                <dt>{zh ? "动作" : "Action"}</dt>
                <dd>{actionLabels[runConfirmation.actionType]}</dd>
              </div>
              <div>
                <dt>{zh ? "触发方式" : "Trigger"}</dt>
                <dd>
                  {runConfirmation.actionType === "renew_certificate"
                    ? zh
                      ? `本次手动触发，计划周期 ${formatInterval(runConfirmation.intervalMinutes, locale)}`
                      : `Manual run, scheduled every ${formatInterval(runConfirmation.intervalMinutes, locale)}`
                    : zh
                      ? "本次手动触发"
                      : "Manual run"}
                </dd>
              </div>
              {runConfirmation.actionType === "upload_ssl" ? (
                <div className="certificate-detail-wide">
                  <dt>{zh ? "影响" : "Impact"}</dt>
                  <dd>
                    {zh
                      ? "将向阿里云 SSL 证书管理上传该证书。"
                      : "The certificate will be uploaded to Aliyun Certificate Management."}
                  </dd>
                </div>
              ) : null}
              {runConfirmation.actionType === "deploy_alb" ? (
                <div className="certificate-detail-wide">
                  <dt>{zh ? "影响" : "Impact"}</dt>
                  <dd>
                    {zh
                      ? `将更新 ${runConfirmation.targetCount} 个已选 HTTPS 或 QUIC 监听器关联的证书。`
                      : `Update the certificate on ${runConfirmation.targetCount} selected HTTPS or QUIC listeners.`}
                  </dd>
                </div>
              ) : null}
              {runConfirmation.actionType === "renew_certificate" ? (
                <div className="certificate-detail-wide">
                  <dt>{zh ? "影响" : "Impact"}</dt>
                  <dd>
                    {zh
                      ? "将检查续期窗口；如需签发，会向 ACME 服务发起域名验证与证书签发。"
                      : "Check the renewal window and request ACME domain validation and issuance if due."}
                  </dd>
                </div>
              ) : null}
            </dl>
            {error ? (
              <Alert status="danger" className="form-error" role="alert"><Alert.Content>
                {error}
              </Alert.Content></Alert>
            ) : null}
          </div>
        ) : null}
      </ResourceModal>
      <ResourceModal
        isOpen={Boolean(confirmDelete)}
        onOpenChange={(isOpen) => !isOpen && setConfirmDelete(null)}
        size="compact"
        title={zh ? "确认删除" : "Confirm deletion"}
        description={
          zh ? "删除后将无法继续用于新的自动化配置。" : "Deleted resources cannot be used in new automations."
        }
        headerIcon={<Trash2 size={20} />}
        footer={
          <div className="form-actions">
            <ModalCancelButton onPress={() => setConfirmDelete(null)} />
            <Button variant="danger" isDisabled={pending} onPress={() => void deleteResource()}>
              {pending ? (zh ? "正在删除" : "Deleting…") : zh ? "确认删除" : "Delete"}
            </Button>
          </div>
        }
      >
        {confirmDelete ? (
          <p>
            {zh
              ? `确定删除“${confirmDelete.name}”吗？仍被引用的资源无法删除。`
              : `Delete “${confirmDelete.name}”? Resources still in use cannot be deleted.`}
          </p>
        ) : null}
      </ResourceModal>
    </div>
  );
}

function AutomationTable({
  items,
  onRun,
  onOpen,
  onEdit,
  onDelete,
  onToggle,
  pending,
  t,
}: {
  items: AutomationTask[];
  onRun: (item: AutomationTask) => void;
  onOpen: (item: AutomationTask) => void;
  onEdit: (item: AutomationTask) => void;
  onDelete: (item: AutomationTask) => void;
  onToggle: (item: AutomationTask) => void;
  pending: boolean;
  t: ReturnType<typeof useLocale>["t"];
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const actionLabels = taskLabels(zh);
  return (
    <Table className="table-pinned-columns">
      <Table.ScrollContainer>
        <Table.Content aria-label={zh ? "自动化任务" : "Automation tasks"} className="min-w-[1260px]">
          <Table.Header>
            <Table.Column isRowHeader>{zh ? "名称" : "Name"}</Table.Column>
            <Table.Column>{zh ? "证书" : "Certificate"}</Table.Column>
            <Table.Column>{zh ? "动作" : "Action"}</Table.Column>
            <Table.Column>{zh ? "执行周期" : "Run interval"}</Table.Column>
            <Table.Column>{zh ? "下次执行" : "Next run"}</Table.Column>
            <Table.Column>{zh ? "最近执行" : "Last run"}</Table.Column>
            <Table.Column>{zh ? "任务状态" : "Task status"}</Table.Column>
            <Table.Column>{zh ? "状态" : "Status"}</Table.Column>
            <Table.Column>{zh ? "操作" : "Actions"}</Table.Column>
          </Table.Header>
          <Table.Body>
            {items.map((item) => (
              <Table.Row key={item.id}>
                <Table.Cell>{item.name}</Table.Cell>
                <Table.Cell>{item.certificateName}</Table.Cell>
                <Table.Cell>{actionLabels[item.actionType]}</Table.Cell>
                <Table.Cell>
                  {item.actionType === "renew_certificate"
                    ? zh
                      ? `每 ${formatInterval(item.intervalMinutes, locale)} 检查`
                      : `Check every ${formatInterval(item.intervalMinutes, locale)}`
                    : zh
                      ? `每 ${formatInterval(item.intervalMinutes, locale)} 同步`
                      : `Sync every ${formatInterval(item.intervalMinutes, locale)}`}
                </Table.Cell>
                <Table.Cell>{formatDateTime(item.nextRunAt, locale)}</Table.Cell>
                <Table.Cell>{formatDateTime(item.lastRunAt, locale)}</Table.Cell>
                <Table.Cell>
                  <StatusTag status={item.enabled ? "active" : "disabled"} />
                </Table.Cell>
                <Table.Cell>
                  <div className="table-status-stack">
                    <StatusTag status={item.lastStatus} />
                    {item.lastError ? (
                      <small className="table-error">
                        {translateErrorCode(item.lastErrorCode, item.lastError, t)}
                      </small>
                    ) : null}
                  </div>
                </Table.Cell>
                <Table.Cell>
                  <TableActions
                    actions={[
                      { id: "details", label: zh ? "详情" : "Details", onPress: () => onOpen(item) },
                      {
                        id: "run",
                        label: zh ? "立即执行" : "Run now",
                        onPress: () => onRun(item),
                        isDisabled: pending || !item.enabled,
                      },
                      {
                        id: "toggle",
                        label: item.enabled ? (zh ? "暂停" : "Pause") : zh ? "启用" : "Enable",
                        onPress: () => onToggle(item),
                        isDisabled: pending,
                      },
                      { id: "edit", label: zh ? "编辑" : "Edit", onPress: () => onEdit(item) },
                      {
                        id: "delete",
                        label: zh ? "删除" : "Delete",
                        onPress: () => onDelete(item),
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
  );
}
function formatInterval(minutes: number, locale: string) {
  const [scale, unit] =
    minutes % 10080 === 0
      ? ([10080, "week"] as const)
      : minutes % 1440 === 0
        ? ([1440, "day"] as const)
        : minutes % 60 === 0
          ? ([60, "hour"] as const)
          : ([1, "minute"] as const);
  return new Intl.NumberFormat(locale, { style: "unit", unit, unitDisplay: "long" }).format(minutes / scale);
}
async function readError(response: Response, fallback: string) {
  const body = (await response.json().catch(() => null)) as { message?: string } | null;
  return body?.message ?? fallback;
}

async function readALBError(response: Response, fallback: string): Promise<Error> {
  const body = (await response.json().catch(() => null)) as {
    message?: string;
    requiredPermission?: string;
    operation?: string;
  } | null;
  const message = body?.message ?? fallback;
  if (body?.requiredPermission)
    return new ALBPermissionError(message, body.requiredPermission, body.operation ?? "");
  return new Error(message);
}
