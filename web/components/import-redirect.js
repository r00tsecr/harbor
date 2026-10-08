"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

export default function ImportRedirect({ tab }) {
  const router = useRouter();
  useEffect(() => {
    router.replace(`/assets?import=${tab}`);
  }, [router, tab]);
  return <p className="hint">正在打开导入</p>;
}
