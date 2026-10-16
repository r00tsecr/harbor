"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { api } from "../../../../../lib/api";
import { download } from "../../../../../lib/blob";
import { allows, useAccess } from "../../../../../lib/access";
import PageHeader from "../../../../../components/page-header";
import { toast } from "../../../../../components/toast";
import { formatBytes, formatTime } from "../../../../../lib/format";

export default function NexusProjectPage() {
  const params = useParams();
  const id = params.id;
  const { permissions } = useAccess();
  const canDownload = allows(permissions, "download");
  const [asset, setAsset] = useState(null);
  const [missing, setMissing] = useState(false);
  const [banner, setBanner] = useState("");
  const [tree, setTree] = useState(null);
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState({});
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!id) return undefined;
    let cancel = false;
    api(`/api/nexus/${id}`)
      .then((data) => {
        if (!cancel) setAsset(data);
      })
      .catch((err) => {
        if (cancel) return;
        if (err.status === 404) setMissing(true);
        setBanner(err.message);
      });
    api(`/api/nexus/${id}/browse`)
      .then((data) => {
        if (cancel) return;
        const nodes = data.tree || [];
        setTree(nodes);
        const root = nodes[0];
        if (root) {
          setExpanded({ [nodeKey(root)]: true });
          setSelected(nodeKey(root));
        }
      })
      .catch((err) => {
        if (!cancel) setBanner(err.message);
      });
    return () => {
      cancel = true;
    };
  }, [id]);

  const needle = query.trim().toLowerCase();
  const shown = useMemo(() => (needle ? filterNodes(tree, needle) : tree || []), [tree, needle]);
  const current = useMemo(() => findNode(shown, selected) || findNode(tree, selected), [shown, tree, selected]);

  function toggle(key) {
    setExpanded((currentKeys) => ({ ...currentKeys, [key]: !currentKeys[key] }));
  }

  async function onDownload(node) {
    setBusy(true);
    try {
      const params = new URLSearchParams({ path: node.path });
      await download(`/api/nexus/${id}/download?${params}`, node.name || "asset");
      toast("已保存该应用", "ok");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader title={asset?.name || "Nexus 仓库"} lead="目录树列出该仓库的组件和文件。选中一项后在右侧查看 Summary，文件可以匿名下载。" />
      <Link className="back" href="/assets/nexus">返回 Nexus</Link>
      {banner ? <p className="banner bad" role="alert">{banner}</p> : null}
      {missing ? <p className="empty">项目不存在</p> : null}
      {asset ? (
        <section className="panel">
          <h2>{asset.name}</h2>
          <dl className="nx-facts">
            <dt>类型</dt><dd>{asset.type || "—"}</dd>
            <dt>格式</dt><dd>{asset.format || "—"}</dd>
            <dt>版本策略</dt><dd>{asset.version_policy || "—"}</dd>
            <dt>地址</dt><dd>{asset.url ? <a href={asset.url} target="_blank" rel="noreferrer">{asset.url}</a> : "—"}</dd>
            <dt>在线</dt><dd>{asset.online == null ? "—" : asset.online ? "是" : "否"}</dd>
            <dt>状态</dt><dd>{asset.description || "—"}</dd>
            <dt>原因</dt><dd>{asset.reason || "—"}</dd>
          </dl>
          <div className="nx-browse">
            <div className="nx-browse-side">
              <form className="nx-filter" onSubmit={(event) => event.preventDefault()}>
                <input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="过滤"
                  aria-label="搜索路径"
                />
              </form>
              <div className="nx-tree" role="tree" aria-label="仓库浏览">
                {tree == null ? <p className="empty">正在读取</p> : null}
                {tree && shown.length === 0 ? <p className="empty">没有匹配的路径</p> : null}
                <TreeNodes
                  nodes={shown}
                  depth={0}
                  expanded={needle ? expandAll(shown) : expanded}
                  selected={selected}
                  onToggle={toggle}
                  onSelect={setSelected}
                />
              </div>
            </div>
            <Summary node={current} canDownload={canDownload} busy={busy} onDownload={onDownload} />
          </div>
        </section>
      ) : null}
    </>
  );
}

