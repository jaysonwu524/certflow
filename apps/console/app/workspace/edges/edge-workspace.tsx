"use client";

import { useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Card,
  Chip,
  Checkbox,
  EmptyState,
  Form,
  Input,
  Label,
  ListBox,
  Spinner,
  Switch,
  TextField,
} from "@heroui/react";
import { ArrowLeft, Globe, RotateCw } from "lucide-react";
import Link from "@/components/ui/app-link";
import { SelectField } from "@/components/ui/select-field";
import { ResourceModal, ModalCancelButton } from "@/components/ui/resource-modal";
import { Expandable } from "@/components/ui/expandable";
import { useLocale } from "@/components/providers/locale-provider";
import type { CheckLayer } from "@/lib/api";
import { apiRequest } from "@/lib/api-client";
import { coversHost } from "@/lib/certificate-domains";
import { formatDate, formatDateTime } from "@/lib/presentation";
import { Layer } from "../site-check";
import s from "../controls.module.css";
import w from "../workspace.module.css";

type Choice = { id: string; name: string };
type Binding = { id: string; kind: string; status: string; expiry: string };
type Plan = {
  checked: string | null;
  stale: boolean;
  current: boolean;
  history: { id: string; asset: string; updated: string }[];
  id: string;
  certificate: string;
  name: string;
  fingerprint: string;
  until: string;
  account: string;
  product: string;
  region?: string;
  bucket?: string;
  host: string;
  follow: boolean;
  baseline: Binding;
  observed: Binding | null;
  desired: string;
  state: "preview" | "queued" | "checking" | "active" | "review" | "cancelled";
  reason: string;
  expires: string;
  updated: string;
  busy: boolean;
  sample: CheckLayer | null;
  request: string;
};
type Snapshot = { certificates: (Choice & { domains: string[] })[]; plans: Plan[] };
const endpoint = "/api/edges";
const inProgress = (p: Plan) => p.state === "queued" || p.state === "checking";
function post(body: unknown) {
  return apiRequest<Plan>(endpoint, { method: "POST", body });
}
function choices(items: Choice[]) {
  return items.map(({ id, name }) => (
    <ListBox.Item key={id} id={id} textValue={name}>
      {name}
      <ListBox.ItemIndicator />
    </ListBox.Item>
  ));
}

