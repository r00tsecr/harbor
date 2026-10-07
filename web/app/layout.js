import "./globals.css";

export const metadata = {
  title: "Harbor 资产测绘",
  description: "Harbor 暴露面资产检索、采集与导入",
};

export default function RootLayout({ children }) {
  return (
    <html lang="zh-CN">
      <body>{children}</body>
    </html>
  );
}
