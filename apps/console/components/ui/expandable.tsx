"use client";

import { Disclosure } from "@heroui/react";
import type { ReactNode } from "react";

export function Expandable({
  title,
  children,
  open = false,
  className,
}: {
  title: ReactNode;
  children: ReactNode;
  open?: boolean;
  className?: string;
}) {
  return (
    <Disclosure className={className} defaultExpanded={open}>
      <Disclosure.Heading>
        <Disclosure.Trigger>
          <span>{title}</span>
          <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body>{children}</Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  );
}
