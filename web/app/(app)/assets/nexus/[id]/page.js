"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { api } from "../../../../../lib/api";
import { download } from "../../../../../lib/blob";
import { allows, useAccess } from "../../../../../lib/access";
import PageHeader from "../../../../../components/page-header";
import { toast } from "../../../../../components/toast";

export default function NexusProjectPage() {
  const params = useParams();
  const id = params.id;
  const { permissions } = useAccess();
  const canDownload = allows(permissions, "download");
  const [project, setProject] = useState(null);
  const [missing, setMissing] = useState(false);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);
  const [busy, setBusy] = useState("");

  useEffect(() => {
    if (!id) return undefined;
    let cancel = false;
    api(`/api/nexus/${id}`)
      .then((data) => {
        if (!cancel) setProject(data);
      })
      .catch((err) => {
        if (cancel) return;
        if (err.status === 404) setMissing(true);
        setBanner(err.message);
        setBad(true);
      });
    return () => {
      cancel = true;
    };
  }, [id]);

  async function onDownload(node) {
    const key = `${node.summary.repository}/${node.path}`;
    setBusy(key);
    try {
      const query = new URLSearchParams({
        repository: node.summary.repository,
        path: node.path,
      });
      await download(`/api/nexus/${id}/download?${query}`, node.name || "asset");
      toast("已保存该应用", "ok");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      setBusy("");
    }
  }

  return (
    <>
      <PageHeader title="Nexus 项目" lead="应用树来自该实例的组件和资产。每一条都带有 Summary 和 path。下载按仓库内容路径读取文件。" />
      <Link className="back" href="/assets?view=nexus">返回资产</Link>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {missing ? <p className="empty">项目不存在</p> : null}
      {project ? (
        <section className="panel">
          <h2>{project.origin}</h2>
          <dl className="meta">
            <dt>地址</dt><dd>{project.origin}</dd>
            <dt>关联公司</dt><dd>{project.company || "—"}</dd>
            <dt>关联域名</dt><dd>{(project.domains || []).join("、") || "—"}</dd>
          </dl>
          <h2 style={{ marginTop: 18 }}>应用</h2>
          {(project.tree || []).length === 0 ? <p className="empty">没有可浏览的应用</p> : (
            <Tree nodes={project.tree} canDownload={canDownload} busy={busy} onDownload={onDownload} />
          )}
        </section>
      ) : null}
    </>
  );
}

function Tree({ nodes, canDownload, busy, onDownload }) {
  return (
    <ul className="nexus-tree">
      {(nodes || []).map((node) => {
        const key = `${node.summary?.repository || ""}/${node.path}/${node.name}`;
        return (
          <li key={key}>
            <div className="nexus-node">
              <strong>{node.name}</strong>
              <code>path {node.path}</code>
              <span className="nexus-summary">Summary {summaryText(node.summary)}</span>
              {canDownload && node.asset ? (
                <button type="button" className="ghost" disabled={busy === `${node.summary.repository}/${node.path}`} onClick={() => onDownload(node)}>
                  {busy === `${node.summary.repository}/${node.path}` ? "下载中" : "下载"}
                </button>
              ) : null}
            </div>
            {(node.children || []).length ? (
              <Tree nodes={node.children} canDownload={canDownload} busy={busy} onDownload={onDownload} />
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

function summaryText(summary) {
  if (!summary) return "";
  const bits = [summary.repository, summary.format, summary.group, summary.name, summary.version, summary.content_type];
  if (summary.size) bits.push(`${summary.size} B`);
  if (summary.last_modified) bits.push(summary.last_modified);
  if (summary.path) bits.push(summary.path);
  return bits.filter(Boolean).join(" · ");
}
