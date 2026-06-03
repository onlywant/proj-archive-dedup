const { spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");

const target = process.argv[2];
const root = path.resolve(__dirname, "..");
const releaseRoot = path.join(root, "release");

function fail(message) {
  console.error(message);
  process.exit(1);
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, {
    cwd: root,
    stdio: "inherit",
    shell: process.platform === "win32",
    ...options,
  });
  if (result.status !== 0) {
    fail(`命令执行失败: ${command} ${args.join(" ")}`);
  }
}

function validateTarget(value) {
  if (!["win", "win-x64", "win-arm64", "mac"].includes(value)) {
    fail("Usage: node desktop/build-desktop-release.cjs <win-x64|win-arm64|mac>");
  }
}

function outputDirForTarget(platform) {
  if (platform === "win" || platform === "win-x64") {
    return path.join(releaseRoot, "win-x64");
  }
  if (platform === "win-arm64") {
    return path.join(releaseRoot, "win-arm64");
  }
  return path.join(releaseRoot, "mac");
}

function cleanOutputDir(platform) {
  const targetDir = outputDirForTarget(platform);
  fs.rmSync(targetDir, { recursive: true, force: true });
  fs.mkdirSync(targetDir, { recursive: true });
  return targetDir;
}

function buildFrontend() {
  run("cnpm", ["run", "build:frontend"]);
}

function buildBackend(platform) {
  if (platform === "win" || platform === "win-x64") {
    run("cnpm", ["run", "build:backend:win-x64"]);
    run("cnpm", ["run", "verify:backend:win-x64"]);
    return;
  }
  if (platform === "win-arm64") {
    run("cnpm", ["run", "build:backend:win-arm64"]);
    run("cnpm", ["run", "verify:backend:win-arm64"]);
    return;
  }
  run("cnpm", ["run", "build:backend:mac"]);
  run("cnpm", ["run", "verify:backend:mac"]);
}

function packageDesktop(platform) {
  const outputDir = cleanOutputDir(platform);
  if (platform === "win" || platform === "win-x64") {
    run("npx", ["electron-builder", "--win", "nsis", "--x64", "--config.directories.output=" + outputDir]);
    return;
  }
  if (platform === "win-arm64") {
    run("npx", ["electron-builder", "--win", "nsis", "--arm64", "--config.directories.output=" + outputDir]);
    return;
  }
  run("npx", ["electron-builder", "--mac", "dmg", "--config.directories.output=" + outputDir]);
}

function main() {
  validateTarget(target);
  buildFrontend();
  buildBackend(target);
  packageDesktop(target);
}

main();
