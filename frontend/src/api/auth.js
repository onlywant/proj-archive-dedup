import { getCurrentUser, request } from "./client";

export function login(payload) {
  return request("/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
}

export function getBootstrapStatus() {
  return request("/auth/bootstrap-status");
}

export function bootstrapAdmin(payload) {
  return request("/auth/bootstrap-admin", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
}

export function registerUser(payload) {
  return request("/auth/register", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
}

export function changePassword(payload) {
  return request("/auth/change-password", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-User": getCurrentUser()
    },
    body: JSON.stringify(payload)
  });
}
