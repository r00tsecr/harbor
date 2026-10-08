"use client";

import { useState } from "react";
import { api } from "../lib/api";
import { FacetGrid } from "./shodan-modes";

export function StatsPanel({ query, setQuery, busy, setBusy, note }) {
  const [page, setPage] = useState(null);

  async function onSubmit(event) {
    event.preventDefault();
    setBusy(true);
    try {
      const data = await api("/api/fofa/stats", {
        method: "POST",
        body: JSON.stringify({ query: query.trim() }),
      });
      setPage(data);
      note(`匹配 ${formatNum(data.total)} 条`, !data.total);
    } catch (err) {
      setPage(null);
      note(err.message, true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel table-panel">
      <form className="table-toolbar" onSubmit={onSubmit}>
        <div className="search-row">
          <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder='例如 app="Harbor"' aria-label="统计查询" />
          <button type="submit" disabled={busy}>统计</button>
        </div>
      </form>
      <p className="hint">统计使用 FOFA 的 /api/v1/search/stats，返回总数以及国家、组织和端口分布。一次统计消耗 1000 配额。</p>
      {page ? (
        <>
          <div className="mini-stats">
            <span>总数 <b>{formatNum(page.total)}</b></span>
            <span>查询 <b>{page.query}</b></span>
          </div>
          <FacetGrid facets={page.facets} />
        </>
      ) : null}
    </section>
  );
}

function formatNum(value) {
  return Number(value || 0).toLocaleString("zh-CN");
}
