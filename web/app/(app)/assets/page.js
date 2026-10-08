"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { api } from "../../../lib/api";
import { allows, useAccess } from "../../../lib/access";
import PageHeader from "../../../components/page-header";
import ImportDialog from "../../../components/import-dialog";
import SurveyDialog from "../../../components/survey-dialog";
import DownloadMenu from "../../../components/download-menu";
import NexusAssets from "../../../components/nexus-assets";

const PAGE_SIZES = [5, 10, 20, 50];
const WIDTH_KEY = "harbor-asset-col-widths";
const COLUMNS = [
  { key: "index", label: "序号", width: 64, min: 52 },
  { key: "repo_name", label: "仓库名称", width: 220, min: 120, sort: "repo_name" },
  { key: "harbor_url", label: "Harbor URL", width: 220, min: 120, sort: "harbor_url" },
  { key: "company", label: "关联公司", width: 140, min: 88, sort: "company" },
  { key: "domains", label: "关联域名", width: 240, min: 120, sort: "domains" },
  { key: "public", label: "项目是否公开", width: 120, min: 96, sort: "public" },
  { key: "private_dev", label: "是否私有开发", width: 120, min: 96, sort: "private_dev" },
  { key: "size", label: "仓库大小", width: 110, min: 88, sort: "size" },
  { key: "pull_count", label: "拉取次数", width: 100, min: 80, sort: "pull_count" },
  { key: "actions", label: "操作", width: 200, min: 168 },
];

function defaultWidths() {
  return Object.fromEntries(COLUMNS.map((col) => [col.key, col.width]));
}

function SortMark({ active, dir }) {
  return (
    <svg className={active ? "sort-mark on" : "sort-mark"} viewBox="0 0 16 16" aria-hidden="true">
      {active && dir === "desc" ? <path d="M4 6.2 8 10.4 12 6.2" /> : null}
      {active && dir !== "desc" ? <path d="M4 9.8 8 5.6 12 9.8" /> : null}
      {!active ? <path d="M5 6.4 8 3.6 11 6.4M5 9.6 8 12.4 11 9.6" /> : null}
    </svg>
  );
}

