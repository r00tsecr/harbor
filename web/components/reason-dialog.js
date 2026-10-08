"use client";

import { useEffect } from "react";

export default function ReasonDialog({ text, onClose }) {
  useEffect(() => {
    function onKey(event) {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal detail-modal" role="dialog" aria-labelledby="reason-title" onClick={(event) => event.stopPropagation()}>
        <div className="modal-head">
          <h2 id="reason-title">原因</h2>
          <button type="button" className="toast-close" aria-label="关闭原因" onClick={onClose}>关闭</button>
        </div>
        <p className="sync-reason-full">{text}</p>
      </div>
    </div>
  );
}
