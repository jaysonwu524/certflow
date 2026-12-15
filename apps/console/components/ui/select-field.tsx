"use client";

import { Label, ListBox, Select } from "@heroui/react";
import type { ReactNode } from "react";

type Props = {
  label?: ReactNode;
  "aria-label"?: string;
  children: ReactNode;
  placeholder?: string;
  value?: string;
  defaultValue?: string;
  name?: string;
  isDisabled?: boolean;
  isRequired?: boolean;
  onChange?: (value: string) => void;
};

export function SelectField({ label, children, value, onChange, ...props }: Props) {
  return (
    <Select
      {...props}
      fullWidth
      value={value === "" ? null : value}
      onChange={(key) => onChange?.(key == null ? "" : String(key))}
    >
      {label && <Label>{label}</Label>}
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox>{children}</ListBox>
      </Select.Popover>
    </Select>
  );
}
