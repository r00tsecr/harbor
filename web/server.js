const dev = process.argv.includes("--dev");
if (!dev) process.env.NODE_ENV = "production";

const { createServer } = require("node:http");
const next = require("next");

const hostname = process.env.HOST || "0.0.0.0";
const port = Number(process.env.PORT || 61800);
const app = next({ dev, hostname, port });
const handle = app.getRequestHandler();

app.prepare().then(() => {
  createServer((req, res) => {
    const peer = req.socket && req.socket.remoteAddress;
    if (peer) req.headers["x-forwarded-for"] = peer;
    else delete req.headers["x-forwarded-for"];
    delete req.headers["x-real-ip"];
    handle(req, res);
  }).listen(port, hostname);
});
