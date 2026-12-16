"use client";

import {
  Form,
  Input,
  Kbd,
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Pagination,
  ProgressBar,
  Spinner,
} from "@heroui/react";
import Link from "@/components/ui/app-link";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useRef, useTransition } from "react";
import {
  ArrowLeft,
  ArrowUpRight,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  FileKey2,
  Globe,
  History,
  Plus,
  RefreshCw,
  RotateCw,
  Search,
  TriangleAlert,
} from "lucide-react";
import { useLocale, type TranslationKey } from "@/components/providers/locale-provider";
import { translateErrorCode } from "@/lib/error-message";
import { formatDate, formatDateTime } from "@/lib/presentation";
import type { WorkspaceSnapshot, WorkspaceCertificate, WorkspaceSite } from "@/lib/api";
import { SiteCheckPanel, checkLabel } from "./site-check";
import { LifecycleButton } from "./lifecycle";
import controls from "./controls.module.css";
import styles from "./workspace.module.css";

const day = 86400000;
function remaining(c: WorkspaceCertificate, now: number, zh: boolean) {
  if (!c.notAfter) return zh ? "暂无有效期" : "No validity dates";
  const days = Math.ceil((Date.parse(c.notAfter) - now) / day);
  return days <= 0 ? (zh ? "已过期" : "Expired") : zh ? `剩余 ${days} 天` : `${days} days left`;
}
function useWorkspaceUrl() {
  const params = useSearchParams();
  function href(changes: Record<string, string>) {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(changes)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    return next.size ? "/workspace?" + next : "/workspace";
  }
  return { params, href };
}

function SearchBox() {
  const { params, href } = useWorkspaceUrl();
  const { locale } = useLocale();
  const label = locale === "en" ? "Search certificates or sites" : "搜索证书或网站";
  const input = useRef<HTMLInputElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const router = useRouter();
  const [pending, start] = useTransition();
  const query = params.get("q") || "";
  useEffect(() => {
    function shortcut(event: KeyboardEvent) {
      if (
        event.key !== "/" ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        document.querySelector('[role="dialog"]') ||
        (event.target instanceof HTMLElement && event.target.closest("input,textarea,[contenteditable]"))
      )
        return;
      if (!input.current?.offsetWidth) return;
      event.preventDefault();
      input.current.focus();
      input.current.select();
    }
    window.addEventListener("keydown", shortcut);
    return () => {
      clearTimeout(timer.current);
      window.removeEventListener("keydown", shortcut);
    };
  }, []);
  useEffect(() => {
    if (input.current && document.activeElement !== input.current) input.current.value = query;
  }, [query]);
  function search() {
    clearTimeout(timer.current);
    const q = input.current?.value || "";
    start(() => router.replace(href({ q, page: "", selected: "", site: "" }), { scroll: false }));
  }
  return (
    <Form
      className={styles.search}
      role="search"
      onSubmit={(event) => {
        event.preventDefault();
        search();
      }}
    >
      <Search size={17} />
      <Input
        type="search"
        ref={input}
        aria-label={label}
        placeholder={label}
        defaultValue={query}
        onChange={(event) => {
          clearTimeout(timer.current);
          if (!(event.nativeEvent as InputEvent).isComposing) timer.current = setTimeout(search, 300);
        }}
        onCompositionEnd={() => {
          clearTimeout(timer.current);
          timer.current = setTimeout(search, 300);
        }}
      />
      {pending ? <Spinner size="sm" /> : <Kbd>/</Kbd>}
    </Form>
  );
}

