"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { api } from "../lib/api";

const PAGE_SIZES = [5, 10, 20, 50];
const DEFAULT_STATUS = "Remote Available";

export default function NexusAssets({ canSurvey }) {
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [type, setType] = useState("");
  const [format, setFormat] = useState("");
  const [policy, setPolicy] = useState("");
  const [online, setOnline] = useState("");
  const [status, setStatus] = useState(DEFAULT_STATUS);
  const [facets, setFacets] = useState({ type: [], format: [], version_policy: [], status: [] });
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [all, setAll] = useState(0);
  const [pending, setPending] = useState(0);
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
    if (type) params.set("type", type);
    if (format) params.set("format", format);
    if (policy) params.set("version_policy", policy);
    if (online) params.set("online", online);
    if (status) params.set("status", status);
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
        setAll(data.all || 0);
        setPending(data.pending || 0);
        setFacets(data.facets || { type: [], format: [], version_policy: [], status: [] });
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
  }, [applied, type, format, policy, online, status, page, pageSize, tick]);

  useEffect(() => {
    if (pending <= 0) return undefined;
    const timer = setInterval(() => setTick((value) => value + 1), 4000);
    return () => clearInterval(timer);
  }, [pending]);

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

  function reset() {
    setQuery("");
    setApplied("");
    setType("");
    setFormat("");
    setPolicy("");
    setOnline("");
    setStatus(DEFAULT_STATUS);
    setPage(0);
  }

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);
  const empty = all === 0
    ? (pending > 0 ? "正在确认地址。" : "还没有可浏览的仓库。")
    : "没有匹配的仓库";

  return (
    <>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      <section className="panel table-panel">
        <div className="table-toolbar">
          <div className="mini-stats" aria-label="Nexus 统计">
            <span><b>{total}</b> 仓库</span>
            <Link href="/sync/queue"><b>{pending}</b> 待确认</Link>
          </div>
          <form className="search-row" onSubmit={(event) => { event.preventDefault(); setApplied(query.trim()); setPage(0); }}>
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索仓库、格式、状态或地址"
              aria-label="搜索 Nexus"
            />
            <button type="submit">搜索</button>
            <button type="button" className="ghost" onClick={reset}>重置</button>
          </form>
          <div className="toolbar-actions">
            {canSurvey ? <button type="button" disabled={busy} onClick={survey}>{busy ? "测绘中" : "测绘"}</button> : null}
          </div>
        </div>
        <div className="filter-row">
          <label>类型
            <select aria-label="类型" value={type} onChange={(event) => { setType(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              {choices(facets.type, type).map((value) => <option key={value} value={value}>{value}</option>)}
            </select>
          </label>
          <label>格式
            <select aria-label="格式" value={format} onChange={(event) => { setFormat(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              {choices(facets.format, format).map((value) => <option key={value} value={value}>{value}</option>)}
            </select>
          </label>
          <label>版本策略
            <select aria-label="版本策略" value={policy} onChange={(event) => { setPolicy(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              {choices(facets.version_policy, policy).map((value) => <option key={value} value={value}>{value}</option>)}
            </select>
          </label>
          <label>在线
            <select aria-label="在线" value={online} onChange={(event) => { setOnline(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              <option value="yes">是</option>
              <option value="no">否</option>
            </select>
          </label>
          <label>状态
            <select aria-label="状态" value={status} onChange={(event) => { setStatus(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              {choices(facets.status, status || DEFAULT_STATUS).map((value) => <option key={value} value={value}>{value}</option>)}
            </select>
          </label>
        </div>
        <div className="repo-table-wrap">
          <table className="repo-table nexus-catalog">
            <thead>
              <tr>
                <th scope="col">序号</th>
                <th scope="col">仓库</th>
                <th scope="col">类型</th>
                <th scope="col">格式</th>
                <th scope="col">版本策略</th>
                <th scope="col">地址</th>
                <th scope="col">在线</th>
                <th scope="col">状态</th>
                <th scope="col">原因</th>
                <th scope="col">操作</th>
              </tr>
            </thead>
            <tbody>
              {total === 0 ? (
                <tr>
                  <td className="empty-cell" colSpan={10}>{empty}</td>
                </tr>
              ) : items.map((item, index) => (
                <tr key={item.id}>
                  <td className="col-index">{safePage * pageSize + index + 1}</td>
                  <td className="clip" title={item.name}><Link href={`/assets/nexus/${item.id}`}>{item.name}</Link></td>
                  <td>{item.type || "—"}</td>
                  <td>{item.format || "—"}</td>
                  <td>{item.version_policy || "—"}</td>
                  <td className="clip" title={item.url}>{item.url || "—"}</td>
                  <td>{item.online == null ? "—" : item.online ? "是" : "否"}</td>
                  <td className="clip" title={item.description || ""}>{item.description || "—"}</td>
                  <td className="clip" title={item.reason || ""}>{item.reason || "—"}</td>
                  <td><Link className="op-btn" href={`/assets/nexus/${item.id}`}>详情</Link></td>
                </tr>
              ))}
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

function choices(values, current) {
  const set = new Set((values || []).filter(Boolean));
  if (current) set.add(current);
  return [...set].sort((a, b) => a.localeCompare(b, "en"));
}
