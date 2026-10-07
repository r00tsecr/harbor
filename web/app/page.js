"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { TOKEN_KEY } from "../lib/api";

export default function LoginPage() {
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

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
      router.push("/console");
    } catch {
      setError("无法连接服务");
    } finally {
      setPending(false);
    }
  }

  return (
    <main className="login-screen">
      <form className="login-card" onSubmit={onSubmit}>
        <p className="eyebrow">暴露面资产测绘</p>
        <h1>Harbor 资产测绘</h1>
        <p className="sub">登录后检索已保存的仓库、公司、域名与标签。</p>
        <label>
          用户名
          <input
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            autoComplete="username"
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
            required
          />
        </label>
        {error ? <p className="error" role="alert">{error}</p> : null}
        <button type="submit" disabled={pending}>{pending ? "登录中" : "登录"}</button>
      </form>
    </main>
  );
}
