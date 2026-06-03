const { spawn, spawnSync } = require("child_process");
const http = require("http");
const path = require("path");

const DEV_SERVER_URL = process.env.VITE_DEV_SERVER_URL || "http://127.0.0.1:5173";
const root = path.resolve(__dirname, "..");

function buildBackend() {
  const target = process.platform === "win32" ? (process.arch === "arm64" ? "win-arm64" : "win-x64") : process.platform === "darwin" ? "mac" : "current";
  const result = spawnSync(process.execPath, [path.join(__dirname, "build-backend.cjs"), target, "--force"], {
    cwd: root,
    stdio: "inherit"
  });
  if (result.status !== 0) {
    throw new Error(`Go 后端重新编译失败。目标: ${target}`);
  }
}

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function isServerReady(url) {
  return new Promise((resolve) => {
    const req = http.get(url, (res) => {
      res.resume();
      resolve(res.statusCode >= 200 && res.statusCode < 500);
    });
    req.on("error", () => resolve(false));
    req.setTimeout(1000, () => {
      req.destroy();
      resolve(false);
    });
  });
}

async function waitServer(url, retry = 120) {
  for (let i = 0; i < retry; i += 1) {
    // eslint-disable-next-line no-await-in-loop
    if (await isServerReady(url)) return;
    // eslint-disable-next-line no-await-in-loop
    await wait(500);
  }
  throw new Error(`前端开发服务启动超时: ${url}`);
}

async function main() {
  buildBackend();

  const vite = spawn("cnpm", ["run", "dev"], {
    cwd: "frontend",
    stdio: "inherit",
    shell: true
  });

  let electron = null;
  const shutdown = () => {
    if (electron && !electron.killed) electron.kill();
    if (!vite.killed) vite.kill();
  };

  process.on("SIGINT", shutdown);
  process.on("SIGTERM", shutdown);

  try {
    await waitServer(DEV_SERVER_URL);
    electron = spawn("electron", ["."], {
      stdio: "inherit",
      shell: true,
      env: {
        ...process.env,
        VITE_DEV_SERVER_URL: DEV_SERVER_URL
      }
    });
    electron.on("exit", (code) => {
      if (!vite.killed) vite.kill();
      process.exit(code ?? 0);
    });
  } catch (error) {
    console.error(String(error?.message || error));
    if (!vite.killed) vite.kill();
    process.exit(1);
  }
}

main();
