import { chromium } from "playwright";

const base = process.env.BASE_URL || "http://127.0.0.1:61800";
const user = process.env.AUTH_USER || "admin";
const pass = process.env.AUTH_PASS || "";
const repo = process.env.REPO_NAME || "library/seed-repo";
const shot = process.env.SCREENSHOT || "";
const shotApp = process.env.SCREENSHOT_APP || "";
const viewport = {
  width: Number(process.env.VIEWPORT_WIDTH || 1280),
  height: Number(process.env.VIEWPORT_HEIGHT || 800),
};

if (!pass) {
  console.error("AUTH_PASS is required");
  process.exit(1);
}

const errors = [];
const browser = await chromium.launch({ headless: true });
const page = await browser.newPage({ viewport });
page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
page.on("console", (msg) => {
  if (msg.type() !== "error") return;
  const text = msg.text();
  if (text.includes("Failed to load resource") && text.includes("401")) return;
  errors.push(`console: ${text}`);
});

function fail(message) {
  console.error(message);
  if (errors.length) console.error(errors.join("\n"));
  process.exitCode = 1;
}

async function openNav() {
  if (viewport.width >= 900) return;
  const settled = () => {
    const el = document.querySelector(".sidebar");
    if (!el) return false;
    const rect = el.getBoundingClientRect();
    const transform = getComputedStyle(el).transform;
    if (el.classList.contains("open")) {
      return transform === "matrix(1, 0, 0, 1, 0, 0)" && rect.x >= -1 && rect.y >= -1;
    }
    return rect.x < -8;
  };
  await page.waitForFunction(settled);
  if (!(await page.locator(".sidebar.open").count())) {
    await page.getByRole("button", { name: "菜单" }).click();
    await page.waitForFunction(settled);
  }
  const opened = await page.locator(".sidebar").boundingBox();
  if (!opened || opened.x < -1 || opened.width < 180) {
    throw new Error(`menu did not enter the viewport: ${JSON.stringify(opened)}`);
  }
}

async function gotoNav(name) {
  await openNav();
  await page.getByRole("link", { name, exact: true }).click();
}

