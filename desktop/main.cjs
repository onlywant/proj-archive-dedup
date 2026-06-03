const { app, BrowserWindow, dialog, ipcMain } = require("electron");
const path = require("path");
const fs = require("fs");
const { spawn } = require("child_process");

const APP_HOST = "127.0.0.1";
const APP_PORT = "8000";
const HEALTH_URL = `http://${APP_HOST}:${APP_PORT}/health`;
const WEB_URL = `http://${APP_HOST}:${APP_PORT}`;
const DEV_SERVER_URL = process.env.VITE_DEV_SERVER_URL || "";
const APP_ICON_PATH = path.resolve(__dirname, "icons", "app-icon-1024.png");

let backendProcess = null;
let backendLastLogs = [];

function getDataRoot() {
  const root = path.join(app.getPath("userData"), "data");
  fs.mkdirSync(path.join(root, "uploads"), { recursive: true });
  fs.mkdirSync(path.join(root, "reports"), { recursive: true });
  return root;
}

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function waitBackendReady(retry = 40) {
  for (let i = 0; i < retry; i += 1) {
    try {
      const res = await fetch(HEALTH_URL);
      if (res.ok) return;
    } catch (_) {
      // ignore
    }
    await wait(300);
  }
  throw new Error("后端服务启动超时。");
}

function resolveBackendBinary() {
  const baseDir = app.isPackaged ? process.resourcesPath : path.resolve(__dirname, "..", "backend", "dist");
  const backendDir = app.isPackaged ? path.join(baseDir, "backend") : baseDir;
  const exe = process.platform === "win32" ? "dedup-backend.exe" : "dedup-backend";
  if (process.platform === "win32") {
    return path.join(backendDir, process.arch === "arm64" ? "win-arm64" : "win-x64", exe);
  }
  if (process.platform === "darwin") {
    return path.join(backendDir, "mac", exe);
  }
  return path.join(backendDir, "current", exe);
}

function sqliteTargetDirName() {
  if (process.platform === "win32") {
    return process.arch === "arm64" ? "win-arm64" : "win-x64";
  }
  if (process.platform === "darwin") {
    return "mac";
  }
  return "current";
}

function resolveSQLiteResourceDir() {
  if (app.isPackaged) {
    return path.join(process.resourcesPath, "sqlite", sqliteTargetDirName());
  }
  return path.resolve(__dirname, "vendor", "sqlite", sqliteTargetDirName());
}

function startBackend() {
  const dataRoot = getDataRoot();
  const rulePath = app.isPackaged
    ? path.join(process.resourcesPath, "config", "archive_rules.json")
    : path.resolve(__dirname, "..", "config", "archive_rules.json");
  const dbPath = path.join(dataRoot, "desktop.db").replace(/\\/g, "/");
  const env = {
    ...process.env,
    APP_HOST,
    APP_PORT,
    APP_DEBUG: "false",
    DATA_DIR: dataRoot,
    UPLOAD_DIR: path.join(dataRoot, "uploads"),
    REPORT_DIR: path.join(dataRoot, "reports"),
    DATABASE_URL: `sqlite+pysqlite:///${dbPath}`,
    ARCHIVE_RULE_SEED_PATH: rulePath
  };
  const sqliteDir = resolveSQLiteResourceDir();
  if (fs.existsSync(sqliteDir)) {
    const delimiter = process.platform === "win32" ? ";" : ":";
    env.PATH = `${sqliteDir}${delimiter}${env.PATH || ""}`;
  }
  console.log(`[desktop] DATABASE_URL=${env.DATABASE_URL}`);
  console.log(`[desktop] DATA_DIR=${env.DATA_DIR}`);

  const backendBinary = resolveBackendBinary();
  if (!fs.existsSync(backendBinary)) {
    throw new Error(`未找到后端可执行文件: ${backendBinary}`);
  }
  backendProcess = spawn(backendBinary, [], { env, stdio: "pipe" });

  backendProcess.stdout?.on("data", (chunk) => {
    const text = String(chunk);
    backendLastLogs.push(text);
    backendLastLogs = backendLastLogs.slice(-20);
    process.stdout.write(`[backend] ${text}`);
  });
  backendProcess.stderr?.on("data", (chunk) => {
    const text = String(chunk);
    backendLastLogs.push(text);
    backendLastLogs = backendLastLogs.slice(-20);
    process.stderr.write(`[backend] ${text}`);
  });
}

function createWindow() {
  const win = new BrowserWindow({
    width: 1440,
    height: 920,
    minWidth: 1200,
    minHeight: 760,
    autoHideMenuBar: true,
    icon: APP_ICON_PATH,
    webPreferences: {
      preload: path.join(__dirname, "preload.cjs"),
      contextIsolation: true,
      sandbox: true
    }
  });

  if (!app.isPackaged && DEV_SERVER_URL) {
    win.loadURL(DEV_SERVER_URL);
    return;
  }

  const indexPath = path.join(__dirname, "..", "frontend", "dist", "index.html");
  win.loadFile(indexPath);
}

ipcMain.handle("report:export-pdf", async (_event, payload) => {
  const html = String(payload?.html || "").trim();
  const taskId = String(payload?.taskId || "").trim() || "report";
  if (!html) {
    throw new Error("报告内容为空，无法导出 PDF。");
  }

  const { canceled, filePath } = await dialog.showSaveDialog({
    title: "导出查重报告 PDF",
    defaultPath: `duplicate-report-${taskId}.pdf`,
    filters: [{ name: "PDF 文件", extensions: ["pdf"] }]
  });
  if (canceled || !filePath) {
    return { canceled: true };
  }

  const printWindow = new BrowserWindow({
    show: false,
    webPreferences: {
      sandbox: true
    }
  });

  try {
    await printWindow.loadURL(`data:text/html;charset=utf-8,${encodeURIComponent(html)}`);
    const pdfBuffer = await printWindow.webContents.printToPDF({
      printBackground: true,
      preferCSSPageSize: true
    });
    fs.writeFileSync(filePath, pdfBuffer);
    return { canceled: false, filePath };
  } finally {
    printWindow.destroy();
  }
});

async function boot() {
  try {
    startBackend();
    await waitBackendReady();
    createWindow();
  } catch (error) {
    const logs = backendLastLogs.join("").trim();
    const detail = logs ? `\n\n后端日志：\n${logs}` : "";
    dialog.showErrorBox("启动失败", `${String(error?.message || error)}${detail}`);
    app.quit();
  }
}

app.whenReady().then(boot);
app.whenReady().then(() => {
  if (process.platform === "darwin" && app.dock && fs.existsSync(APP_ICON_PATH)) {
    app.dock.setIcon(APP_ICON_PATH);
  }
});

app.on("window-all-closed", () => {
  if (process.platform !== "darwin") app.quit();
});

app.on("before-quit", () => {
  if (backendProcess && !backendProcess.killed) {
    backendProcess.kill();
  }
});
