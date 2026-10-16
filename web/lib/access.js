"use client";

import { createContext, useContext } from "react";

export const PERM_KEY = "harbor_map_perms";

export const AccessContext = createContext({ username: "", permissions: [] });

export function useAccess() {
  return useContext(AccessContext);
}

export function allows(permissions, ...ids) {
  if (!Array.isArray(permissions)) return false;
  return ids.some((id) => permissions.includes(id));
}

const PAGES = [
  { href: "/overview", perm: "overview" },
  { href: "/assets", perm: "assets" },
  { href: "/images", perm: "images" },
  { href: "/shodan", perm: "shodan" },
  { href: "/fofa", perm: "fofa" },
  { href: "/collect", perm: "collect" },
  { href: "/sync", any: ["sync", "sync.manage"] },
  { href: "/sync/logs", perm: "logs" },
  { href: "/audit", perm: "audit" },
];

export function firstHref(permissions) {
  for (const item of PAGES) {
    const ok = item.any ? allows(permissions, ...item.any) : allows(permissions, item.perm);
    if (ok) return item.href;
  }
  if (allows(permissions, "apikey", "users")) return "/settings";
  return "";
}

export function pathAllowed(pathname, permissions) {
  if (pathname === "/sync/queue" || pathname.startsWith("/sync/queue/")) return allows(permissions, "assets");
  if (pathname.startsWith("/assets")) return allows(permissions, "assets");
  if (pathname.startsWith("/images")) return allows(permissions, "images");
  if (pathname.startsWith("/import")) return allows(permissions, "import");
  if (pathname === "/settings") return allows(permissions, "apikey", "users");
  const page = PAGES.find((item) => item.href === pathname);
  if (!page) return false;
  return page.any ? allows(permissions, ...page.any) : allows(permissions, page.perm);
}