export default function AssetsPage() {
  const { permissions } = useAccess();
  const canSurvey = allows(permissions, "survey");
  const canImport = allows(permissions, "import");
  const canDownload = allows(permissions, "download");
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [tagged, setTagged] = useState(0);
  const [pulls, setPulls] = useState(0);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [sort, setSort] = useState({ key: "repo_name", dir: "asc" });
  const [vis, setVis] = useState("");
  const [dev, setDev] = useState("");
  const [host, setHost] = useState("");
  const [hostQ, setHostQ] = useState("");
  const [company, setCompany] = useState("");
  const [companyQ, setCompanyQ] = useState("");
  const [tagQuery, setTagQuery] = useState("");
  const [tagQ, setTagQ] = useState("");
  const [importOpen, setImportOpen] = useState(false);
  const [importTab, setImportTab] = useState("csv");
  const [surveyOpen, setSurveyOpen] = useState(false);
  const [widths, setWidths] = useState(defaultWidths);
  const [refreshTick, setRefreshTick] = useState(0);
  const [kind, setKind] = useState("harbor");
  const loadSeq = useRef(0);

  useEffect(() => {
    if (new URLSearchParams(window.location.search).get("view") === "nexus") {
      setKind("nexus");
    }
  }, []);

  useEffect(() => {
    const tab = new URLSearchParams(window.location.search).get("import");
    if (canImport && (tab === "csv" || tab === "shodan" || tab === "fofa" || tab === "hunter")) {
      setImportTab(tab);
      setImportOpen(true);
    }
    try {
      const saved = JSON.parse(localStorage.getItem(WIDTH_KEY) || "{}");
      setWidths((prev) => {
        const next = { ...prev };
        COLUMNS.forEach((col) => {
          const width = Number(saved[col.key]);
          if (width >= col.min && width <= 800) next[col.key] = width;
        });
        return next;
      });
    } catch {
      /* keep the default widths */
    }
  }, []);

  useEffect(() => {
    const next = host.trim();
    if (next === hostQ) return undefined;
    const timer = window.setTimeout(() => {
      setHostQ(next);
      setPage(0);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [host, hostQ]);

  useEffect(() => {
    const next = company.trim();
    if (next === companyQ) return undefined;
    const timer = window.setTimeout(() => {
      setCompanyQ(next);
      setPage(0);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [company, companyQ]);

  useEffect(() => {
    const next = tagQuery.trim();
    if (next === tagQ) return undefined;
    const timer = window.setTimeout(() => {
      setTagQ(next);
      setPage(0);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [tagQuery, tagQ]);

  useEffect(() => {
    function onRefresh() {
      setRefreshTick((value) => value + 1);
    }
    window.addEventListener("harbor-assets-refresh", onRefresh);
    return () => window.removeEventListener("harbor-assets-refresh", onRefresh);
  }, []);

  useEffect(() => {
    if (kind !== "harbor") return undefined;
    const seq = ++loadSeq.current;
    const params = new URLSearchParams({
      q: applied,
      host: hostQ,
      company: companyQ,
      tag: tagQ,
      public: vis,
      private_dev: dev,
      sort: sort.key,
      dir: sort.dir,
      limit: String(pageSize),
      offset: String(page * pageSize),
    });
    api(`/api/assets?${params}`)
      .then((data) => {
        if (seq !== loadSeq.current) return;
        const nextTotal = data.total || 0;
        const pages = Math.max(1, Math.ceil(nextTotal / pageSize));
        if (page > pages - 1) {
          setPage(pages - 1);
          return;
        }
        setItems(data.items || []);
        setTotal(nextTotal);
        setTagged(data.tagged || 0);
        setPulls(data.pulls || 0);
        setBanner("");
        setBad(false);
      })
      .catch((err) => {
        if (seq !== loadSeq.current) return;
        setBanner(err.message);
        setBad(true);
      });
  }, [applied, hostQ, companyQ, tagQ, vis, dev, sort, page, pageSize, refreshTick, kind]);

  function chooseKind(next) {
    setKind(next);
    window.history.replaceState(null, "", next === "nexus" ? "/assets?view=nexus" : "/assets");
  }

  function onSearch(event) {
    event.preventDefault();
    setApplied(query.trim());
    setPage(0);
  }

  function resetSearch() {
    setQuery("");
    setApplied("");
    setVis("");
    setDev("");
    setHost("");
    setHostQ("");
    setCompany("");
    setCompanyQ("");
    setTagQuery("");
    setTagQ("");
    setSort({ key: "repo_name", dir: "asc" });
    setPageSize(20);
    setPage(0);
  }

  function onSort(key) {
    setSort((prev) => {
      if (prev.key !== key) return { key, dir: "asc" };
      if (prev.dir === "asc") return { key, dir: "desc" };
      return { key: "repo_name", dir: "asc" };
    });
    setPage(0);
  }

  function startResize(event, col) {
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    const start = widths[col.key];
    let current = start;
    function move(moveEvent) {
      current = Math.min(800, Math.max(col.min, Math.round(start + moveEvent.clientX - startX)));
      setWidths((prev) => ({ ...prev, [col.key]: current }));
    }
    function up() {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      setWidths((prev) => {
        const next = { ...prev, [col.key]: current };
        localStorage.setItem(WIDTH_KEY, JSON.stringify(next));
        return next;
      });
    }
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  }

  const pages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(page, pages - 1);
  const filtering = Boolean(applied || hostQ || companyQ || tagQ || vis || dev);
  const tableWidth = COLUMNS.reduce((sum, col) => sum + (widths[col.key] || col.width), 0);

  return (
    <>
      <PageHeader
        title="资产"
        lead={kind === "nexus"
          ? "每个 Nexus Repository Manager 一条项目。打开项目查看应用树，下载时按路径读取文件，并保存 Summary 和 path。"
          : "每个仓库一行，按页加载。搜索可以匹配域名和 IP。拖动表头边缘调整列宽。下载时再选择标签和架构。"}
      />
      <div className="segment kind-switch" role="tablist" aria-label="资产类型">
        <button type="button" role="tab" aria-selected={kind === "harbor"} onClick={() => chooseKind("harbor")}>Harbor</button>
        <button type="button" role="tab" aria-selected={kind === "nexus"} onClick={() => chooseKind("nexus")}>Nexus</button>
      </div>
      {kind === "nexus" ? <NexusAssets canSurvey={canSurvey} /> : null}
      {kind === "harbor" && banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {kind === "harbor" ? <section className="panel table-panel">
        <div className="table-toolbar">
          <div className="mini-stats" aria-label="资产统计">
            <span><b>{total}</b> 仓库</span>
            <span><b>{tagged}</b> 有标签</span>
            <span><b>{pulls}</b> 拉取</span>
          </div>
          <form className="search-row" onSubmit={onSearch}>
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索域名、IP、仓库或公司"
              aria-label="搜索"
            />
            <button type="submit">搜索</button>
            <button type="button" className="ghost" onClick={resetSearch}>重置</button>
          </form>
          <div className="toolbar-actions">
            {canSurvey ? <button type="button" onClick={() => setSurveyOpen(true)}>测绘</button> : null}
            {canImport ? <button type="button" onClick={() => { setImportTab("csv"); setImportOpen(true); }}>导入</button> : null}
          </div>
        </div>
        <div className="filter-row">
          <label>公开
            <select aria-label="公开" value={vis} onChange={(event) => { setVis(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              <option value="yes">公开</option>
              <option value="no">非公开</option>
            </select>
          </label>
          <label>私有开发
            <select aria-label="私有开发" value={dev} onChange={(event) => { setDev(event.target.value); setPage(0); }}>
              <option value="">全部</option>
              <option value="yes">是</option>
              <option value="no">否</option>
            </select>
          </label>
          <label>域名 / IP
            <input aria-label="域名或 IP" value={host} placeholder="域名或 IP" onChange={(event) => setHost(event.target.value)} />
          </label>
          <label>公司
            <input aria-label="公司" value={company} placeholder="公司名称" onChange={(event) => setCompany(event.target.value)} />
          </label>
          <label>标签
            <input aria-label="标签" value={tagQuery} placeholder="标签名称" onChange={(event) => setTagQuery(event.target.value)} />
          </label>
        </div>
        <div className="repo-table-wrap">
          <table className="repo-table" style={{ width: tableWidth, minWidth: "100%" }}>
            <colgroup>
              {COLUMNS.map((col) => <col key={col.key} style={{ width: widths[col.key] }} />)}
            </colgroup>
            <thead>
              <tr>
                {COLUMNS.map((col) => {
                  const active = col.sort && sort.key === col.sort;
                  const aria = active ? (sort.dir === "asc" ? "ascending" : "descending") : undefined;
                  const word = active ? (sort.dir === "asc" ? "升序" : "降序") : "未排序";
                  return (
                    <th key={col.key} scope="col" className={col.key === "index" ? "col-index" : undefined} aria-sort={aria} style={{ width: widths[col.key] }}>
                      {col.sort ? (
                        <button type="button" className="sort-btn" aria-label={`${col.label} ${word}`} onClick={() => onSort(col.sort)}>
                          <span>{col.label}</span>
                          <SortMark active={active} dir={sort.dir} />
                        </button>
                      ) : col.label}
                      <span
                        className="col-resize"
                        role="separator"
                        aria-orientation="vertical"
                        aria-label={`调整${col.label}列宽`}
                        onPointerDown={(event) => startResize(event, col)}
                        onDoubleClick={() => setWidths((prev) => {
                          const next = { ...prev, [col.key]: col.width };
                          localStorage.setItem(WIDTH_KEY, JSON.stringify(next));
                          return next;
                        })}
                      />
                    </th>
                  );
                })}
              </tr>
            </thead>
            <tbody>
              {total === 0 ? (
                <tr>
                  <td className="empty-cell" colSpan={COLUMNS.length}>{filtering ? "没有匹配的资产" : "还没有保存的仓库。"}</td>
                </tr>
              ) : items.map((item, index) => {
                const domains = (item.domains || []).join("、");
                return (
                  <tr key={item.id}>
                    <td className="col-index">{safePage * pageSize + index + 1}</td>
                    <td className="repo-cell" title={item.repo_name}>
                      <Link href={`/assets/${item.id}`}>{item.repo_name}</Link>
                      <span className="tag-count">{item.tag_count || 0} 个标签</span>
                    </td>
                    <td className="clip" title={item.harbor_url}>{item.harbor_url}</td>
                    <td className="clip" title={item.company || ""}>{item.company || "—"}</td>
                    <td className="clip" title={domains}>{domains || "—"}</td>
                    <td><span className={item.public ? "flag-yes" : "flag-no"}>{item.public ? "是" : "否"}</span></td>
                    <td><span className={item.private_dev ? "flag-yes" : "flag-no"}>{item.private_dev ? "是" : "否"}</span></td>
                    <td className="size-cell">{item.size_magnitude} {item.size_unit}</td>
                    <td className="pull-count">{item.pull_count}</td>
                    <td>
                      <div className="row-actions">
                        <Link className="op-btn" href={`/assets/${item.id}`}>详情</Link>
                        {item.jump_url ? <a className="op-btn" href={item.jump_url} target="_blank" rel="noreferrer">跳转</a> : null}
                        {item.tag_count && canDownload ? <DownloadMenu id={item.id} repo={item.repo_name} /> : null}
                        {!item.tag_count ? <span className="flag-no">—</span> : null}
                      </div>
                    </td>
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
      </section> : null}
      {kind === "harbor" && surveyOpen ? (
        <SurveyDialog
          onClose={() => setSurveyOpen(false)}
          onImported={() => setRefreshTick((value) => value + 1)}
        />
      ) : null}
      {importOpen ? (
        <ImportDialog
          tab={importTab}
          onTab={setImportTab}
          onClose={() => setImportOpen(false)}
          onImported={() => setRefreshTick((value) => value + 1)}
        />
      ) : null}
    </>
  );
}