export function Workspace({ snapshot, admin }: { snapshot: WorkspaceSnapshot | null; admin: boolean }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const { params, href } = useWorkspaceUrl();
  const router = useRouter();
  const [pending, start] = useTransition();
  const selected = params.get("selected");
  const filter = params.get("filter") || "all";
  const mine = params.get("scope") === "mine";
  const reset = { selected: "", page: "", site: "" };
  const clear = href({ ...reset, filter: "", q: "" });
  const title = zh ? "证书托管" : "Certificate workspace";
  if (!snapshot)
    return (
      <Alert status="danger" className={styles.empty} role="alert">
        <Alert.Content>
          <h1>{title}</h1>
          <p>{zh ? "暂时无法读取证书，请重试。" : "Unable to load certificates."}</p>
          <Button variant="ghost" onPress={() => router.refresh()}>
            {zh ? "重试" : "Retry"}
          </Button>{" "}
          · <Link href="/certificates">{zh ? "旧版证书列表" : "Classic certificates"}</Link>
        </Alert.Content>
      </Alert>
    );
  const { data, counts, page, pageSize } = snapshot;
  const now = Date.parse(snapshot.asOf);
  const current = selected ? data.find((c) => c.id === selected) : data[0];
  const tabs = [
    ["all", zh ? "全部" : "All"],
    ["attention", zh ? "需处理" : "Attention"],
    ["expiring", zh ? "30 天内" : "≤ 30 days"],
  ] as const;
  const pages = Math.ceil(counts[filter as keyof typeof counts] / pageSize);
  const back = href({ selected: "", site: "", page: String(page) });
  return (
    <div className={styles.workspace} data-detail={!!selected}>
      <div className={styles.heading}>
        <h1>{title}</h1>
        <div className={styles.actions}>
          {admin && (
            <Link href={href({ ...reset, scope: mine ? "" : "mine" })}>
              {mine ? (zh ? "查看全部用户" : "All owners") : zh ? "只看我的" : "My certificates"}
            </Link>
          )}
          <Link href={current ? "/certificates?selected=" + current.id + "&mode=view" : "/dashboard"}>
            {zh ? "返回旧版" : "Classic"}
          </Link>
          <Button
            variant="ghost"
            isDisabled={pending}

            aria-label={zh ? "刷新工作台" : "Refresh workspace"}
            onPress={() => start(() => router.refresh())}
          >
            <RotateCw size={17} />
          </Button>
          <Link href="/workspace/takeover">{zh ? "接管证书" : "Take over"}</Link>
          <Link className={styles.primary} href="/workspace/new">
            <Plus size={17} />
            {zh ? "申请证书" : "New certificate"}
          </Link>
        </div>
      </div>
      <div className={styles.grid}>
        <Card className={styles.library} aria-label={zh ? "证书列表" : "Certificate list"}>
          <SearchBox />
          <nav className={styles.tabs} aria-label={zh ? "筛选证书" : "Filter certificates"}>
            {tabs.map(([key, label]) => (
              <Link
                prefetch={false}
                key={key}
                aria-current={filter === key ? "page" : undefined}
                href={href({ ...reset, filter: key })}
              >
                {label} <span>{counts[key]}</span>
              </Link>
            ))}
          </nav>
          <div className={styles.list}>
            {data.map((c) => (
              <Link
                prefetch={false}
                key={c.id}
                className={styles.choice}
                aria-current={c.id === current?.id ? "true" : undefined}
                href={href({ selected: c.id, site: "", page: String(page) })}
              >
                <span className={styles.symbol}>
                  <FileKey2 size={18} />
                </span>
                <span>
                  <b>{c.name}</b>
                  <small>
                    {c.sites.length} {zh ? "个网站" : "sites"} ·{" "}
                    {c.attention ? <em>{zh ? "需处理" : "Needs attention"}</em> : remaining(c, now, zh)}
                  </small>
                </span>
                {c.attention ? (
                  <TriangleAlert className={styles.warn} size={17} />
                ) : c.id === current?.id ? (
                  <ChevronRight size={17} />
                ) : null}
              </Link>
            ))}
            {!data.length && (
              <EmptyState className={styles.empty}>
                {filter === "all" && !params.get("q") ? (
                  <Link href="/workspace/new">
                    {zh ? "申请第一张证书" : "Request your first certificate"}
                  </Link>
                ) : (
                  <>
                    <p>{zh ? "没有匹配的证书或网站" : "No matching certificates or sites"}</p>
                    <Link href={clear}>{zh ? "清除筛选" : "Clear filters"}</Link>
                  </>
                )}
              </EmptyState>
            )}
          </div>
          {pages > 1 && (
            <Pagination className={styles.pages} aria-label={zh ? "证书分页" : "Certificate pages"}>
              {page > 1 ? (
                <Link
                  aria-label={zh ? "上一页" : "Previous"}
                  href={href({ ...reset, page: String(page - 1) })}
                >
                  <ChevronLeft size={17} />
                </Link>
              ) : (
                <span />
              )}
              <Pagination.Summary>
                {page} / {pages}
              </Pagination.Summary>
              {page < pages ? (
                <Link aria-label={zh ? "下一页" : "Next"} href={href({ ...reset, page: String(page + 1) })}>
                  <ChevronRight size={17} />
                </Link>
              ) : (
                <span />
              )}
            </Pagination>
          )}
          <Link
            href={mine ? "/workspace/activity?scope=mine" : "/workspace/activity"}
            className={styles.history}
          >
            <History size={16} />
            {zh ? "查看所有活动" : "All activity"}
          </Link>
        </Card>
        <section className={styles.detail} aria-live="polite">
          {selected && (
            <Link className={styles.back} href={back}>
              <ArrowLeft size={16} />
              {zh ? "证书列表" : "Certificate list"}
            </Link>
          )}
          {current ? (
            <Detail key={current.id} cert={current} now={now} />
          ) : (
            <EmptyState className={styles.empty}>
              {selected ? (
                <>
                  <p>{zh ? "当前结果中找不到该证书" : "Certificate unavailable in these results"}</p>
                  <Link href={clear}>{zh ? "查看全部" : "View all"}</Link>
                </>
              ) : zh ? (
                "请选择其他筛选条件"
              ) : (
                "No certificate selected"
              )}
            </EmptyState>
          )}
        </section>
      </div>
    </div>
  );
}

