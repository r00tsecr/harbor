"use client";

import { useEffect, useState } from "react";
import { api } from "../../../../lib/api";
import PageHeader from "../../../../components/page-header";
import ReasonDialog from "../../../../components/reason-dialog";
import { toast } from "../../../../components/toast";

const PAGE_SIZES = [5, 10, 20, 50];
const RESULT = { confirmed: "已写入", empty: "没有仓库", failed: "未打开" };
const RESULT_FILTERS = [
  ["", "全部"],
  ["confirmed", "已写入"],
  ["empty", "没有仓库"],
  ["failed", "未打开"],
];

export default function NexusQueuePage() {
  const [view, setView] = useState("queue");
  const [resultStatus, setResultStatus] = useState("");
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [counts, setCounts] = useState({ pending: 0, confirmed: 0, empty: 0, failed: 0 });
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [reason, setReason] = useState("");

  useEffect(() => {
    let stop = false;
    let seq = 0;
    let noted = false;
    async function load() {
      const mine = ++seq;
      const params = new URLSearchParams({
        q: applied,
        limit: String(pageSize),
        offset: String(page * pageSize),
      });
      if (view === "checks" && resultStatus) params.set("status", resultStatus);
      const path = view === "checks" ? "/api/nexus/checks" : "/api/nexus/queue";
      try {
        const data = await api(`${path}?${params}`);
        if (stop || mine !== seq) return;
        setItems(data.items || []);
        setTotal(data.total || 0);
        setCounts({
          pending: data.pending || 0,
          confirmed: data.confirmed || 0,
          empty: data.empty || 0,
          failed: data.failed || 0,
        });
      } catch (err) {
        if (stop || mine !== seq || noted) return;
        noted = true;
        toast(err.message, "bad");
      }
    }
    load();
    const timer = window.setInterval(load, 3000);
    return () => {
      stop = true;
      window.clearInterval(timer);
    };
  }, [view, resultStatus, applied, page, pageSize]);

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);

  useEffect(() => {
    if (page !== safePage) setPage(safePage);
  }, [page, safePage]);

  const filtered = applied !== "" || (view === "checks" && resultStatus !== "");
  const empty = filtered
    ? (view === "checks" ? "没有匹配的确认结果" : "没有匹配的地址")
    : (view === "checks" ? "还没有确认结果。正在读取的地址完成后会出现在这里。" : "没有等待确认的地址。");

  return (
    <>
      <PageHeader
        title="确认队列"
        lead="等待确认的是还没读到仓库列表的地址。读完后从这里离开：写入仓库的进入 Nexus 资产，打不开或没有仓库的记在确认结果里。"
      />
      <section className="panel">
        <p className="hint">等待 {counts.pending} · 已写入 {counts.confirmed} · 没有仓库 {counts.empty} · 未打开 {counts.failed}</p>
        <form className="search-row" onSubmit={(event) => { event.preventDefault(); setApplied(query.trim()); setPage(0); }}>
          <input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="搜索地址、公司或域名"
            aria-label="搜索确认队列"
          />
          <button type="submit">搜索</button>
        </form>
        <div className="tabs" role="tablist" aria-label="确认队列">
          <button type="button" className="tab" aria-selected={view === "queue"} onClick={() => { setView("queue"); setPage(0); }}>等待确认</button>
          <button type="button" className="tab" aria-selected={view === "checks"} onClick={() => { setView("checks"); setPage(0); }}>确认结果</button>
        </div>
        {view === "checks" ? (
          <div className="tabs" role="tablist" aria-label="确认结果">
            {RESULT_FILTERS.map(([value, label]) => (
              <button key={label} type="button" className="tab" aria-selected={resultStatus === value} onClick={() => { setResultStatus(value); setPage(0); }}>{label}</button>
            ))}
          </div>
        ) : null}
        {items.length === 0 ? (
          <p className="empty">{empty}</p>
        ) : view === "queue" ? (
          <div className="sync-table-wrap">
            <table className="sync-table">
              <colgroup>
                <col style={{ width: "72px" }} />
                <col />
                <col style={{ width: "18%" }} />
                <col style={{ width: "22%" }} />
                <col style={{ width: "72px" }} />
              </colgroup>
              <thead>
                <tr>
                  <th scope="col">序号</th>
                  <th scope="col">地址</th>
                  <th scope="col">公司</th>
                  <th scope="col">域名</th>
                  <th scope="col">已尝试</th>
                </tr>
              </thead>
              <tbody>
                {items.map((item, index) => (
                  <tr key={item.id}>
                    <td>{safePage * pageSize + index + 1}</td>
                    <td className="url" title={item.origin}>{item.origin}</td>
                    <td className="url" title={item.company || ""}>{item.company || "—"}</td>
                    <td className="url" title={domainText(item)}>{domainText(item)}</td>
                    <td>{item.tries || 0}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="sync-table-wrap">
            <table className="sync-table">
              <colgroup>
                <col style={{ width: "168px" }} />
                <col />
                <col style={{ width: "96px" }} />
                <col style={{ width: "72px" }} />
                <col style={{ width: "34%" }} />
              </colgroup>
              <thead>
                <tr>
                  <th scope="col">时间</th>
                  <th scope="col">地址</th>
                  <th scope="col">结果</th>
                  <th scope="col">仓库数</th>
                  <th scope="col">原因</th>
                </tr>
              </thead>
              <tbody>
                {items.map((item) => (
                  <tr key={item.id}>
                    <td className="time" title={item.at}>{item.at || "—"}</td>
                    <td className="url" title={item.origin}>{item.origin}</td>
                    <td>{RESULT[item.status] || item.status}</td>
                    <td>{item.repos || 0}</td>
                    <td>
                      {item.detail ? (
                        <div className="sync-reason-cell">
                          <span className="sync-reason">{item.detail}</span>
                          <button type="button" className="ghost" aria-label={`查看原因 ${item.origin}`} onClick={() => setReason(item.detail)}>查看</button>
                        </div>
                      ) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <nav className="pager" aria-label="确认队列分页">
          <span>共 {total} 条</span>
          <div className="pager-actions">
            <label className="pager-size">每页
              <select aria-label="每页条数" value={pageSize} onChange={(event) => { setPageSize(Number(event.target.value)); setPage(0); }}>
                {PAGE_SIZES.map((size) => <option key={size} value={size}>{size}</option>)}
              </select>
            </label>
            <span>{safePage + 1} / {pages}</span>
            <button type="button" className="ghost" disabled={safePage === 0} onClick={() => setPage(0)}>首页</button>
            <button type="button" className="ghost" disabled={safePage === 0} onClick={() => setPage(Math.max(0, safePage - 1))}>上一页</button>
            <button type="button" className="ghost" disabled={safePage >= pages - 1} onClick={() => setPage(Math.min(pages - 1, safePage + 1))}>下一页</button>
            <button type="button" className="ghost" disabled={safePage >= pages - 1} onClick={() => setPage(pages - 1)}>末页</button>
          </div>
        </nav>
      </section>
      {reason ? <ReasonDialog text={reason} onClose={() => setReason("")} /> : null}
    </>
  );
}

function domainText(item) {
  const list = (item.domains || []).filter(Boolean);
  return list.length ? list.join(", ") : "—";
}
