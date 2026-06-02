import { request } from "./client";

export function listArchiveRules() {
  return request("/archive-rules");
}

export function archiveProject(payload) {
  return request("/projects/archive", {
    method: "POST",
    body: payload
  });
}