function Detail({ cert: c, now }: { cert: WorkspaceCertificate; now: number }) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const { params, href } = useWorkspaceUrl();
  const end = c.notAfter ? Date.parse(c.notAfter) : 0;
  const begin = c.notBefore ? Date.parse(c.notBefore) : 0;
  const windowStart = end - c.renewBeforeDays * day;
  const legacy = "/certificates?selected=" + c.id + "&mode=view";
  const status = end && end <= now && c.status === "issued" ? "expired" : c.status;
  return (
    <>
      <Card className={styles.cert}>
        <div className={styles.info}>
          <div className={styles.identity}>
            <h2>{c.name}</h2>
            <Chip size="sm" color={status === "issued" ? "success" : "warning"}>
              {t(("status." + status) as TranslationKey)}
            </Chip>
          </div>
          <p className={styles.domains}>
            {[...c.domains, c.keyAlgorithm.toUpperCase().replace("_", " ")].join("　·　")}
          </p>
          {c.lastError && <p className={styles.warn}>{translateErrorCode(c.errorCode, c.lastError, t)}</p>}
          {c.incidentId && (
            <Link href={"/workspace/activity?incidentId=" + c.incidentId}>
              {zh ? "查看自动化告警" : "View automation alert"} →
            </Link>
          )}
          {c.waitingDNS && (
            <Link href={`/certificates/${c.id}/manual-validation`}>
              {zh ? "继续手动 DNS 验证" : "Continue manual DNS verification"} →
            </Link>
          )}
          {end > 0 && begin > 0 && end > begin && (
            <div className={styles.track}>
              <div>
                <b className={c.expiring || end <= now ? styles.warn : styles.ok}>{remaining(c, now, zh)}</b>
                <span>
                  {zh ? "共 " : ""}
                  {Math.ceil((end - begin) / day)} {zh ? "天" : "days total"}
                </span>
              </div>
              <ProgressBar
                aria-label={zh ? "有效期已过比例" : "Validity elapsed"}
                maxValue={end - begin}
                value={Math.max(0, Math.min(now - begin, end - begin))}
              >
                <ProgressBar.Track>
                  <ProgressBar.Fill />
                </ProgressBar.Track>
              </ProgressBar>
              <div>
                <span>
                  {formatDate(c.notBefore, locale)} {zh ? "生效" : "start"}
                </span>
                <span>
                  {formatDate(c.notAfter, locale)} {zh ? "到期" : "expiry"}
                </span>
              </div>
            </div>
          )}
        </div>
        <div className={styles.policy}>
          <RefreshCw size={19} />
          <div>
            <b>
              {c.nextCheck
                ? zh
                  ? "自动续期已开启"
                  : "Automatic renewal on"
                : zh
                  ? "未开启自动续期"
                  : "Automatic renewal off"}
              {c.advancedRenewal && (zh ? " · 高级策略" : " · Advanced policy")}
            </b>
            {c.nextCheck && (
              <small>
                {end > 0 && (
                  <>
                    {windowStart <= now
                      ? zh
                        ? "已进入续期窗口"
                        : "In renewal window"
                      : formatDate(new Date(windowStart).toISOString(), locale) +
                        (zh ? " 进入续期窗口" : " window opens")}{" "}
                    ·{" "}
                  </>
                )}
                {zh ? "下次计划检查 " : "Next scheduled check "}
                {formatDateTime(c.nextCheck, locale)}
              </small>
            )}
          </div>
          <div className={controls.tools}>
            {c.validationMode === "auto" && <LifecycleButton cert={c} action="enable" />}
            {c.nextCheck && <LifecycleButton cert={c} action="disable" />}
            <Link href={legacy}>
              {zh ? "证书管理" : "Manage"}
              <ArrowUpRight size={15} />
            </Link>
          </div>
        </div>
      </Card>
      <Card className={styles.sites}>
        <div className={styles.sitesTitle}>
          <h2>
            {zh ? "关联网站" : "Linked sites"} <span>{c.sites.length}</span>
          </h2>
          <div className={controls.tools}>
            <LifecycleButton cert={c} action="attach" />
            <Link href="/sites">
              {zh ? "管理网站" : "Manage sites"}
              <ArrowUpRight size={15} />
            </Link>
          </div>
        </div>
        {!c.sites.length && (
          <EmptyState className={styles.empty}>
            <p>{zh ? "尚未关联网站" : "No sites linked"}</p>
          </EmptyState>
        )}
        {c.sites.map((s) => (
          <Site
            key={s.id}
            cert={c}
            site={s}
            open={params.get("site") === s.id}
            href={href({ selected: c.id, site: params.get("site") === s.id ? "" : s.id })}
          />
        ))}
      </Card>
      <div className={styles.links}>
        <Link href={"/workspace/activity?certificateId=" + c.id}>
          {zh ? "证书活动" : "Certificate activity"}
        </Link>
        {c.notAfter && (
          <Link href={"/workspace/edges?certificate=" + c.id}>
            {zh ? "CDN / OSS 部署" : "CDN / OSS deployment"}
          </Link>
        )}
        <Link href={"/workspace/panels?certificate=" + c.id}>
          {zh ? "1Panel 接管计划" : "1Panel website plans"}
        </Link>
        {c.notAfter && <LifecycleButton cert={c} action="rollback" />}
        <Link href={legacy + "&section=versions"}>{zh ? "版本与回滚" : "Versions and rollback"}</Link>
        <Link href="/automations">{zh ? "高级策略" : "Advanced policies"}</Link>
      </div>
    </>
  );
}

