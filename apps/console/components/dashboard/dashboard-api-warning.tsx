"use client";

import { Alert } from "@heroui/react";
import { AlertTriangle } from "lucide-react";
import { useLocale } from "@/components/providers/locale-provider";

export function DashboardAPIWarning() {
  const { t } = useLocale();
  return <Alert status="warning" className="api-warning"><Alert.Content><AlertTriangle size={17} /> {t("dashboard.apiUnavailable")}</Alert.Content></Alert>;
}
