const { spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");

const args = process.argv.slice(2);
const target = args.find((arg) => !arg.startsWith("--")) || "current";
const forceRebuild = args.includes("--force");
const root = path.resolve(__dirname, "..");
const backendDir = path.join(root, "backend");

function fail(message) {
  console.error(message);
  process.exit(1);
}

function archForTarget() {
  if (target === "win" || target === "win-x64") return "amd64";
  if (target === "win-arm64") return "arm64";
  if (target === "mac") return process.arch === "arm64" ? "arm64" : "amd64";
  if (process.arch === "arm64") return "arm64";
  return "amd64";
}

function goosForTarget() {
  if (target === "win" || target === "win-x64" || target === "win-arm64") return "windows";
  if (target === "mac") return "darwin";
  if (process.platform === "win32") return "windows";
  if (process.platform === "darwin") return "darwin";
  return "linux";
}

function outputName(goos) {
  return goos === "windows" ? "dedup-backend.exe" : "dedup-backend";
}

function targetDirName() {
  if (target === "win" || target === "win-x64") return "win-x64";
  if (target === "win-arm64") return "win-arm64";
  if (target === "mac") return "mac";
  return "current";
}

const goos = goosForTarget();
const goarch = archForTarget();
const distDir = path.join(backendDir, "dist", targetDirName());

fs.mkdirSync(distDir, { recursive: true });

const env = {
  ...process.env,
  GOOS: goos,
  GOARCH: goarch,
  CGO_ENABLED: "0",
  GOMODCACHE: process.env.GOMODCACHE || path.join(root, ".gomodcache"),
  GOCACHE: process.env.GOCACHE || path.join(root, ".gocache")
};

const outputPath = path.join(distDir, outputName(goos));
if (forceRebuild && fs.existsSync(outputPath)) {
  fs.rmSync(outputPath, { force: true });
}

const buildArgs = ["build"];
if (forceRebuild) {
  buildArgs.push("-a");
}
buildArgs.push("-o", outputPath, "./cmd/server");

const result = spawnSync("go", buildArgs, {
  cwd: backendDir,
  env,
  stdio: "inherit"
});

if (result.status !== 0) {
  fail(`Go 后端构建失败，目标: ${goos}/${goarch}`);
}

console.log(`built go backend: ${outputPath}${forceRebuild ? " (forced rebuild)" : ""}`);
