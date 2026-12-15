"use client";

import { Link } from "@heroui/react";
import NextLink from "next/link";
import type { ComponentProps } from "react";

type Props = Omit<ComponentProps<typeof Link>, "render" | "href"> & {
  href: string;
  title?: string;
  prefetch?: boolean;
  scroll?: boolean;
};

export default function AppLink({ href, prefetch, scroll, title, ...props }: Props) {
  return (
    <Link
      {...props}
      href={href}
      render={(anchor, state) =>
        state.isDisabled ? (
          <span {...(anchor as ComponentProps<"span">)} />
        ) : (
          <NextLink
            {...(anchor as ComponentProps<"a">)}
            title={title}
            href={href}
            prefetch={prefetch}
            scroll={scroll}
          />
        )
      }
    />
  );
}