function TreeNodes({ nodes, depth, expanded, selected, onToggle, onSelect }) {
  return (nodes || []).map((node) => {
    const key = nodeKey(node);
    const children = node.children || [];
    const has = children.length > 0;
    const open = Boolean(expanded[key]);
    return (
      <div key={key} role="treeitem" aria-expanded={has ? open : undefined} aria-selected={selected === key}>
        <div
          className={selected === key ? "nx-row nx-selected" : "nx-row"}
          style={{ paddingLeft: 8 + depth * 16 }}
          onClick={() => onSelect(key)}
        >
          <button
            type="button"
            className="nx-twisty"
            aria-label={open ? "收起" : "展开"}
            disabled={!has}
            onClick={(event) => {
              event.stopPropagation();
              if (has) onToggle(key);
            }}
          >
            {has ? (open ? "▾" : "▸") : ""}
          </button>
          {node.asset && !has ? <FileIcon /> : <FolderIcon open={open} />}
          <span className="nx-name">{node.name}</span>
        </div>
        {has && open ? (
          <div role="group">
            <TreeNodes nodes={children} depth={depth + 1} expanded={expanded} selected={selected} onToggle={onToggle} onSelect={onSelect} />
          </div>
        ) : null}
      </div>
    );
  });
}

function Summary({ node, canDownload, busy, onDownload }) {
  if (!node) {
    return <section className="nx-summary"><p className="empty">选择左侧的文件夹或文件。</p></section>;
  }
  const summary = node.summary || {};
  const rows = [
    ["名称", node.name],
    ["路径", node.path],
    ["仓库", summary.repository],
    ["格式", summary.format],
    ["分组", summary.group],
    ["版本", summary.version],
    ["内容类型", summary.content_type],
    ["大小", summary.size ? formatBytes(summary.size) : ""],
    ["修改时间", formatTime(summary.last_modified)],
  ];
  return (
    <section className="nx-summary">
      <h3>Summary</h3>
      <dl>
        {rows.map(([label, value]) => (
          <FragmentRow key={label} label={label} value={value} />
        ))}
      </dl>
      {canDownload && node.asset ? (
        <button type="button" disabled={busy} onClick={() => onDownload(node)}>{busy ? "下载中" : "下载"}</button>
      ) : null}
    </section>
  );
}

function FragmentRow({ label, value }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>{value || "—"}</dd>
    </>
  );
}

function FolderIcon({ open }) {
  return (
    <svg className="nx-glyph" viewBox="0 0 16 16" aria-hidden="true">
      <path fill={open ? "#f0c14d" : "#e2b007"} d="M1.5 3.2A1.2 1.2 0 0 1 2.7 2h3.1l1.2 1.3h6.3a1.2 1.2 0 0 1 1.2 1.2v7.8a1.2 1.2 0 0 1-1.2 1.2H2.7a1.2 1.2 0 0 1-1.2-1.2V3.2z" />
    </svg>
  );
}

function FileIcon() {
  return (
    <svg className="nx-glyph" viewBox="0 0 16 16" aria-hidden="true">
      <path fill="#8d939c" d="M4 1.4h5.1L13 5.2V14a.8.8 0 0 1-.8.8H4.8A.8.8 0 0 1 4 14V1.4z" />
      <path fill="#fff" d="M9 1.6v3.4h3.3" />
    </svg>
  );
}

function nodeKey(node) {
  return `${node.summary?.repository || ""}/${node.path}/${node.name}`;
}

function findNode(nodes, key) {
  for (const node of nodes || []) {
    if (nodeKey(node) === key) return node;
    const found = findNode(node.children, key);
    if (found) return found;
  }
  return null;
}

function filterNodes(nodes, needle) {
  const out = [];
  for (const node of nodes || []) {
    const children = filterNodes(node.children, needle);
    const blob = [node.name, node.path, summaryText(node.summary)].join(" ").toLowerCase();
    if (blob.includes(needle) || children.length) out.push({ ...node, children });
  }
  return out;
}

function expandAll(nodes, acc = {}) {
  for (const node of nodes || []) {
    if ((node.children || []).length) {
      acc[nodeKey(node)] = true;
      expandAll(node.children, acc);
    }
  }
  return acc;
}

function summaryText(summary) {
  if (!summary) return "";
  return [summary.repository, summary.format, summary.group, summary.name, summary.version, summary.content_type, summary.path].filter(Boolean).join(" ");
}
