"use client";

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { api } from "../lib/api";
import { download, imageTarName } from "../lib/blob";
import { toast } from "./toast";

export default function DownloadMenu({ id, repo, tag, className = "op-btn" }) {
  const buttonRef = useRef(null);
  const menuRef = useRef(null);
  const [open, setOpen] = useState(false);
  const [box, setBox] = useState(null);
  const [tags, setTags] = useState(null);
  const [filter, setFilter] = useState("");
  const [archTag, setArchTag] = useState("");
  const [arches, setArches] = useState([]);
  const [busy, setBusy] = useState("");

  useEffect(() => {
    if (!open) return undefined;
    function place() {
      const rect = buttonRef.current?.getBoundingClientRect();
      if (!rect) return;
      const width = Math.min(300, window.innerWidth - 16);
      const left = Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8));
      const height = Math.min(320, window.innerHeight * 0.5);
      let top = rect.bottom + 6;
      if (top + height > window.innerHeight - 8) top = Math.max(8, rect.top - height - 6);
      setBox({ top, left, width });
    }
    function onKey(event) {
      if (event.key !== "Escape") return;
      event.preventDefault();
      setOpen(false);
    }
    function onPointer(event) {
      const target = event.target;
      if (menuRef.current?.contains(target) || buttonRef.current?.contains(target)) return;
      setOpen(false);
    }
    place();
    window.addEventListener("keydown", onKey);
    window.addEventListener("pointerdown", onPointer);
    window.addEventListener("resize", place);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("pointerdown", onPointer);
      window.removeEventListener("resize", place);
    };
  }, [open]);

  async function run(tagName, platform) {
    const key = platform ? `${tagName}:${platform}` : tagName;
    setBusy(key);
    try {
      const query = new URLSearchParams({ tag: tagName });
      if (platform) query.set("platform", platform);
      const cached = await download(`/api/assets/${id}/download?${query}`, imageTarName(repo, tagName, platform));
      toast(cached ? "已从制品库下载" : "已写入制品库", "ok");
      setOpen(false);
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      setBusy("");
    }
  }

  async function choose(tagName) {
    setBusy(tagName);
    try {
      const data = await api(`/api/assets/${id}/platforms?tag=${encodeURIComponent(tagName)}`);
      const list = data.platforms || [];
      if (list.length > 1) {
        setArchTag(tagName);
        setArches(list);
        setOpen(true);
        return;
      }
      await run(tagName, "");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      setBusy("");
    }
  }

  async function openMenu() {
    if (tag) {
      await choose(tag);
      return;
    }
    const next = !open;
    setOpen(next);
    if (!next || tags) return;
    try {
      const data = await api(`/api/assets/${id}`);
      setTags(data.tags || []);
    } catch (err) {
      toast(err.message, "bad");
      setOpen(false);
    }
  }

  const shown = (tags || []).filter((item) => {
    const q = filter.trim().toLowerCase();
    if (!q) return true;
    return `${item.name || ""} ${item.digest || ""}`.toLowerCase().includes(q);
  }).slice(0, 80);
  const label = busy ? "打包中" : "下载";

  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={className}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={`下载 ${repo || ""}${tag ? ` ${tag}` : ""}`}
        disabled={Boolean(busy)}
        onClick={openMenu}
      >{label}</button>
      {open && box ? createPortal(
        <div ref={menuRef} className="download-menu" role="menu" aria-label={`下载 ${repo || ""}`} style={{ top: box.top, left: box.left, width: box.width }}>
          {tag ? (
            arches.map((item) => (
              <button key={item} type="button" className="menu-item" role="menuitem" onClick={() => run(tag, item)}>{item}</button>
            ))
          ) : (
            <>
              <input aria-label="筛选标签" placeholder="筛选标签" value={filter} onChange={(event) => setFilter(event.target.value)} />
              {tags === null ? <p className="hint">读取标签…</p> : null}
              {tags && shown.length === 0 ? <p className="hint">{tags.length ? "没有匹配的标签" : "没有标签"}</p> : null}
              {shown.map((item) => (
                <div key={item.name}>
                  <button type="button" className="menu-item" role="menuitem" onClick={() => choose(item.name)}>
                    <span>{item.name}</span>
                    <span>{archTag === item.name ? "架构" : ""}</span>
                  </button>
                  {archTag === item.name ? arches.map((arch) => (
                    <button key={arch} type="button" className="menu-item download-arch" role="menuitem" onClick={() => run(item.name, arch)}>{arch}</button>
                  )) : null}
                </div>
              ))}
              {tags && shown.length < tags.filter((item) => {
                const q = filter.trim().toLowerCase();
                if (!q) return true;
                return `${item.name || ""} ${item.digest || ""}`.toLowerCase().includes(q);
              }).length ? <p className="hint">还有更多标签，缩小筛选后再看。</p> : null}
            </>
          )}
        </div>,
        document.body,
      ) : null}
    </>
  );
}