export function EdgeWorkspace({ accounts, unavailable }: { accounts: Choice[]; unavailable: boolean }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const router = useRouter();
  const selected = useSearchParams().get("certificate") ?? "";
  const [credential, setCredential] = useState(accounts.length === 1 ? accounts[0].id : "");
  const [certificate, setCertificate] = useState(selected);
  const [product, setProduct] = useState("cdn");
  const oss = product === "oss";
  const [region, setRegion] = useState("");
  const [bucket, setBucket] = useState("");
  const [domains, setDomains] = useState<string[]>();
  const [acknowledged, setAcknowledged] = useState(false);
  const [value, setValue] = useState("");
  const [follow, setFollow] = useState(false);
  const [dialog, setDialog] = useState<Plan>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ["edge-plans"],
    gcTime: 0,
    queryFn: ({ signal }) => apiRequest<Snapshot>(endpoint, { signal }),
    refetchInterval: (query) => (query.state.data?.plans.some(inProgress) ? 4000 : 30000),
  });
  const certs = data?.certificates ?? [];
  const cert =
    certs.find((c) => c.id === certificate) || (!certificate && certs.length === 1 ? certs[0] : undefined);
  const host = value.trim().toLowerCase().replace(/\.$/, "");
  const covered = cert && host && !host.includes("*") && coversHost(cert.domains, host);
  const plans = data?.plans ?? [];
  const live = plans.filter((p) => p.state !== "cancelled");
  const stopped = plans.filter((p) => p.state === "cancelled");
  const preview = dialog?.state === "preview";
  const firstInstall = preview && dialog.product === "oss" && dialog.baseline.kind === "none";
  const location = oss ? { region: region.trim(), bucket: bucket.trim() } : {};
  const ready = covered && credential && !unavailable && !isError && (!oss || domains?.includes(host));

  function clearTarget() {
    setDomains(undefined);
    setValue("");
    setError("");
  }
  async function loadDomains() {
    if (pending) return;
    clearTarget();
    setPending(true);
    try {
      const result = await apiRequest<{ domains: string[] }>(endpoint, {
        method: "POST",
        body: { action: "domains", product, credential, ...location },
      });
      setDomains(result.domains);
    } catch (e) {
      setError(
        e instanceof Error ? e.message : zh ? "读取自定义域名失败。" : "Could not load custom domains.",
      );
    } finally {
      setPending(false);
    }
  }

  async function act(action: "preview" | "confirm" | "cancel" | "check", item?: Plan) {
    if (pending) return;
    setError("");
    setPending(true);
    try {
      if (action === "preview") {
        setAcknowledged(false);
        setDialog(
          await post({ action, certificate: cert?.id, credential, product, host, follow, ...location }),
        );
      } else {
        await post({ action, id: item?.id, acknowledgeFirstInstall: firstInstall && acknowledged });
        setDialog(undefined);
        if (action === "confirm") setValue("");
        await refetch();
      }
    } catch (e) {
      setError(
        e instanceof Error ? e.message : zh ? "操作失败，请重试。" : "Operation failed. Please retry.",
      );
    } finally {
      setPending(false);
    }
  }

  function record(p: Plan) {
    return (
      <PlanRow
        key={p.id}
        plan={p}
        pending={pending}
        onStop={() => {
          setError("");
          setDialog(p);
        }}
        onCheck={() => void act("check", p)}
      />
    );
  }
  const warning = error && (
    <Alert status="danger" role="alert">
      <Alert.Content>{error}</Alert.Content>
    </Alert>
  );
  function close() {
    if (!pending) {
      setError("");
      setDialog(undefined);
    }
  }

  return (
    <div className={w.workspace}>
      <div className={w.heading}>
        <h1>{zh ? "阿里云证书部署" : "Aliyun certificate deployment"}</h1>
        <div className={w.actions}>
          <Link href={selected ? "/workspace?selected=" + encodeURIComponent(selected) : "/workspace"}>
            <ArrowLeft size={16} />
            {zh ? "证书托管" : "Workspace"}
          </Link>
          <Button
            variant="ghost"
            isDisabled={pending || isFetching}
            onPress={() => {
              router.refresh();
              void refetch();
            }}
          >
            <RotateCw size={16} />
            {zh ? "刷新计划" : "Refresh plans"}
          </Button>
        </div>
      </div>
      {(isError || unavailable) && (
        <Alert status="warning" role="alert">
          <Alert.Content>
            {zh ? "无法读取全部配置，请刷新后重试。" : "Some settings are unavailable. Refresh to try again."}
          </Alert.Content>
        </Alert>
      )}
      {!data && isFetching && <Spinner />}
      {data && (
        <div className={s.layout}>
          <div className={s.stack}>
            <Form
              className={s.stack}
              onSubmit={(event) => {
                event.preventDefault();
                if (ready) void act("preview");
              }}
            >
              <Card className={s.panel}>
                <h2>{zh ? "配置部署目标" : "Deployment target"}</h2>
                <div className={s.pair}>
                  <SelectField
                    label={zh ? "阿里云账户" : "Aliyun account"}
                    value={credential}
                    onChange={(key) => {
                      setCredential(key);
                      clearTarget();
                    }}
                    isDisabled={!accounts.length || pending}
                    placeholder={zh ? "选择云凭证" : "Select credential"}
                  >
                    {choices(accounts)}
                  </SelectField>
                  <SelectField
                    label={zh ? "云产品" : "Product"}
                    value={product}
                    onChange={(key) => {
                      setProduct(key);
                      clearTarget();
                    }}
                    isDisabled={pending}
                  >
                    {choices([
                      { id: "cdn", name: "CDN" },
                      { id: "dcdn", name: "DCDN" },
                      { id: "oss", name: "OSS" },
                    ])}
                  </SelectField>
                </div>
                {!accounts.length && (
                  <Link href="/cloud-credentials">
                    {zh ? "添加并验证阿里云凭证" : "Add and verify an Aliyun account"} →
                  </Link>
                )}
                <SelectField
                  label={zh ? "托管证书" : "Managed certificate"}
                  value={cert?.id ?? ""}
                  onChange={setCertificate}
                  isDisabled={pending || !certs.length}
                  placeholder={zh ? "选择本人已签发证书" : "Select your issued certificate"}
                >
                  {choices(certs)}
                </SelectField>
                {!certs.length && (
                  <Link href="/workspace/new">{zh ? "申请证书" : "Request a certificate"} →</Link>
                )}
                {cert && (
                  <small>
                    {zh ? "覆盖域名" : "Covered names"} · {cert.domains.join(" · ")}
                  </small>
                )}
                {oss ? (
                  <>
                    <div className={s.pair}>
                      <TextField
                        isRequired
                        isDisabled={pending}
                        className="w-full"
                        value={region}
                        onChange={(v) => {
                          setRegion(v);
                          clearTarget();
                        }}
                      >
                        <Label>{zh ? "Bucket 地域 ID" : "Bucket region ID"}</Label>
                        <Input
                          placeholder="cn-shanghai"
                          autoCapitalize="none"
                          autoComplete="off"
                          spellCheck={false}
                        />
                      </TextField>
                      <TextField
                        isRequired
                        isDisabled={pending}
                        className="w-full"
                        value={bucket}
                        onChange={(v) => {
                          setBucket(v);
                          clearTarget();
                        }}
                      >
                        <Label>{zh ? "Bucket 名称" : "Bucket name"}</Label>
                        <Input
                          placeholder="demo-assets"
                          autoCapitalize="none"
                          autoComplete="off"
                          spellCheck={false}
                        />
                      </TextField>
                    </div>
                    <Button
                      type="button"
                      variant="secondary"
                      isDisabled={pending || !credential || unavailable || !region.trim() || !bucket.trim()}
                      onPress={() => void loadDomains()}
                    >
                      <RotateCw size={16} />
                      {zh ? "读取自定义域名" : "Load custom domains"}
                    </Button>
                    {domains?.length ? (
                      <SelectField
                        label={zh ? "OSS 自定义域名" : "OSS custom domain"}
                        value={value}
                        onChange={setValue}
                        isDisabled={pending}
                        placeholder={zh ? "选择已绑定的域名" : "Choose a mapped domain"}
                      >
                        {choices(domains.map((name) => ({ id: name, name })))}
                      </SelectField>
                    ) : domains ? (
                      <Alert status="warning">
                        <Alert.Content>
                          {zh
                            ? "未找到可部署的域名。请检查 Bucket 的域名绑定、启用状态及证书来源。"
                            : "No eligible domains. Check the bucket mappings, status and certificate source."}
                        </Alert.Content>
                      </Alert>
                    ) : (
                      <small>
                        {zh
                          ? "只读取此 Bucket 已绑定的自定义域名。地域 ID 无需加 oss- 前缀。"
                          : "Only existing mappings on this bucket are read. Omit the oss- prefix from the region ID."}
                      </small>
                    )}
                  </>
                ) : (
                  <TextField isRequired isDisabled={pending} className="w-full">
                    <Label>{zh ? "加速域名" : "Acceleration domain"}</Label>
                    <Input
                      placeholder="static.example.com"
                      value={value}
                      onChange={(e) => setValue(e.target.value)}
                      autoCapitalize="none"
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </TextField>
                )}
                {cert && host && !covered && (
                  <small className={w.warn}>
                    {zh
                      ? "请选择证书覆盖的具体域名。"
                      : "Enter a specific hostname covered by this certificate."}
                  </small>
                )}
                <Switch isSelected={follow} onChange={setFollow} isDisabled={pending}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    {zh ? "续期后自动部署新版本" : "Deploy new versions after renewal"}
                  </Switch.Content>
                </Switch>
                <small>
                  {follow
                    ? zh
                      ? "检测到人工换证时会暂停，等待重新核对。"
                      : "An external certificate change will pause the plan for review."
                    : zh
                      ? "仅部署本次确认的版本。"
                      : "Deploy the confirmed version once."}
                </small>
                {!dialog && warning}
                <Button type="submit" variant="primary" isDisabled={pending || !ready}>
                  {pending && !dialog && !!host ? <Spinner size="sm" /> : <Globe size={16} />}
                  {zh ? "预览变更" : "Preview changes"}
                </Button>
              </Card>
            </Form>
            <Card className={s.panel}>
              <h2>
                {zh ? "部署计划" : "Deployment plans"} · {live.length}
              </h2>
              {live.length === 0 && (
                <EmptyState>
                  <p>{zh ? "暂无进行中的部署" : "No active deployments"}</p>
                </EmptyState>
              )}
              {live.map(record)}
              {stopped.length > 0 && (
                <Expandable title={(zh ? "已停止" : "Stopped") + " · " + stopped.length}>
                  {stopped.map(record)}
                </Expandable>
              )}
            </Card>
          </div>
          <Card className={s.panel}>
            <h2>{zh ? "部署范围" : "Deployment scope"}</h2>
            <p>
              {oss
                ? zh
                  ? "为已启用的 OSS 自定义域名首次配置证书，或更换已有的杭州 CAS 证书。请先在 OSS 完成域名绑定。无需修改 DNS。"
                  : "Install a first certificate or replace a Hangzhou CAS certificate on an enabled OSS domain. Map the domain in OSS first. DNS stays unchanged."
                : zh
                  ? "每次更新一个已启用 HTTPS 的加速域名。仅支持杭州证书中心，不修改 DNS 或 ALB 源站。"
                  : "Update one HTTPS-enabled domain using Hangzhou CAS. DNS and ALB origins stay unchanged."}
            </p>
            <div className={s.line}>
              <div>
                <b>{zh ? "预览只读" : "Read-only preview"}</b>
                <small>
                  {zh
                    ? "确认后才会复用或上传证书，并按证书 ID 更新所选域名。"
                    : "Only after confirmation will CertFlow reuse or upload the certificate and apply its ID."}
                </small>
              </div>
            </div>
            <div className={s.line}>
              <div>
                <b>{zh ? "分开核对两项结果" : "Two separate results"}</b>
                <small>
                  {zh
                    ? "云端回读确认配置。公网 HTTPS 仅代表本次解析到的地址样本。"
                    : "Cloud readback confirms configuration. Public HTTPS only covers the current DNS sample."}
                </small>
              </div>
            </div>
          </Card>
        </div>
      )}
      {dialog && (
        <ResourceModal
          isOpen
          title={
            preview
              ? zh
                ? "确认部署变更"
                : "Confirm deployment"
              : zh
                ? "停止部署计划"
                : "Stop deployment plan"
          }
          onOpenChange={(open) => {
            if (!open) close();
          }}
          footer={
            <>
              <ModalCancelButton onPress={close} />
              <Button
                variant={preview ? "primary" : "danger"}
                isDisabled={pending || (firstInstall && !acknowledged)}
                onPress={() => void act(preview ? "confirm" : "cancel", dialog)}
              >
                {preview ? (zh ? "确认部署" : "Deploy") : zh ? "确认停止" : "Confirm stop"}
              </Button>
            </>
          }
        >
          <div className={s.dialog}>
            <b>
              {dialog.product.toUpperCase()} · {dialog.host}
            </b>
            <p>
              {zh ? "云账号" : "Cloud account"} · {dialog.account}
            </p>
            {dialog.bucket && (
              <p>
                Bucket · {dialog.bucket} · {dialog.region}
              </p>
            )}
            {preview ? (
              <>
                <p>
                  {firstInstall
                    ? zh
                      ? "尚未配置证书，本次为首次部署"
                      : "First installation · no certificate configured"
                    : (zh ? "原证书" : "Current certificate") +
                      " · " +
                      dialog.baseline.kind +
                      " #" +
                      dialog.baseline.id}
                  {dialog.baseline.expiry &&
                    Number.isFinite(Date.parse(dialog.baseline.expiry)) &&
                    " · " + formatDate(dialog.baseline.expiry, locale)}
                </p>
                <p>
                  {zh ? "目标证书" : "New certificate"} · {dialog.name} · {formatDate(dialog.until, locale)}{" "}
                  {zh ? "到期" : "expiry"}
                </p>
                <small>SHA-256 · {dialog.fingerprint}</small>
                <Alert status="warning">
                  <Alert.Content>
                    {dialog.follow
                      ? zh
                        ? "本次切换后，续期的新版本也会自动部署到该域名。"
                        : "Switch now and automatically deploy renewed versions."
                      : zh
                        ? "将更新此域名的 HTTPS 证书，仅本次生效。"
                        : "This will update the HTTPS certificate once."}
                  </Alert.Content>
                </Alert>
                {firstInstall && (
                  <Checkbox isSelected={acknowledged} onChange={setAcknowledged} isDisabled={pending}>
                    <Checkbox.Content>
                      <Checkbox.Control>
                        <Checkbox.Indicator />
                      </Checkbox.Control>
                      <span>
                        {zh
                          ? "我了解 OSS 首次配置需要强制写入，可能覆盖最后一次核对后他人同时配置的证书。"
                          : "I understand OSS requires a forced first install and may overwrite a certificate added after the final check."}
                      </span>
                    </Checkbox.Content>
                  </Checkbox>
                )}
                <small>
                  {zh ? "预览有效至" : "Preview expires"} {formatDateTime(dialog.expires, locale)}
                </small>
              </>
            ) : (
              <p>
                {zh
                  ? "停止后不会再自动部署或复查。已提交的云端操作无法撤回，现有证书不会被删除或回滚。"
                  : "Stops future delivery and checks. Submitted changes cannot be recalled. No certificate will be deleted or restored."}
              </p>
            )}
            {warning}
          </div>
        </ResourceModal>
      )}
    </div>
  );
}

