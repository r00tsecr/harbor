"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { TOKEN_KEY, USER_KEY } from "../lib/api";
import { PERM_KEY, firstHref } from "../lib/access";

export default function LoginPage() {
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  useEffect(() => {
    if (sessionStorage.getItem(TOKEN_KEY)) {
      router.replace("/overview");
    }
  }, [router]);

  async function onSubmit(event) {
    event.preventDefault();
    setError("");
    setPending(true);
    try {
      const res = await fetch("/backend/api/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username, password }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok || !data.token) {
        setError(data.error || "用户名或密码错误");
        return;
      }
      sessionStorage.setItem(TOKEN_KEY, data.token);
      sessionStorage.setItem(USER_KEY, data.username || username);
      sessionStorage.setItem(PERM_KEY, JSON.stringify(data.permissions || []));
      router.push(firstHref(data.permissions || []) || "/overview");
    } catch {
      setError("无法连接服务");
    } finally {
      setPending(false);
    }
  }

  return (
    <main className="login-screen">
      <section className="login-aside">
        <div className="login-mark" aria-hidden="true">
          <span className="ring ring-a" />
          <span className="ring ring-b" />
          <span className="ring ring-c" />
          <img src="/icon.svg" alt="" width="72" height="72" />
        </div>
        <p className="aside-title">Harbor 资产测绘</p>
        <p className="aside-lead">整理已登记的仓库、公司与域名。</p>
      </section>
      <section className="login-main">
        <form className="login-card" onSubmit={onSubmit}>
          <div className="login-copy">
            <h1>Harbor 资产测绘</h1>
            <p className="sub">登录后检索已保存的仓库、公司、域名与标签。</p>
          </div>
          <label>
            用户名
            <input
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              autoComplete="username"
              placeholder="请输入用户名"
              required
            />
          </label>
          <label>
            密码
            <input
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              autoComplete="current-password"
              placeholder="请输入密码"
              required
            />
          </label>
          {error ? <p className="error" role="alert">{error}</p> : null}
          <button type="submit" disabled={pending}>{pending ? "登录中" : "登录"}</button>
        </form>
      </section>
    </main>
  );
}
