"use client";

import { useEffect, useState } from "react";
import { api } from "../../../lib/api";
import PageHeader from "../../../components/page-header";
import ReasonDialog from "../../../components/reason-dialog";
import { toast } from "../../../components/toast";

const PAGE_SIZES = [5, 10, 20, 50];
const FILTERS = [
  ["", "全部"],
  ["yes", "成功"],
  ["no", "失败"],
];

export default function AuditPage() {
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [draft, setDraft] = useState("");
  const [q, setQ] = useState("");
  const [ok, setOk] = useState("");
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [reason, setReason] = useState("");

  useEffect(() => {
    let stop = false;
    let seq = 0;
    async function load() {
      const mine = ++seq;
      try {
        const params = new URLSearchParams({ limit: String(pageSize), offset: String(page * pageSize) });
        if (q) params.set("q", q);
        if (ok) params.set("ok", ok);
        const data = await api(`/api/audit?${params.toString()}`);
        if (stop || mine !== seq) return;
        setItems(data.items || []);
        setTotal(data.total || 0);
      } catch (err) {
        if (stop || mine !== seq) return;
        toast(err.message, "bad");
      }
    }
    load();
    return () => {
      stop = true;
    };
  }, [q, ok, page, pageSize]);

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);
  useEffect(() => {
    if (page !== safePage) setPage(safePage);
  }, [page, safePage]);

  const filtering = q.trim() !== "" || ok !== "";

  return (
    <>
      <PageHeader title="审计" lead="账户登录、用户与角色、设置、测绘、同步、导入、下载和删除都会记在这里。登录失败会记下尝试的密码。" />
      <section className="panel">
        <div className="tabs" role="tablist" aria-label="审计筛选">
          {FILTERS.map(([value, label]) => (
            <button key={label} type="button" className="tab" aria-selected={ok === value} onClick={() => { setOk(value); setPage(0); }}>{label}</button>
          ))}
        </div>
        <form className="search-row" onSubmit={(event) => { event.preventDefault(); setQ(draft.trim()); setPage(0); }}>
          <input value={draft} onChange={(event) => setDraft(event.target.value)} aria-label="搜索审计" placeholder="账户、IP、操作或对象" />
          <button type="submit">搜索</button>
        </form>
        {items.length === 0 ? (
          <p className="empty">{filtering ? "没有匹配的审计记录" : "还没有审计记录"}</p>
        ) : (
          <div className="sync-table-wrap">
            <table className="sync-table">
              <thead>
                <tr>
                  <th scope="col">时间</th>
                  <th scope="col">账户</th>
                  <th scope="col">IP</th>
                  <th scope="col">操作</th>
                  <th scope="col">对象</th>
                  <th scope="col">结果</th>
                  <th scope="col">说明</th>
                </tr>
              </thead>
              <tbody>
                {items.map((row) => (
                  <tr key={row.id}>
                    <td className="time">{row.at || "—"}</td>
                    <td>{row.username || "—"}</td>
                    <td>{row.ip || "—"}</td>
                    <td>{row.action || "—"}</td>
                    <td className="url" title={row.target || ""}>{row.target || "—"}</td>
                    <td>{row.ok ? "成功" : "失败"}</td>
                    <td>
                      {row.detail ? (
                        <div className="sync-reason-cell">
                          <span className="sync-reason">{row.detail}</span>
                          <button type="button" className="ghost" aria-label={`查看说明 ${row.action} ${row.target || ""}`} onClick={() => setReason(row.detail)}>查看</button>
                        </div>
                      ) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <nav className="pager" aria-label="审计分页">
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
