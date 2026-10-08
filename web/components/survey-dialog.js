"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { api } from "../lib/api";

const PAGE_SIZE = 8;
const LABELS = { shodan: "Shodan", fofa: "FOFA", hunter: "Hunter" };
const PLATFORMS = [
  { id: "shodan", label: "Shodan", ready: (data) => Boolean(data.shodan_apikey_set) },
  { id: "fofa", label: "FOFA", ready: (data) => Boolean(data.fofa_apikey_set && (data.fofa_email_set || data.fofa_email)) },
  { id: "hunter", label: "Hunter", ready: (data) => Boolean(data.hunter_apikey_set) },
];

function asHit(item) {
  return {
    harbor_url: item.harbor_url,
    company: item.company || "",
    domains: item.domains || [],
    source: (item.sources && item.sources[0]) || "",
  };
}

export default function SurveyDialog({ onClose, onImported }) {
  const [loaded, setLoaded] = useState(false);
  const [hasReady, setHasReady] = useState(false);
  const [items, setItems] = useState([]);
  const [platforms, setPlatforms] = useState([]);
  const [sync, setSync] = useState(null);
  const [status, setStatus] = useState("");
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [page, setPage] = useState(0);
  const imported = useRef(onImported);
  imported.current = onImported;

  useEffect(() => {
    function onKey(event) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  useEffect(() => {
    let cancel = false;
    async function tick() {
      try {
        const data = await api("/api/sync");
        if (!cancel) setSync(data);
      } catch {
        /* 队列快照稍后再取 */
      }
    }
    tick();
    const timer = window.setInterval(tick, 2000);
    return () => {
      cancel = true;
      window.clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    let cancel = false;
    (async () => {
      try {
        const settings = await api("/api/settings");
        if (cancel) return;
        const ready = PLATFORMS.filter((item) => item.ready(settings));
        setHasReady(ready.length > 0);
        setLoaded(true);
        if (ready.length === 0) return;
        setBusy(true);
        setStatus("正在测绘");
        const data = await api("/api/survey", {
          method: "POST",
          body: JSON.stringify({ queries: {} }),
        });
        if (cancel) return;
        const found = data.items || [];
        setItems(found);
        setPlatforms(data.platforms || []);
        setPage(0);
        if ((data.notices || []).length) {
          setBanner(data.notices.join("；"));
          setBad(true);
        }
        let queued = 0;
        let skipped = 0;
        for (let i = 0; i < found.length; i += 20) {
          const syncData = await api("/api/sync", {
            method: "POST",
            body: JSON.stringify({ items: found.slice(i, i + 20).map(asHit) }),
          });
          if (cancel) return;
          queued += syncData.queued || 0;
          skipped += syncData.skipped || 0;
          setSync(syncData);
        }
        const names = (data.platforms || []).map((item) => item.label).filter(Boolean);
        const indexed = (data.platforms || []).reduce((sum, item) => sum + (item.matched || 0), 0);
        const head = names.length ? `已查询 ${names.join("、")}。` : "";
        const indexText = indexed > found.length ? `平台索引 ${indexed} 条，` : "";
        setStatus(`${head}${indexText}发现 ${found.length} 个 Harbor，已加入队列 ${queued} 个，跳过 ${skipped} 个`);
        if (queued && imported.current) imported.current();
      } catch (err) {
        if (!cancel) {
          setBanner(err.message);
          setBad(true);
          setStatus("");
        }
      } finally {
        if (!cancel) setBusy(false);
      }
    })();
    return () => {
      cancel = true;
    };
  }, []);

  const pages = Math.max(1, Math.ceil(items.length / PAGE_SIZE));
  const safePage = Math.min(page, pages - 1);
  const view = items.slice(safePage * PAGE_SIZE, safePage * PAGE_SIZE + PAGE_SIZE);

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div
        className="modal survey-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="survey-title"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="modal-head">
          <h2 id="survey-title">测绘</h2>
          <button type="button" className="ghost" onClick={onClose}>关闭</button>
        </div>
        <p className="lead">使用已保存的密钥检索 Harbor，相同地址合并后加入同步队列，再逐个读取公开接口。</p>
        {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
        {loaded && !hasReady ? (
          <p className="banner">设置里还没有可用凭据。请先<Link href="/settings">打开设置</Link>填写。</p>
        ) : null}
        {status ? <p className="status-line" role="status">{busy ? "正在测绘" : status}</p> : null}
        {platforms.length ? (
          <div className="survey-pills" aria-label="已查询平台">
            {platforms.map((item) => (
              <span key={item.source}>{item.label} · {item.count} 条 · {item.query}</span>
            ))}
          </div>
        ) : null}
        {items.length ? (
          <>
            <div className="repo-table-wrap">
              <table className="repo-table">
                <thead>
                  <tr>
                    <th className="col-index" scope="col">序号</th>
                    <th scope="col">Harbor URL</th>
                    <th scope="col">关联公司</th>
                    <th scope="col">来源</th>
                  </tr>
                </thead>
                <tbody>
                  {view.map((item, index) => (
                    <tr key={item.harbor_url}>
                      <td className="col-index">{safePage * PAGE_SIZE + index + 1}</td>
                      <td className="clip" title={item.harbor_url}>{item.harbor_url}</td>
                      <td>{item.company || "—"}</td>
                      <td>{(item.sources || []).map((source) => LABELS[source] || source).join("、") || "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <nav className="pager" aria-label="测绘分页">
              <span>共 {items.length} 条</span>
              <div className="pager-actions">
                <span>{safePage + 1} / {pages}</span>
                <button type="button" className="ghost" disabled={safePage === 0} onClick={() => setPage(safePage - 1)}>上一页</button>
                <button type="button" className="ghost" disabled={safePage >= pages - 1} onClick={() => setPage(safePage + 1)}>下一页</button>
              </div>
            </nav>
          </>
        ) : null}
        {sync ? (
          <section className="survey-queue" aria-label="同步队列">
            <div className="survey-source-top">
              <h3>同步队列</h3>
              <span>已处理 {(sync.done || 0) + (sync.failed || 0) + (sync.stopped || 0)}/{sync.total || 0} · 进行中 {sync.running || 0} · 等待 {sync.pending || 0} · 失败 {sync.failed || 0} · 已停止 {sync.stopped || 0}{sync.paused ? " · 已暂停" : ""}</span>
            </div>
            <p className="hint"><Link href="/sync">打开同步记录</Link>查看每个地址的状态和原因。</p>
          </section>
        ) : null}
      </div>
    </div>
  );
}
