"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

export default function NexusQueueRedirect() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/sync/queue");
  }, [router]);
  return null;
}
