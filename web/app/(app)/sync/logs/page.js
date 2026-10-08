"use client";

import { useEffect, useState } from "react";
import { api } from "../../../../lib/api";
import PageHeader from "../../../../components/page-header";
import ReasonDialog from "../../../../components/reason-dialog";
import { toast } from "../../../../components/toast";

const PAGE_SIZES = [5, 10, 20, 50];
const STATUS = { pending: "等待", running: "进行中", done: "完成", failed: "失败", stopped: "已停止" };
const FILTERS = [
  ["failed", "失败"],
  ["", "全部"],
  ["done", "完成"],
  ["stopped", "已停止"],
];

export default function SyncLogsPage() {
  const [logs, setLogs] = useState([]);
  const [total, setTotal] = useState(0);
  const [status, setStatus] = useState("failed");
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [reason, setReason] = useState("");

  useEffect(() => {
    let stop = false;
    let seq = 0;
    let noted = false;
    async function tick() {
      const mine = ++seq;
      try {
        const data = await api(`/api/sync/logs?status=${encodeURIComponent(status)}&limit=${pageSize}&offset=${page * pageSize}`);
        if (stop || mine !== seq) return;
        setLogs(data.logs || []);
        setTotal(data.total || 0);
      } catch (err) {
        if (stop || mine !== seq || noted) return;
        noted = true;
        toast(err.message, "bad");
      }
    }
    tick();
    const timer = window.setInterval(tick, 2000);
    return () => {
      stop = true;
      window.clearInterval(timer);
    };
  }, [status, page, pageSize]);

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);

  useEffect(() => {
    if (page !== safePage) setPage(safePage);
  }, [page, safePage]);

  return (
    <>
      <PageHeader title="同步日志" lead="每次完成、失败或停止的时间和原因。过长的返回内容收在两行里，点查看看全文。" />
      <section className="panel">
        <div className="tabs" role="tablist" aria-label="日志筛选">
          {FILTERS.map(([value, label]) => (
            <button key={label} type="button" className="tab" aria-selected={status === value} onClick={() => { setStatus(value); setPage(0); }}>{label}</button>
          ))}
        </div>
        {logs.length === 0 ? (
          <p className="empty">{status === "failed" ? "还没有失败记录" : "还没有记录"}</p>
        ) : (
          <div className="sync-table-wrap">
            <table className="sync-table">
              <colgroup>
                <col className="col-time" />
                <col className="col-status" />
                <col className="col-url" />
                <col className="col-reason" />
              </colgroup>
              <thead>
                <tr>
                  <th scope="col">时间</th>
                  <th scope="col">结果</th>
                  <th scope="col">地址</th>
                  <th scope="col">原因</th>
                </tr>
              </thead>
              <tbody>
                {logs.map((row) => (
                  <tr key={row.id}>
                    <td className="time">{row.at || "—"}</td>
                    <td>{STATUS[row.status] || row.status}</td>
                    <td className="url" title={row.harbor_url}>{row.harbor_url}</td>
                    <td>
                      {row.detail ? (
                        <div className="sync-reason-cell">
                          <span className="sync-reason">{row.detail}</span>
                          <button type="button" className="ghost" aria-label={`查看原因 ${row.harbor_url}`} onClick={() => setReason(row.detail)}>查看</button>
                        </div>
                      ) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <nav className="pager" aria-label="日志分页">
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
