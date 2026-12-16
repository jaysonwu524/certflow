"use client";

import { SelectField } from "@/components/ui/select-field";
import { useEffect, useState } from "react";
import { Button, Alert, Form, Input, TextField, Label, ListBox, Switch, Spinner } from "@heroui/react";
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
      <Alert status="danger" role="alert" className="form-error">
        <Alert.Content>
          {error === "load" ? (zh ? "无法读取邮件设置。" : "Unable to load mail settings.") : error}
        </Alert.Content>
      </Alert>
    ) : (
      <div role="status">
        <Spinner size="sm" />
        {zh ? "正在加载设置…" : "Loading settings…"}
      </div>
    );
  return (
    <Form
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
        <TextField className="field" isRequired>
          <Label>{zh ? "SMTP 主机" : "SMTP host"}</Label>
          <Input
            value={settings.host}
            onChange={(event) => update("host", event.target.value)}

            placeholder="smtp.feishu.cn"
          />
        </TextField>
        <div className="field">
          <Label htmlFor="smtp-port">{zh ? "连接端口" : "Connection port"}</Label>
          <Input
            id="smtp-port"
            value={settings.port}
            onChange={(event) => update("port", Number(event.target.value))}
            type="number"
            min="1"
            max="65535"
            required
          />
        </div>
        <TextField className="field" isRequired={settings.auth} autoComplete="username">
          <Label>{zh ? "用户名" : "Username"}</Label>
          <Input value={settings.username} onChange={(event) => update("username", event.target.value)} />
        </TextField>
        <TextField className="field" type="password" autoComplete="new-password">
          <Label>{zh ? "密码" : "Password"}</Label>
          <Input
            value={settings.password}
            onChange={(event) => update("password", event.target.value)}

            placeholder={zh ? "留空保留已保存的密码" : "Leave blank to keep saved password"}
          />
        </TextField>
        <TextField className="field" type="email">
          <Label>{zh ? "发件邮箱（可选）" : "Sender email (optional)"}</Label>
          <Input
            value={settings.fromEmail}
            onChange={(event) => update("fromEmail", event.target.value)}

            placeholder={zh ? "默认使用用户名" : "Defaults to username"}
          />
        </TextField>
        <TextField className="field">
          <Label>{zh ? "发件人名称" : "Sender name"}</Label>
          <Input value={settings.fromName} onChange={(event) => update("fromName", event.target.value)} />
        </TextField>
        <div className="field">
          <SelectField
            value={settings.encryptType}
            onChange={(value) => updateEncryption(value as SMTPSettings["encryptType"])}
            label={zh ? "加密类型" : "Encryption"}
          >
            <ListBox.Item id="SSL" textValue={zh ? "SSL（隐式 TLS）" : "SSL (implicit TLS)"}>
              {zh ? "SSL（隐式 TLS）" : "SSL (implicit TLS)"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            <ListBox.Item id="STARTTLS" textValue="STARTTLS">
              {"STARTTLS"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
            <ListBox.Item id="NONE" textValue={zh ? "无加密" : "None"}>
              {zh ? "无加密" : "None"}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          </SelectField>
        </div>
        <div className="field">
          <Label htmlFor="smtp-encryption-port">{zh ? "加密端口" : "Encryption port"}</Label>
          <Input
            id="smtp-encryption-port"
            value={settings.encryptPort}
            onChange={(event) => update("encryptPort", Number(event.target.value))}
            type="number"
            min="1"
            max="65535"
            required
          />
        </div>
        <Switch
          className="field-wide"
          isSelected={settings.auth}
          onChange={(checked) => update("auth", checked)}
        >
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>{" "}
            {zh ? "启用 SMTP AUTH" : "Enable SMTP AUTH"}
          </Switch.Content>
        </Switch>
      </div>
      {message ? (
        <Alert status="success" className="auth-message" role="status">
          <Alert.Content>{message}</Alert.Content>
        </Alert>
      ) : null}
      {error ? (
        <Alert status="danger" className="form-error" role="alert">
          <Alert.Content>{error}</Alert.Content>
        </Alert>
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
    </Form>
  );
}