function Site({
  cert,
  site: s,
  open,
  href,
}: {
  cert: WorkspaceCertificate;
  site: WorkspaceSite;
  open: boolean;
  href: string;
}) {
  const { locale, t } = useLocale();
  const zh = locale === "zh-CN";
  const sync =
    (
      {
        succeeded: zh ? "已部署" : "Deployed",
        failed: zh ? "同步失败" : "Sync failed",
        queued: zh ? "排队中" : "Queued",
        running: zh ? "同步中" : "Syncing",
      } as Record<string, string>
    )[s.syncStatus] ?? (zh ? "待同步" : "Pending");
  const check = checkLabel(s.verification, zh);
  const problem =
    s.syncStatus === "failed" ||
    ["mismatch", "unavailable", "partial", "invalid", "incomplete", "stale"].includes(s.verification);
  const source = s.advanced
    ? s.direct
      ? zh
        ? "直绑及高级策略"
        : "Direct and advanced"
      : zh
        ? "高级策略"
        : "Advanced policy"
    : zh
      ? "直接关联"
      : "Direct";
  return (
    <div className={styles.site}>
      <Link href={href} prefetch={false} scroll={false} aria-expanded={open} className={styles.row}>
        <Globe size={19} />
        <div>
          <b>{s.name}</b>
          <small>
            {s.hostname || s.listener} · {source} ·{" "}
            {s.paused
              ? zh
                ? "已暂停"
                : "Paused"
              : s.autoDeploy
                ? zh
                  ? "自动"
                  : "Auto"
                : zh
                  ? "手动"
                  : "Manual"}
          </small>
        </div>
        <span className={problem ? styles.warn : undefined}>
          {sync} · {check}
        </span>
        <ChevronDown size={16} />
      </Link>
      {open && (
        <div className={styles.evidence}>
          <p>
            ALB · {s.region} · {s.listener}
          </p>
          <p>
            {zh ? "最近部署" : "Last deployment"}　{formatDateTime(s.deployedAt, locale, "—")}　
            {zh ? "部署版本到期" : "Installed expiry"}　{formatDate(s.installedUntil, locale)}
          </p>
          {!s.check && (
            <p>
              HTTPS　{check}　{formatDateTime(s.checkedAt, locale, "")}
            </p>
          )}
          <SiteCheckPanel cert={cert} site={s} />
          {s.syncStatus === "failed" && (
            <p className={styles.warn}>{translateErrorCode(s.errorCode, s.lastError || sync, t)}</p>
          )}
          <div className={controls.tools}>
            {cert.notAfter && !s.paused && <LifecycleButton cert={cert} site={s} action="sync" />}
            {(s.autoDeploy || s.paused) && (
              <LifecycleButton cert={cert} site={s} action={s.paused ? "resume" : "pause"} />
            )}
            <LifecycleButton cert={cert} site={s} action="detach" />
            <Link href={`/workspace/activity?certificateId=${cert.id}&targetId=${s.id}`}>
              {zh ? "网站活动" : "Site activity"}
            </Link>
          </div>
        </div>
      )}
    </div>
  );
}
