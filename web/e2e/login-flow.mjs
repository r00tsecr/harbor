import { chromium } from "playwright";

const base = process.env.BASE_URL || "http://127.0.0.1:3000";
const user = process.env.AUTH_USER || "admin";
const pass = process.env.AUTH_PASS || "admin";
const repo = process.env.REPO_NAME || "library/seed-repo";
const shot = process.env.SCREENSHOT || "";
const viewport = {
  width: Number(process.env.VIEWPORT_WIDTH || 1280),
  height: Number(process.env.VIEWPORT_HEIGHT || 800),
};

const errors = [];
const browser = await chromium.launch({ headless: true });
const page = await browser.newPage({ viewport });
page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
page.on("console", (msg) => {
  if (msg.type() !== "error") return;
  const text = msg.text();
  // A rejected login is a real 401. Chromium records that response as a console error.
  if (text.includes("Failed to load resource") && text.includes("401")) return;
  errors.push(`console: ${text}`);
});

function fail(message) {
  console.error(message);
  if (errors.length) console.error(errors.join("\n"));
  process.exitCode = 1;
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
  if (await page.getByRole("button", { name: "详情" }).count()) {
    throw new Error("failed login exposed tag actions");
  }
  for (const word of ["Shodan", "FOFA", "Hunter", "导入模板"]) {
    if (failed.includes(word)) throw new Error(`failed login exposed ${word}`);
  }

  await page.getByLabel("密码").fill(pass);
  await page.getByRole("button", { name: "登录" }).click();
  await page.getByText(repo, { exact: true }).waitFor({ timeout: 15000 });
  for (const word of ["详情", "跳转", "下载", "导入模板", "Shodan", "FOFA", "Hunter"]) {
    const loc = page.getByText(word, { exact: false }).first();
    await loc.waitFor({ state: "visible", timeout: 10000 });
    const visibleBox = await loc.boundingBox();
    if (!visibleBox || visibleBox.width < 2 || visibleBox.height < 2) {
      throw new Error(`${word} is not visibly painted`);
    }
  }
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("login flow ok");
} catch (err) {
  fail(err && err.stack ? err.stack : String(err));
} finally {
  await browser.close();
}
