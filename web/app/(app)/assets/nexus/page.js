"use client";

import PageHeader from "../../../../components/page-header";
import NexusAssets from "../../../../components/nexus-assets";
import { allows, useAccess } from "../../../../lib/access";

export default function NexusAssetsPage() {
  const { permissions } = useAccess();
  return (
    <>
      <PageHeader title="Nexus" lead="每条记录是一个仓库，按仓库地址合并。详情页用目录树查看组件和文件。" />
      <NexusAssets canSurvey={allows(permissions, "survey")} />
    </>
  );
}
