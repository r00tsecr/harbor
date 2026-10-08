"use client";

export function toast(message, tone = "info") {
  if (!message) return;
  window.dispatchEvent(new CustomEvent("harbor-toast", {
    detail: { id: `${Date.now()}-${Math.random()}`, message, tone },
  }));
}
