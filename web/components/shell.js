"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { USER_KEY, api, clearSession, token } from "../lib/api";
import { AccessContext, PERM_KEY, allows, firstHref, pathAllowed } from "../lib/access";
import Dock from "./dock";

const GROUPS = [
  {
    label: "工作台",
    items: [
      { href: "/overview", label: "总览", icon: "overview", perm: "overview" },
      {
        label: "资产",
        icon: "assets",
        perm: "assets",
        children: [
          { href: "/assets", label: "Harbor" },
          { href: "/assets/nexus", label: "Nexus" },
        ],
      },
      {
        label: "制品库",
        icon: "images",
        perm: "images",
        children: [
          { href: "/images", label: "Harbor" },
          { href: "/images/nexus", label: "Nexus" },
        ],
      },
      { href: "/shodan", label: "Shodan", icon: "shodan", perm: "shodan" },
      { href: "/fofa", label: "FOFA", icon: "fofa", perm: "fofa" },
      { href: "/collect", label: "采集", icon: "collect", perm: "collect" },
      {
        label: "同步",
        icon: "records",
        children: [
          { href: "/sync", label: "同步记录", any: ["sync", "sync.manage"] },
          { href: "/sync/queue", label: "确认队列", perm: "assets" },
          { href: "/sync/logs", label: "同步日志", perm: "logs" },
        ],
      },
      { href: "/audit", label: "审计", icon: "audit", perm: "audit" },
    ],
  },
  {
    label: "配置",
    items: [{ href: "/settings", label: "设置", icon: "settings", any: ["apikey", "users"] }],
  },
];

function childAllowed(child, permissions) {
  if (child.any) return allows(permissions, ...child.any);
  if (child.perm) return allows(permissions, child.perm);
  return true;
}

function itemAllowed(item, permissions) {
  if (item.children) {
    const visible = item.children.some((child) => childAllowed(child, permissions));
    if (!visible) return false;
    if (item.any) return allows(permissions, ...item.any);
    if (item.perm) return allows(permissions, item.perm);
    return true;
  }
  if (item.any) return allows(permissions, ...item.any);
  return allows(permissions, item.perm);
}

function Icon({ name }) {
  const props = {
    viewBox: "0 0 24 24",
    width: 16,
    height: 16,
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.8,
    strokeLinecap: "round",
    strokeLinejoin: "round",
    "aria-hidden": true,
  };
  if (name === "overview") {
    return (
      <svg {...props}>
        <rect x="3.5" y="3.5" width="7" height="7" rx="1.5" />
        <rect x="13.5" y="3.5" width="7" height="7" rx="1.5" />
        <rect x="3.5" y="13.5" width="7" height="7" rx="1.5" />
        <rect x="13.5" y="13.5" width="7" height="7" rx="1.5" />
      </svg>
    );
  }
  if (name === "assets") {
    return (
      <svg {...props}>
        <path d="M12 3.5 4.5 7.8v8.4L12 20.5l7.5-4.3V7.8L12 3.5z" />
        <path d="M12 12.2 4.5 7.8M12 12.2l7.5-4.4M12 12.2V20.5" />
      </svg>
    );
  }
  if (name === "collect") {
    return (
      <svg {...props}>
        <path d="M12 4v10" />
        <path d="m8 10 4 4 4-4" />
        <path d="M5 19.5h14" />
      </svg>
    );
  }
  if (name === "csv") {
    return (
      <svg {...props}>
        <path d="M14 3.5H7.5A1.5 1.5 0 0 0 6 5v14a1.5 1.5 0 0 0 1.5 1.5h9A1.5 1.5 0 0 0 18 19V8z" />
        <path d="M14 3.5V8h4.5M8.5 13h7M8.5 16.5h4.5" />
      </svg>
    );
  }
  if (name === "images") {
    return (
      <svg {...props}>
        <path d="M4 8.2 12 4.5l8 3.7v8.6L12 20.5l-8-3.7V8.2z" />
        <path d="M4 8.2 12 12l8-3.8M12 12v8.5" />
      </svg>
    );
  }
  if (name === "shodan") {
    return (
      <svg {...props}>
        <circle cx="12" cy="12" r="8" />
        <path d="M4 12h16M12 4c2.4 2.5 3.6 5.2 3.6 8S14.4 17.5 12 20c-2.4-2.5-3.6-5.2-3.6-8S9.6 6.5 12 4z" />
      </svg>
    );
  }
  if (name === "fofa") {
    return (
      <svg {...props}>
        <circle cx="11" cy="11" r="6" />
        <path d="m20 20-3.8-3.8" />
      </svg>
    );
  }
  if (name === "hunter") {
    return (
      <svg {...props}>
        <circle cx="12" cy="12" r="7.5" />
        <circle cx="12" cy="12" r="2.5" />
        <path d="M12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21" />
      </svg>
    );
  }
  if (name === "records") {
    return (
      <svg {...props}>
        <path d="M8 6h11M8 12h11M8 18h11" />
        <path d="M4.5 6h.01M4.5 12h.01M4.5 18h.01" />
      </svg>
    );
  }
  if (name === "logs") {
    return (
      <svg {...props}>
        <path d="M7 3.5h7l4 4V20a1.5 1.5 0 0 1-1.5 1.5h-9.5A1.5 1.5 0 0 1 5.5 20V5A1.5 1.5 0 0 1 7 3.5z" />
        <path d="M14 3.5V8h4.5M8.5 12.5h7M8.5 16h5" />
      </svg>
    );
  }
  if (name === "audit") {
    return (
      <svg {...props}>
        <path d="M8 3.5h6.2L19 8.2V19.5A1.5 1.5 0 0 1 17.5 21H8A1.5 1.5 0 0 1 6.5 19.5v-14A1.5 1.5 0 0 1 8 3.5z" />
        <path d="M14.2 3.5V8.2H19" />
        <path d="m9.2 13.2 1.8 1.8 3.6-3.8" />
        <path d="M9.2 17.5h5.6" />
      </svg>
    );
  }
  return (
    <svg {...props}>
      <path d="M4 7h16M4 12h16M4 17h16" />
      <circle cx="8" cy="7" r="1.7" fill="currentColor" stroke="none" />
      <circle cx="15" cy="12" r="1.7" fill="currentColor" stroke="none" />
      <circle cx="10" cy="17" r="1.7" fill="currentColor" stroke="none" />
    </svg>
  );
}

