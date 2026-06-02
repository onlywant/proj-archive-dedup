const fs = require("fs");
const path = require("path");

const target = process.argv[2];
const root = path.resolve(__dirname, "..");
const distDir = path.join(root, "backend", "dist");

function fail(message) {
  console.error(message);
  process.exit(1);
}

if (!target || !["win", "mac"].includes(target)) {
  fail("Usage: node desktop/verify-backend-artifact.cjs <win|mac>");
}

if (!fs.existsSync(distDir)) {
  fail(`backend/dist 不存在: ${distDir}`);
}

if (target === "win") {
  const exePath = path.join(distDir, "dedup-backend.exe");
  if (!fs.existsSync(exePath)) {
    fail(
      [
        "缺少 Windows 后端可执行文件: backend/dist/dedup-backend.exe",
        "当前不能继续打 Windows 安装包，否则安装后会报“未找到后端可执行文件”。",
        "原因通常是：你在 macOS 上执行了 PyInstaller，它产出的是 macOS 二进制 `dedup-backend`，不是 Windows 的 `.exe`。",
        "解决方式：",
        "1. 在 Windows 机器上构建后端 exe，再放到 backend/dist/ 下。",
        "2. 或者用 Windows CI 单独产出 dedup-backend.exe。",
      ].join("\n"),
    );
  }
  console.log(`verified windows backend: ${exePath}`);
  process.exit(0);
}

const macPath = path.join(distDir, "dedup-backend");
if (!fs.existsSync(macPath)) {
  fail(`缺少 macOS 后端可执行文件: ${macPath}`);
}
console.log(`verified mac backend: ${macPath}`);
