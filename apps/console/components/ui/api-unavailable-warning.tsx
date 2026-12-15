"use client";

import { Alert } from "@heroui/react";
import { useLocale } from "@/components/providers/locale-provider";

export function ApiUnavailableWarning() {
  const { t } = useLocale();
  return <Alert status="warning" className="api-warning"><Alert.Content>{t("common.apiUnavailable")}</Alert.Content></Alert>;
}
