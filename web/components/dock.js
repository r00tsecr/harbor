"use client";

import { useEffect, useState } from "react";
import { api } from "../lib/api";
import { allows, useAccess } from "../lib/access";

export default function Dock() {
  const { permissions } = useAccess();
  const watchSync = allows(permissions, "sync", "sync.manage");
  const [toasts, setToasts] = useState([]);
  const [sync, setSync] = useState(null);
  const [doneSeen, setDoneSeen] = useState(0);
  const [collapsed, setCollapsed] = useState(false);

  useEffect(() => {
    function onToast(event) {
      const item = event.detail;
      if (!item?.message) return;
      setToasts((list) => [...list, item].slice(-4));
      window.setTimeout(() => {
        setToasts((list) => list.filter((row) => row.id !== item.id));
      }, 6400);
    }
    window.addEventListener("harbor-toast", onToast);
    return () => window.removeEventListener("harbor-toast", onToast);
  }, []);

  useEffect(() => {
    if (!watchSync) {
      setSync(null);
      return undefined;
    }
    let stop = false;
    async function tick() {
      try {
        const data = await api("/api/sync");
        if (stop) return;
        setSync(data);
        const done = data.done || 0;
        setDoneSeen((prev) => {
          if (done > prev) {
            window.dispatchEvent(new CustomEvent("harbor-assets-refresh"));
          }
          return Math.max(prev, done);
        });
      } catch {
        if (!stop) setSync(null);
      }
    }
    tick();
    const timer = window.setInterval(tick, 2000);
    return () => {
      stop = true;
      window.clearInterval(timer);
    };
  }, [watchSync]);

  const active = sync && ((sync.pending || 0) > 0 || (sync.running || 0) > 0 || (sync.failed || 0) > 0 || (sync.stopped || 0) > 0);
  const total = active ? (sync.total || ((sync.pending || 0) + (sync.running || 0) + (sync.done || 0) + (sync.failed || 0) + (sync.stopped || 0))) : 0;
  const processed = active ? (sync.done || 0) + (sync.failed || 0) + (sync.stopped || 0) : 0;
  const width = total ? Math.round((processed / total) * 100) : 0;

  if (!toasts.length && !active) return null;

  return (
    <div className="dock" aria-live="polite">
      {toasts.map((item) => (
        <p key={item.id} className={item.tone === "bad" ? "toast bad" : item.tone === "ok" ? "toast ok" : "toast"} role={item.tone === "bad" ? "alert" : "status"}>
          <ToastIcon tone={item.tone} />
          <span>{item.message}</span>
          <button type="button" className="toast-close" aria-label="关闭" onClick={() => setToasts((list) => list.filter((row) => row.id !== item.id))}>关闭</button>
        </p>
      ))}
      {active && collapsed ? (
        <button type="button" className="sync-pill" onClick={() => setCollapsed(false)} aria-label="展开同步进度">
          同步 {processed}/{total}
        </button>
      ) : null}
      {active && !collapsed ? (
        <section className="sync-card" aria-label="同步进度">
          <div className="sync-card-top">
            <strong>同步 {width}%</strong>
            <span>已处理 {processed}/{total}</span>
            <button type="button" className="toast-close" aria-label="关闭同步进度" onClick={() => setCollapsed(true)}>关闭</button>
          </div>
          <div className="sync-track" aria-hidden="true"><span style={{ width: `${width}%` }} /></div>
          <p className="hint">{sync.paused ? "已暂停 · " : ""}进行中 {sync.running || 0} · 等待 {sync.pending || 0} · 完成 {sync.done || 0} · 失败 {sync.failed || 0} · 已停止 {sync.stopped || 0}</p>
        </section>
      ) : null}
    </div>
  );
}

function ToastIcon({ tone }) {
  const mark = tone === "bad" ? "bad" : tone === "ok" ? "ok" : "info";
  return (
    <svg className={`toast-icon ${mark}`} viewBox="0 0 16 16" aria-hidden="true">
      <circle cx="8" cy="8" r="6.25" />
      {mark === "bad" ? <path d="M5.6 5.6 10.4 10.4M10.4 5.6 5.6 10.4" /> : null}
      {mark === "ok" ? <path d="M5 8.2 7.1 10.2 11 6" /> : null}
      {mark === "info" ? <path d="M8 7.2V11M8 5h.01" /> : null}
    </svg>
  );
}
