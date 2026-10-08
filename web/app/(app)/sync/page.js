"use client";

import { useEffect, useState } from "react";
import { api } from "../../../lib/api";
import { allows, useAccess } from "../../../lib/access";
import PageHeader from "../../../components/page-header";
import ReasonDialog from "../../../components/reason-dialog";
import { toast } from "../../../components/toast";

const PAGE_SIZES = [5, 10, 20, 50];
const STATUS = { pending: "等待", running: "进行中", done: "完成", failed: "失败", stopped: "已停止" };
const FILTERS = [
  ["", "全部"],
  ["running", "进行中"],
  ["pending", "等待"],
  ["done", "完成"],
  ["failed", "失败"],
  ["stopped", "已停止"],
];

export default function SyncRecordsPage() {
  const { permissions } = useAccess();
  const canManage = allows(permissions, "sync.manage");
  const [sync, setSync] = useState(null);
  const [jobs, setJobs] = useState([]);
  const [total, setTotal] = useState(0);
  const [status, setStatus] = useState("");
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
        const snap = await api("/api/sync");
        const data = await api(`/api/sync/jobs?status=${encodeURIComponent(status)}&limit=${pageSize}&offset=${page * pageSize}`);
        if (stop || mine !== seq) return;
        setSync(snap);
        setJobs(data.jobs || []);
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

  async function setQueuePaused(next) {
    try {
      const data = await api(next ? "/api/sync/pause" : "/api/sync/resume", { method: "POST", body: "{}" });
      setSync(data);
    } catch (err) {
      toast(err.message, "bad");
    }
  }

  async function retry(harborURL) {
    try {
      const data = await api("/api/sync/retry", {
        method: "POST",
        body: JSON.stringify(harborURL ? { harbor_url: harborURL } : {}),
      });
      setSync(data);
    } catch (err) {
      toast(err.message, "bad");
    }
  }

  async function stop(harborURL) {
    try {
      const data = await api("/api/sync/stop", {
        method: "POST",
        body: JSON.stringify({ harbor_url: harborURL }),
      });
      setSync(data);
    } catch (err) {
      toast(err.message, "bad");
    }
  }

  return (
    <>
      <PageHeader title="同步记录" lead="每个 Harbor 地址的读取状态。过长的返回内容收在两行里，点查看看全文。" />
      <section className="panel">
        <p className="hint">{sync?.paused ? "已暂停 · " : ""}进行中 {sync?.running || 0} · 等待 {sync?.pending || 0} · 完成 {sync?.done || 0} · 失败 {sync?.failed || 0} · 已停止 {sync?.stopped || 0}</p>
        {canManage ? (
          <div className="sync-actions">
            <button type="button" className="ghost" onClick={() => setQueuePaused(!sync?.paused)}>{sync?.paused ? "继续" : "暂停队列"}</button>
            <button type="button" className="ghost" onClick={() => retry()} disabled={!((sync?.failed || 0) + (sync?.stopped || 0))}>重试失败</button>
          </div>
        ) : null}
        <div className="tabs" role="tablist" aria-label="记录筛选">
          {FILTERS.map(([value, label]) => (
            <button key={label} type="button" className="tab" aria-selected={status === value} onClick={() => { setStatus(value); setPage(0); }}>{label}</button>
          ))}
        </div>
        {jobs.length === 0 ? (
          <p className="empty">{status ? "这一筛选下没有记录" : "还没有同步记录"}</p>
        ) : (
          <div className="sync-table-wrap">
            <table className="sync-table">
              <colgroup>
                <col className="col-status" />
                <col className="col-url" />
                <col className="col-repos" />
                <col className="col-reason" />
                <col className="col-act" />
              </colgroup>
              <thead>
                <tr>
                  <th scope="col">状态</th>
                  <th scope="col">Harbor URL</th>
                  <th scope="col">仓库</th>
                  <th scope="col">原因</th>
                  <th scope="col">操作</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((job) => (
                  <tr key={job.harbor_url}>
                    <td>{STATUS[job.status] || job.status}</td>
                    <td className="url" title={job.harbor_url}>{job.harbor_url}</td>
                    <td>{job.repos || 0}</td>
                    <td>
                      {job.detail ? (
                        <div className="sync-reason-cell">
                          <span className="sync-reason">{job.detail}</span>
                          <button type="button" className="ghost" aria-label={`查看原因 ${job.harbor_url}`} onClick={() => setReason(job.detail)}>查看</button>
                        </div>
                      ) : "—"}
                    </td>
                    <td>
                      {canManage && (job.status === "running" || job.status === "pending") ? (
                        <button type="button" className="ghost" onClick={() => stop(job.harbor_url)}>停止</button>
                      ) : null}
                      {canManage && (job.status === "failed" || job.status === "stopped") ? (
                        <button type="button" className="ghost" onClick={() => retry(job.harbor_url)}>重试</button>
                      ) : null}
                      {!canManage ? "—" : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <nav className="pager" aria-label="记录分页">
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