function childActive(pathname, href) {
  if (href === "/assets") {
    return pathname === "/assets" || (pathname.startsWith("/assets/") && !pathname.startsWith("/assets/nexus"));
  }
  if (href === "/assets/nexus") return pathname === "/assets/nexus" || (pathname.startsWith("/assets/nexus/") && !pathname.startsWith("/assets/nexus/queue"));
  if (href === "/sync/queue") return pathname === "/sync/queue" || pathname.startsWith("/sync/queue/");
  if (href === "/images") return pathname === "/images";
  if (href === "/images/nexus") return pathname === "/images/nexus" || pathname.startsWith("/images/nexus/");
  return pathname === href;
}

function currentMeta(pathname) {
  if (pathname === "/assets/nexus/queue" || pathname.startsWith("/assets/nexus/queue/")) {
    return ["工作台", "同步", "确认队列"];
  }
  if (pathname.startsWith("/assets")) {
    const nexus = pathname === "/assets/nexus" || pathname.startsWith("/assets/nexus/");
    const trail = ["工作台", "资产", nexus ? "Nexus" : "Harbor"];
    if (pathname !== (nexus ? "/assets/nexus" : "/assets")) trail.push("仓库详情");
    return trail;
  }
  if (pathname.startsWith("/images")) {
    const nexus = pathname === "/images/nexus" || pathname.startsWith("/images/nexus/");
    return ["工作台", "制品库", nexus ? "Nexus" : "Harbor"];
  }
  for (const group of GROUPS) {
    for (const item of group.items) {
      if (item.href && pathname === item.href) return [group.label, item.label];
      if (item.children) {
        for (const child of item.children) {
          if (pathname === child.href) return [group.label, item.label, child.label];
        }
      }
    }
  }
  return ["Harbor", "资产测绘"];
}