try {
  await page.goto(base, { waitUntil: "load" });
  await page.getByRole("heading", { name: "Harbor 资产测绘" }).waitFor();
  const box = await page.locator("body").boundingBox();
  const painted = await page.locator(".login-screen").boundingBox();
  console.log(`viewport ${viewport.width}x${viewport.height} body ${JSON.stringify(box)} login ${JSON.stringify(painted)}`);
  if (!box || !painted || painted.width < viewport.width * 0.8 || painted.height < viewport.height * 0.8) {
    throw new Error(`login surface is not substantial: ${JSON.stringify(painted)}`);
  }
  if (shot) await page.screenshot({ path: shot, fullPage: true });

  await page.getByLabel("用户名").fill(user);
  await page.getByLabel("密码").fill("wrong-password");
  await page.getByRole("button", { name: "登录" }).click();
  await page.getByText("用户名或密码错误").waitFor();
  const failed = await page.locator("body").innerText();
  if (failed.includes(repo)) throw new Error("failed login showed a saved repository");
  if (await page.getByRole("link", { name: "总览", exact: true }).count()) {
    throw new Error("failed login exposed navigation");
  }
  for (const word of ["详情", "Shodan", "FOFA", "Hunter", "下载 CSV 模板", "开始采集", "开始测绘"]) {
    if (failed.includes(word)) throw new Error(`failed login exposed ${word}`);
  }

  await page.getByLabel("密码").fill(pass);
  await page.getByRole("button", { name: "登录" }).click();
  await page.getByRole("heading", { name: "总览", exact: true }).waitFor({ timeout: 15000 });
  if (viewport.width >= 900) {
    const side = await page.locator(".sidebar").boundingBox();
    if (!side || side.width < 200) throw new Error(`sidebar is missing: ${JSON.stringify(side)}`);
  } else {
    await openNav();
  }
  if (shotApp) await page.screenshot({ path: shotApp, fullPage: true });

  await gotoNav("资产");
  await page.getByRole("heading", { name: "资产", exact: true }).waitFor();
  await page.getByRole("link", { name: repo, exact: true }).waitFor();
  if (await page.getByRole("button", { name: "开始采集" }).count()) {
    throw new Error("asset page includes collection");
  }

  for (const word of ["详情", "跳转", "下载"]) {
    const loc = (word === "跳转"
      ? page.getByRole("link", { name: word, exact: true })
      : page.getByRole("button", { name: word, exact: true })).first();
    await loc.waitFor({ state: "visible" });
  }

  if (viewport.width < 900) {
    await page.waitForFunction(() => document.querySelector(".sidebar").getBoundingClientRect().right < 1);
  }
  await page.getByRole("button", { name: "测绘", exact: true }).click();
  await page.getByRole("heading", { name: "测绘", exact: true }).waitFor();
  await page.getByLabel("Shodan 查询").waitFor();
  await page.getByLabel("FOFA 查询").waitFor();
  await page.getByLabel("Hunter 查询").waitFor();
  await page.getByRole("button", { name: "开始测绘", exact: true }).waitFor();
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });

  await page.getByRole("link", { name: repo, exact: true }).click();
  await page.getByRole("heading", { name: "仓库详情", exact: true }).waitFor();
  for (const word of ["详情", "跳转", "下载"]) {
    const loc = (word === "跳转"
      ? page.getByRole("link", { name: word, exact: true })
      : page.getByRole("button", { name: word, exact: true })).first();
    await loc.waitFor({ state: "visible" });
    const visibleBox = await loc.boundingBox();
    if (!visibleBox || visibleBox.width < 2 || visibleBox.height < 2) {
      throw new Error(`${word} is not visibly painted`);
    }
  }

  await gotoNav("采集");
  await page.getByRole("heading", { name: "采集", exact: true }).waitFor();
  await page.getByLabel("Harbor URL").waitFor();
  if (await page.getByRole("button", { name: "下载 CSV 模板" }).count()) {
    throw new Error("collect page includes CSV import");
  }

  await gotoNav("资产");
  if (viewport.width < 900) {
    await page.waitForFunction(() => {
      const el = document.querySelector(".sidebar");
      return !el || el.getBoundingClientRect().right < 1;
    });
  }
  await page.getByRole("button", { name: "导入", exact: true }).click();
  await page.getByRole("heading", { name: "CSV 导入", exact: true }).waitFor();
  await page.getByRole("button", { name: "下载 CSV 模板" }).waitFor();

  await page.getByRole("tab", { name: "Shodan", exact: true }).click();
  await page.getByRole("heading", { name: "Shodan", exact: true }).waitFor();
  if (await page.getByRole("heading", { name: "FOFA", exact: true }).count()) {
    throw new Error("Shodan page includes the FOFA form");
  }

  await page.getByRole("tab", { name: "FOFA", exact: true }).click();
  await page.getByRole("heading", { name: "FOFA", exact: true }).waitFor();
  await page.getByText("FOFA 需要 email 和 apikey").waitFor();
  await page.getByText("临时填写凭据").click();
  await page.getByLabel("Email").waitFor();

  await page.getByRole("tab", { name: "Hunter", exact: true }).click();
  await page.getByRole("heading", { name: "Hunter", exact: true }).waitFor();
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });

  await gotoNav("设置");
  await page.getByRole("heading", { name: "设置", exact: true }).waitFor();
  const secret = "ui-check-key";
  await page.getByLabel("Shodan apikey").fill(secret);
  await page.locator("[data-key=shodan]").getByRole("button", { name: "保存", exact: true }).click();
  await page.getByText("Shodan 已保存", { exact: true }).waitFor();
  await page.locator("[data-key=shodan]").getByText("已配置", { exact: true }).waitFor();
  const shown = await page.getByLabel("Shodan apikey").inputValue();
  if (shown !== secret) throw new Error("settings page did not show the saved apikey");
  await page.locator("[data-key=fofa]").getByRole("button", { name: "检查", exact: true }).waitFor();
  await page.locator("[data-key=hunter]").getByRole("button", { name: "保存", exact: true }).waitFor();

  await gotoNav("资产");
  if (viewport.width < 900) {
    await page.waitForFunction(() => {
      const el = document.querySelector(".sidebar");
      return !el || el.getBoundingClientRect().right < 1;
    });
  }
  await page.getByRole("button", { name: "测绘", exact: true }).click();
  await page.locator("[data-source=shodan]").getByText("已配置", { exact: true }).waitFor();
  const surveyText = await page.getByRole("dialog").innerText();
  if (surveyText.includes(secret)) throw new Error("survey dialog showed the saved apikey");
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });

  if (errors.length) throw new Error(errors.join("\n"));
  console.log("login flow ok");
} catch (err) {
  fail(err && err.stack ? err.stack : String(err));
} finally {
  await browser.close();
}
