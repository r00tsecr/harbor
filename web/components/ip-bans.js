"use client";

import { useEffect, useState } from "react";
import { api } from "../lib/api";

export default function IPBans() {
  const [items, setItems] = useState([]);
  const [ip, setIp] = useState("");
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);

  async function load() {
    const data = await api("/api/locks");
    setItems(data.items || []);
  }

  useEffect(() => {
    let stop = false;
    load().catch((err) => {
      if (!stop) note(err.message, true);
    });
    return () => {
      stop = true;
    };
  }, []);

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function ban(event) {
    event.preventDefault();
    const value = ip.trim();
    if (!value) {
      note("请填写 IP", true);
      return;
    }
    setBusy(true);
    try {
      await api("/api/locks", { method: "POST", body: JSON.stringify({ ip: value }) });
      setIp("");
      await load();
      note("已封禁", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  async function lift(item) {
    if (!window.confirm(`解除 ${item.ip}？`)) return;
    setBusy(true);
    try {
      await api("/api/locks/lift", { method: "POST", body: JSON.stringify({ ip: item.ip }) });
      await load();
      note("已解除", false);
    } catch (err) {
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>封禁 IP</h2>
      </div>
      <p className="hint">同一 IP 密码连续错误超过 3 次锁定 15 分钟，超过 4 次后锁定时间加倍，达到 10 次锁定该 IP。</p>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <form className="search-row" aria-label="封禁 IP" onSubmit={ban}>
        <input value={ip} onChange={(event) => setIp(event.target.value)} aria-label="IP" placeholder="203.0.113.50" autoComplete="off" spellCheck={false} />
        <button type="submit" disabled={busy}>封禁</button>
      </form>
      {items.length === 0 ? <p className="empty">没有封禁的 IP</p> : (
        <div className="repo-table-wrap">
          <table className="repo-table">
            <thead>
              <tr>
                <th scope="col">IP</th>
                <th scope="col">失败次数</th>
                <th scope="col">锁定</th>
                <th scope="col">操作</th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <tr key={item.ip}>
                  <td>{item.ip}</td>
                  <td>{item.fails}</td>
                  <td>{item.banned ? "已锁定" : item.until ? `至 ${item.until}` : "已锁定"}</td>
                  <td>
                    <button type="button" className="op-btn" aria-label={`解除 ${item.ip}`} onClick={() => lift(item)} disabled={busy}>解除</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