export default function Shell({ children }) {
  const router = useRouter();
  const pathname = usePathname();
  const [ready, setReady] = useState(false);
  const [open, setOpen] = useState(false);
  const [user, setUser] = useState("");
  const [permissions, setPermissions] = useState([]);
  const [blocked, setBlocked] = useState("");

  useEffect(() => {
    if (!token()) {
      router.replace("/");
      return undefined;
    }
    let stop = false;
    api("/api/me")
      .then((data) => {
        if (stop) return;
        const perms = data.permissions || [];
        sessionStorage.setItem(USER_KEY, data.username || "");
        sessionStorage.setItem(PERM_KEY, JSON.stringify(perms));
        setUser(data.username || "");
        setPermissions(perms);
        setReady(true);
      })
      .catch((err) => {
        if (stop || err.status === 401) return;
        setBlocked(err.message || "无法读取账号权限");
        setReady(true);
      });
    return () => {
      stop = true;
    };
  }, [router]);

  useEffect(() => {
    setOpen(false);
    const scroller = document.querySelector(".content-body");
    if (scroller) scroller.scrollTop = 0;
  }, [pathname]);

  useEffect(() => {
    function onKey(event) {
      if (event.key === "Escape") setOpen(false);
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  function logout() {
    clearSession();
    router.replace("/");
  }

  const allowed = pathAllowed(pathname, permissions);

  useEffect(() => {
    if (!ready || blocked || allowed) return;
    const dest = firstHref(permissions);
    if (dest && dest !== pathname) router.replace(dest);
  }, [ready, blocked, allowed, permissions, pathname, router]);

  if (!ready) {
    return (
      <main className="login-screen">
        <p>正在进入</p>
      </main>
    );
  }

  if (blocked) {
    return (
      <main className="login-screen">
        <p>{blocked}</p>
      </main>
    );
  }

  const trail = currentMeta(pathname);
  const name = user || "已登录";
  const groups = GROUPS.map((group) => ({
    ...group,
    items: group.items.filter((item) => itemAllowed(item, permissions)).map((item) => (
      item.children ? { ...item, children: item.children.filter((child) => childAllowed(child, permissions)) } : item
    )),
  })).filter((group) => group.items.length > 0);
  const home = allows(permissions, "overview") ? "/overview" : (firstHref(permissions) || "/settings");

  return (
    <AccessContext.Provider value={{ username: user, permissions }}>
    <div className="app-shell">
      {open ? (
        <button type="button" className="backdrop" aria-label="关闭菜单" onClick={() => setOpen(false)} />
      ) : null}
      <aside className={open ? "sidebar open" : "sidebar"}>
        <Link href={home} className="brand">
          <img src="/icon.svg" alt="" width="28" height="28" />
          <strong>Harbor</strong>
        </Link>
        <nav aria-label="主导航">
          {groups.map((group) => (
            <div className="nav-group" key={group.label}>
              <p className="nav-label">{group.label}</p>
              {group.items.map((item) => item.children ? (
                <div className="nav-branch" key={item.label}>
                  <p className="nav-branch-label">
                    <Icon name={item.icon} />
                    <span>{item.label}</span>
                  </p>
                  <div className="nav-sub">
                    {item.children.map((child) => (
                      <Link
                        key={child.href}
                        href={child.href}
                        className={childActive(pathname, child.href) ? "nav-link sub active" : "nav-link sub"}
                        aria-current={childActive(pathname, child.href) ? "page" : undefined}
                      >
                        {child.label}
                      </Link>
                    ))}
                  </div>
                </div>
              ) : (
                <Link
                  key={item.href}
                  href={item.href}
                  className={pathname === item.href ? "nav-link active" : "nav-link"}
                  aria-current={pathname === item.href ? "page" : undefined}
                >
                  <Icon name={item.icon} />
                  {item.label}
                </Link>
              ))}
            </div>
          ))}
        </nav>
        <div className="user-foot">
          <span className="avatar" aria-hidden="true">{name.slice(0, 1).toUpperCase()}</span>
          <div className="user-meta">
            <strong>{name}</strong>
            <span>本地会话</span>
          </div>
          <button type="button" className="logout" onClick={logout}>退出</button>
        </div>
      </aside>
      <div className="content">
        <div className="content-frame">
          <header className="content-bar">
            <button type="button" className="menu-btn" onClick={() => setOpen(true)}>菜单</button>
            <p className="crumb">
              {trail.map((part, index) => (
                <span key={`${part}-${index}`}>
                  {index > 0 ? <span aria-hidden="true"> / </span> : null}
                  {index === trail.length - 1 ? <b>{part}</b> : <span>{part}</span>}
                </span>
              ))}
            </p>
          </header>
          <div className="content-body">
            {allowed ? children : <p className="empty">{firstHref(permissions) ? "正在打开可访问的页面" : "当前账号没有可访问的页面"}</p>}
          </div>
          <Dock />
        </div>
      </div>
    </div>
    </AccessContext.Provider>
  );
}
