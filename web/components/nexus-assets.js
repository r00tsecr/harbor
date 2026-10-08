"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { api } from "../lib/api";

const PAGE_SIZES = [5, 10, 20, 50];

export default function NexusAssets({ canSurvey }) {
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const params = new URLSearchParams({
      q: applied,
      limit: String(pageSize),
      offset: String(page * pageSize),
    });
    let cancel = false;
    api(`/api/nexus?${params}`)
      .then((data) => {
        if (cancel) return;
        const nextTotal = data.total || 0;
        const pages = Math.max(1, Math.ceil(nextTotal / pageSize));
        if (page > pages - 1) {
          setPage(pages - 1);
          return;
        }
        setItems(data.items || []);
        setTotal(nextTotal);
        setBanner("");
        setBad(false);
      })
      .catch((err) => {
        if (cancel) return;
        setBanner(err.message);
        setBad(true);
      });
    return () => {
      cancel = true;
    };
  }, [applied, page, pageSize, tick]);

  async function survey() {
    setBusy(true);
    try {
      const data = await api("/api/nexus/survey", { method: "POST", body: "{}" });
      const count = (data.origins || []).length;
      const notes = (data.notices || []).filter(Boolean);
      const lead = `已导入 ${count} 个 Nexus`;
      setBanner(notes.length ? `${lead}。${notes.join("；")}` : lead);
      setBad(notes.length > 0 && count === 0);
      setTick((value) => value + 1);
    } catch (err) {
      setBanner(err.message);
      setBad(true);
    } finally {
      setBusy(false);
    }
  }

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);

  return (
    <>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <section className="panel table-panel">
        <div className="table-toolbar">
          <div className="mini-stats" aria-label="Nexus 统计">
            <span><b>{total}</b> 项目</span>
          </div>
          <form className="search-row" onSubmit={(event) => { event.preventDefault(); setApplied(query.trim()); setPage(0); }}>
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索地址、公司或域名"
              aria-label="搜索 Nexus"
            />
            <button type="submit">搜索</button>
            <button type="button" className="ghost" onClick={() => { setQuery(""); setApplied(""); setPage(0); }}>重置</button>
          </form>
          <div className="toolbar-actions">
            {canSurvey ? <button type="button" disabled={busy} onClick={survey}>{busy ? "测绘中" : "测绘"}</button> : null}
          </div>
        </div>
        <div className="repo-table-wrap">
          <table className="repo-table">
            <thead>
              <tr>
                <th scope="col">序号</th>
                <th scope="col">地址</th>
                <th scope="col">关联公司</th>
                <th scope="col">关联域名</th>
                <th scope="col">操作</th>
              </tr>
            </thead>
            <tbody>
              {total === 0 ? (
                <tr>
                  <td className="empty-cell" colSpan={5}>{applied ? "没有匹配的项目" : "还没有 Nexus 项目。"}</td>
                </tr>
              ) : items.map((item, index) => {
                const domains = (item.domains || []).join("、");
                return (
                  <tr key={item.id}>
                    <td className="col-index">{safePage * pageSize + index + 1}</td>
                    <td className="clip" title={item.origin}><Link href={`/assets/nexus/${item.id}`}>{item.origin}</Link></td>
                    <td className="clip">{item.company || "—"}</td>
                    <td className="clip" title={domains}>{domains || "—"}</td>
                    <td><Link className="op-btn" href={`/assets/nexus/${item.id}`}>详情</Link></td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
        <nav className="pager" aria-label="分页">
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
    </>
  );
}