function PlanRow({
  plan: p,
  onStop,
  onCheck,
  pending,
}: {
  plan: Plan;
  onStop: () => void;
  onCheck: () => void;
  pending: boolean;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const states = zh
    ? {
        queued: "待部署",
        checking: "回读中",
        active: "云端已生效",
        review: "需重新核对",
        cancelled: "已停止",
        preview: "预览",
      }
    : {
        queued: "Queued",
        checking: "Checking",
        active: "Cloud confirmed",
        review: "Review required",
        cancelled: "Stopped",
        preview: "Preview",
      };
  const reasons: Record<string, [string, string]> = {
    account: ["账户或凭证已变化，或无法读取。", "Account or credential changed or unavailable."],
    certificate: [
      "证书版本、有效期或域名覆盖发生变化。",
      "Check certificate version, validity and coverage.",
    ],
    rollback: ["检测到版本回退，未自动切换。", "Version rollback detected. No automatic switch."],
    read: ["无法回读域名证书，请核对权限。", "Cannot read the domain certificate. Check permissions."],
    changed: ["云端绑定有变化，已停止后续切换。", "Cloud binding changed. Further switches stopped."],
    asset: ["无法核对或上传证书中心资产。", "Could not verify or upload the CAS certificate."],
    uncertain: ["更新结果未知，仅回读核对。", "Update uncertain. Only readback will follow."],
    timeout: ["15 分钟内未确认云端生效。", "Cloud update unconfirmed after 15 minutes."],
    provider: ["云端未能启用该证书。", "The provider could not activate the certificate."],
  };
  return (
    <article className={s.line}>
      <div className="min-w-0 w-full">
        <div className={w.heading}>
          <b>
            {p.product.toUpperCase()} · {p.host}
          </b>
          <Chip
            size="sm"
            color={
              p.state === "review" || p.stale || !p.current
                ? "warning"
                : p.state === "active"
                  ? "success"
                  : "default"
            }
          >
            {p.state === "active" && !p.current
              ? zh
                ? "历史版本"
                : "Previous version"
              : p.state === "active" && p.stale
                ? zh
                  ? "待复查"
                  : "Recheck due"
                : states[p.state]}
          </Chip>
        </div>
        {p.bucket && (
          <small>
            Bucket · {p.bucket} · {p.region}
          </small>
        )}
        <p>
          {p.name} · {p.follow ? (zh ? "跟随续期" : "Follow renewals") : zh ? "单次部署" : "One time"}
        </p>
        <small>
          {zh ? "原证书" : "Previous"} {p.baseline.id ? "#" + p.baseline.id : zh ? "未配置" : "None"} ·{" "}
          {zh ? "目标" : "Target"} {p.desired ? "#" + p.desired : "—"} · {zh ? "云端回读" : "Observed"}{" "}
          {p.observed ? (p.observed.id ? "#" + p.observed.id : zh ? "未配置" : "None") : "—"}
        </small>
        <small>
          {formatDateTime(p.updated, locale)} · {zh ? "云账号" : "Account"} {p.account}
        </small>
        {p.reason && p.state !== "cancelled" && <p className={w.warn}>{reasons[p.reason]?.[zh ? 0 : 1]}</p>}
        {p.state === "review" && (
          <small>
            {zh
              ? "核对云端现状后，停止此计划并重新预览。"
              : "Check the current binding, stop this plan and preview again."}
          </small>
        )}
        {p.sample && (
          <div className={s.evidence}>
            <small>
              {zh ? "上次抽查" : "Last sample"} · {formatDateTime(p.checked, locale)}
              {p.stale && <b className={w.warn}> · {zh ? "证据已过期" : "Stale evidence"}</b>}
            </small>
            <Layer label={zh ? "公网 HTTPS" : "Public HTTPS"} layer={p.sample} />
          </div>
        )}
        {p.history.length > 0 && (
          <Expandable title={zh ? "此前部署的版本" : "Previous deployments"}>
            {p.history.map((v) => (
              <small key={v.id}>
                {formatDateTime(v.updated, locale)} · CAS #{v.asset} · {v.id.slice(0, 8)}
              </small>
            ))}
          </Expandable>
        )}
        {p.state === "active" && !p.current && (
          <small>
            {zh
              ? "工作台当前版本已变更。请停止旧计划，重新预览后再部署。"
              : "The managed version has changed. Stop the old plan and preview again."}
          </small>
        )}
        {p.state !== "cancelled" && (
          <div className={s.tools}>
            {p.state === "active" && p.current && (
              <Button size="sm" variant="secondary" isDisabled={pending} onPress={onCheck}>
                {zh ? "重新验证" : "Recheck"}
              </Button>
            )}
            <Button size="sm" variant="ghost" isDisabled={pending || p.busy} onPress={onStop}>
              {zh ? "停止计划" : "Stop plan"}
            </Button>
          </div>
        )}
      </div>
    </article>
  );
}
