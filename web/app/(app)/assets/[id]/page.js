"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { api } from "../../../../lib/api";
import { allows, useAccess } from "../../../../lib/access";
import PageHeader from "../../../../components/page-header";
import DownloadMenu from "../../../../components/download-menu";
import { toast } from "../../../../components/toast";

export default function AssetDetailPage() {
  const params = useParams();
  const id = params.id;
  const { permissions } = useAccess();
  const canDownload = allows(permissions, "download");
  const [item, setItem] = useState(null);
  const [missing, setMissing] = useState(false);
  const [detail, setDetail] = useState(null);
  const [banner, setBanner] = useState("");
  const [bad, setBad] = useState(false);

  useEffect(() => {
    if (!id) return;
    api(`/api/assets/${id}`)
      .then((data) => setItem(data))
      .catch((err) => {
        if (err.status === 404) setMissing(true);
        setBanner(err.message);
        setBad(true);
      });
  }, [id]);

  function note(message, isBad) {
    setBanner(message || "");
    setBad(Boolean(isBad));
  }

  async function openDetail(tag) {
    try {
      const data = await api(`/api/assets/${id}/detail?tag=${encodeURIComponent(tag)}`);
      setDetail(data);
      note("", false);
    } catch (err) {
      toast(err.message, "bad");
    }
  }

  return (
    <>
      <PageHeader title="仓库详情" lead="查看这条仓库记录。公开项目打包进制品库，再次下载不再拉取。" />
      <Link className="back" href="/assets">返回 Harbor</Link>
      {banner ? <p className={bad ? "banner bad" : "banner ok"} role={bad ? "alert" : "status"}>{banner}</p> : null}
      {missing ? <p className="empty">资产不存在</p> : null}
      {item ? (
        <section className="panel">
          <h2>{item.repo_name}</h2>
          <dl className="meta">
            <dt>Harbor URL</dt><dd>{item.harbor_url}</dd>
            <dt>仓库名称</dt><dd>{item.repo_name}</dd>
            <dt>关联公司</dt><dd>{item.company || "—"}</dd>
            <dt>关联域名</dt><dd>{(item.domains || []).join("、") || "—"}</dd>
            <dt>项目是否公开</dt><dd>{item.public ? "是" : "否"}</dd>
            <dt>是否私有开发</dt><dd>{item.private_dev ? "是" : "否"}</dd>
            <dt>仓库大小</dt><dd>{item.size_magnitude} {item.size_unit}</dd>
            <dt>拉取次数</dt><dd>{item.pull_count}</dd>
          </dl>
          <h2 style={{ marginTop: 18 }}>标签名称</h2>
          {(item.tags || []).length === 0 ? <p className="empty">没有标签</p> : item.tags.map((tag) => (
            <div className="tag-card" key={tag.name}>
              <div>
                <strong>{tag.name}</strong>
                {tag.digest ? <p className="hint">{tag.digest}</p> : null}
              </div>
              <div className="tag-actions">
                <button type="button" className="ghost" onClick={() => openDetail(tag.name)}>详情</button>
                {tag.jump_url ? (
                  <a className="ghost" href={tag.jump_url} target="_blank" rel="noreferrer">跳转</a>
                ) : null}
                {canDownload ? <DownloadMenu id={id} repo={item.repo_name} tag={tag.name} className="ghost" /> : null}
              </div>
            </div>
          ))}
          {detail ? (
            <dl className="meta" style={{ marginTop: 16 }}>
              <dt>标签名称</dt><dd>{detail.tag}</dd>
              <dt>仓库名称</dt><dd>{detail.repo_name}</dd>
              <dt>摘要</dt><dd>{detail.digest}</dd>
              <dt>大小（字节）</dt><dd>{detail.size}</dd>
              <dt>类型</dt><dd>{detail.media_type}</dd>
              <dt>推送时间</dt><dd>{detail.push_time}</dd>
            </dl>
          ) : null}
        </section>
      ) : null}
    </>
  );
}
