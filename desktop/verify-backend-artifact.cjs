const fs = require("fs");
const path = require("path");

const target = process.argv[2];
const root = path.resolve(__dirname, "..");

function distDirForTarget(value) {
  if (value === "win" || value === "win-x64") return path.join(root, "backend", "dist", "win-x64");
  if (value === "win-arm64") return path.join(root, "backend", "dist", "win-arm64");
  return path.join(root, "backend", "dist", "mac");
}

function fail(message) {
  console.error(message);
  process.exit(1);
}

if (!target || !["win", "win-x64", "win-arm64", "mac"].includes(target)) {
  fail("Usage: node desktop/verify-backend-artifact.cjs <win-x64|win-arm64|mac>");
}

const distDir = distDirForTarget(target);

if (!fs.existsSync(distDir)) {
  fail(`backend/dist 目标目录不存在: ${distDir}`);
}

if (target === "win" || target === "win-x64" || target === "win-arm64") {
  const exePath = path.join(distDir, "dedup-backend.exe");
  if (!fs.existsSync(exePath)) {
    fail(
      [
        "缺少 Windows 后端可执行文件: backend/dist/<target>/dedup-backend.exe",
        `当前检查目录: ${distDir}`,
        "当前不能继续打 Windows 安装包，否则安装后会报“未找到后端可执行文件”。",
        "原因通常是：当前没有成功产出对应平台的 Go 后端二进制。",
        "解决方式：",
        "1. 在 Windows 机器上执行 `cnpm run build:backend:win-x64` 或 `cnpm run build:backend:win-arm64`。",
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
