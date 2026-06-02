import { API_BASE, getCurrentUser, request } from "./client";

export function listDuplicateTasks() {
  return request("/duplicate-tasks");
}

export function getDuplicateTask(taskId) {
  return request(`/duplicate-tasks/${taskId}`);
}

export async function createDuplicateTask(file) {
  const formData = new FormData();
  formData.append("file", file);
  return request("/duplicate-tasks", {
    method: "POST",
    body: formData
  });
}

export function getReportUrl(taskId, format = "html") {
  return `${API_BASE}/duplicate-tasks/${taskId}/report?format=${format}`;
}

export async function downloadReport(taskId, format = "html") {
  if (format === "pdf") {
    const html = await fetchReportText(taskId);
    const desktopBridge = window.desktopBridge;
    if (!desktopBridge?.exportPdfFromHtml) {
      throw new Error("当前环境不支持 PDF 导出，请在桌面端应用中操作。");
    }
    const result = await desktopBridge.exportPdfFromHtml({ html, taskId });
    if (result?.canceled) {
      return;
    }
    return;
  }

  const response = await fetch(getReportUrl(taskId, format), {
    headers: {
      "X-User": getCurrentUser()
    }
  });
  if (!response.ok) {
    throw new Error("报告下载失败。");
  }
  const blob = await response.blob();
  const suffix = format === "pdf" ? "pdf" : "html";
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `duplicate-report-${taskId}.${suffix}`;
  link.click();
  URL.revokeObjectURL(url);
}

export async function fetchReportText(taskId) {
  const response = await fetch(getReportUrl(taskId, "html"), {
    headers: {
      "X-User": getCurrentUser()
    }
  });
  if (!response.ok) {
    throw new Error("报告预览失败。");
  }
  return response.text();
}
