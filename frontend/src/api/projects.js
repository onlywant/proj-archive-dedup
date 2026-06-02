import { API_BASE, getCurrentUser, request } from "./client";

export function listProjects() {
  return request("/projects");
}

export function createProject(payload) {
  return request("/projects", {
    method: "POST",
    headers: {
      "Content-Type": "application/json"
    },
    body: JSON.stringify(payload)
  });
}

export function getProject(projectId) {
  return request(`/projects/${projectId}`);
}

export function listProjectStages(projectId) {
  return request(`/projects/${projectId}/stages`);
}

export function createStageUnlockRequest(projectId, stageCode, reason) {
  return request(`/projects/${projectId}/stages/${stageCode}/unlock-requests`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ reason })
  });
}

export function listAdminStageUnlockRequests() {
  return request("/projects/admin/stage-unlock-requests");
}

export function approveStageUnlockRequest(requestId, comment = "") {
  return request(`/projects/admin/stage-unlock-requests/${requestId}/approve`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ comment })
  });
}

export function rejectStageUnlockRequest(requestId, comment = "") {
  return request(`/projects/admin/stage-unlock-requests/${requestId}/reject`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ comment })
  });
}

export function adminUnlockStageDirect(projectId, stageCode) {
  return request(`/projects/${projectId}/stages/${stageCode}/unlock`, {
    method: "POST"
  });
}

export function listStageSnapshots(projectId, stageCode) {
  return request(`/projects/${projectId}/stages/${stageCode}/snapshots`);
}

export async function downloadStageSnapshot(projectId, stageCode, snapshotId, filename) {
  const response = await fetch(`${API_BASE}/projects/${projectId}/stages/${stageCode}/snapshots/${snapshotId}/download`, {
    headers: { "X-User": getCurrentUser() }
  });
  if (!response.ok) {
    throw new Error("快照下载失败。");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename || `snapshot-${snapshotId}.zip`;
  link.click();
  URL.revokeObjectURL(url);
}

export async function downloadProjectFile(projectId, fileId, filename) {
  const response = await fetch(`${API_BASE}/projects/${projectId}/files/${fileId}/download`, {
    headers: { "X-User": getCurrentUser() }
  });
  if (!response.ok) {
    throw new Error("文件下载失败。");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename || "project-file";
  link.click();
  URL.revokeObjectURL(url);
}
