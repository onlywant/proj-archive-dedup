const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("desktopBridge", {
  exportPdfFromHtml(payload) {
    return ipcRenderer.invoke("report:export-pdf", payload);
  }
});
