"use client";

import { useEffect, useState } from "react";
import { Button } from "@heroui/react";
import { Mail, Save, Send } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";
import { apiRequest } from "@/lib/api-client";
import { ApiError } from "@/lib/api-error";

type SMTPSettings = {
  host: string;
  port: number;
  username: string;
  password: string;
  auth: boolean;
  encryptType: "STARTTLS" | "SSL" | "NONE";
  encryptPort: number;
  fromEmail: string;
  fromName: string;
};
const emptySettings: SMTPSettings = {
  host: "",
  port: 465,
  username: "",
  password: "",
  auth: true,
  encryptType: "SSL",
  encryptPort: 465,
  fromEmail: "",
  fromName: "CertFlow",
};

export default function SettingsPage() {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const [settings, setSettings] = useState<SMTPSettings>(emptySettings);
  const [loaded, setLoaded] = useState(false);
  const [pending, setPending] = useState<"save" | "test" | null>(null);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    apiRequest<{ settings?: SMTPSettings }>("/api/settings/smtp", { signal: controller.signal })
      .then(({ settings }) => {
        if (controller.signal.aborted) return;
        if (settings) setSettings({ ...emptySettings, ...settings });
        setLoaded(true);
      })
      .catch((reason) => {
        if (!controller.signal.aborted) setError(reason instanceof ApiError ? reason.message : "load");
      });
    return () => controller.abort();
  }, []);
  function update<K extends keyof SMTPSettings>(key: K, value: SMTPSettings[K]) {
    setSettings((current) => ({ ...current, [key]: value }));
  }
  function updateEncryption(encryptType: SMTPSettings["encryptType"]) {
    setSettings((current) => {
      const shouldUseStartTLSPort = encryptType === "STARTTLS" && current.encryptPort === 465;
      const shouldUseSSLPort = encryptType === "SSL" && current.encryptPort === 587;
      const encryptPort = shouldUseStartTLSPort ? 587 : shouldUseSSLPort ? 465 : current.encryptPort;
      return {
        ...current,
        encryptType,
        encryptPort,
        port: current.port === current.encryptPort ? encryptPort : current.port,
      };
    });
  }
  async function submit(action: "save" | "test") {
    if (pending) return;
    setPending(action);
    setError("");
    setMessage("");
    try {
      if (action === "save") {
        await apiRequest("/api/settings/smtp", { method: "PUT", body: settings });
        setSettings((current) => ({ ...current, password: "" }));
        setMessage(zh ? "SMTP 设置已保存。" : "SMTP settings saved.");
      } else {
        await apiRequest("/api/settings/smtp/test", { method: "POST" });
        setMessage(
          zh ? "测试邮件已发送到当前管理员邮箱。" : "Test message sent to your administrator email.",
        );
      }
    } catch (reason) {
      setError(
        reason instanceof ApiError
          ? reason.message
          : zh
            ? "操作失败，请稍后重试。"
            : "Request failed. Please try again.",
      );
    } finally {
      setPending(null);
    }
  }
  if (!loaded)
    return error ? (
      <div role="alert" className="form-error">
        {error === "load" ? (zh ? "无法读取邮件设置。" : "Unable to load mail settings.") : error}
      </div>
    ) : (
      <div role="status">{zh ? "正在加载设置…" : "Loading settings…"}</div>
    );
  return (
    <form
      className="flow-panel flow-stack settings-form"
      onSubmit={(event) => {
        event.preventDefault();
        void submit("save");
      }}
    >
      <h2>
        <Mail size={17} />
        {zh ? "SMTP 发件邮箱" : "Outgoing mail (SMTP)"}
      </h2>
      <p>
        {zh
          ? "密码加密保存，读取时不会回显。测试邮件使用已保存的设置。"
          : "Passwords are encrypted and never displayed. Test emails use saved settings."}
      </p>
      <div className="field-grid">
        <label className="field">
          <span>{zh ? "SMTP 主机" : "SMTP host"}</span>
          <input
            value={settings.host}
            onChange={(event) => update("host", event.target.value)}
            required
            placeholder="smtp.feishu.cn"
          />
        </label>
        <label className="field">
          <span>{zh ? "连接端口" : "Connection port"}</span>
          <input
            value={settings.port}
            onChange={(event) => update("port", Number(event.target.value))}
            type="number"
            min="1"
            max="65535"
            required
          />
        </label>
        <label className="field">
          <span>{zh ? "用户名" : "Username"}</span>
          <input
            value={settings.username}
            onChange={(event) => update("username", event.target.value)}
            autoComplete="username"
            required={settings.auth}
          />
        </label>
        <label className="field">
          <span>{zh ? "密码" : "Password"}</span>
          <input
            value={settings.password}
            onChange={(event) => update("password", event.target.value)}
            type="password"
            autoComplete="new-password"
            placeholder={zh ? "留空保留已保存的密码" : "Leave blank to keep saved password"}
          />
        </label>
        <label className="field">
          <span>{zh ? "发件邮箱（可选）" : "Sender email (optional)"}</span>
          <input
            value={settings.fromEmail}
            onChange={(event) => update("fromEmail", event.target.value)}
            type="email"
            placeholder={zh ? "默认使用用户名" : "Defaults to username"}
          />
        </label>
        <label className="field">
          <span>{zh ? "发件人名称" : "Sender name"}</span>
          <input value={settings.fromName} onChange={(event) => update("fromName", event.target.value)} />
        </label>
        <label className="field">
          <span>{zh ? "加密类型" : "Encryption"}</span>
          <select
            value={settings.encryptType}
            onChange={(event) => updateEncryption(event.target.value as SMTPSettings["encryptType"])}
          >
            <option value="SSL">{zh ? "SSL（隐式 TLS）" : "SSL (implicit TLS)"}</option>
            <option value="STARTTLS">STARTTLS</option>
            <option value="NONE">{zh ? "无加密" : "None"}</option>
          </select>
        </label>
        <label className="field">
          <span>{zh ? "加密端口" : "Encryption port"}</span>
          <input
            value={settings.encryptPort}
            onChange={(event) => update("encryptPort", Number(event.target.value))}
            type="number"
            min="1"
            max="65535"
            required
          />
        </label>
        <label className="field field-wide">
          <span className="checkbox-field">
            <input
              checked={settings.auth}
              onChange={(event) => update("auth", event.target.checked)}
              type="checkbox"
            />{" "}
            {zh ? "启用 SMTP AUTH" : "Enable SMTP AUTH"}
          </span>
        </label>
      </div>
      {message ? (
        <div className="auth-message" role="status">
          {message}
        </div>
      ) : null}
      {error ? (
        <div className="form-error" role="alert">
          {error}
        </div>
      ) : null}
      <div className="form-actions">
        <Button type="button" variant="secondary" onPress={() => void submit("test")} isDisabled={!!pending}>
          <Send size={16} />
          {pending === "test" ? (zh ? "发送中…" : "Sending…") : zh ? "测试发信" : "Send test email"}
        </Button>
        <Button type="submit" variant="primary" isDisabled={!!pending}>
          <Save size={16} />
          {pending === "save" ? (zh ? "保存中…" : "Saving…") : zh ? "保存设置" : "Save settings"}
        </Button>
      </div>
    </form>
  );
}
