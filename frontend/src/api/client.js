const API_BASE = import.meta.env.VITE_API_BASE || "http://127.0.0.1:8000/api/v1";

function getCurrentUser() {
  return localStorage.getItem("x-user") || "admin";
}

async function request(path, options = {}) {
  const headers = new Headers(options.headers || {});
  headers.set("X-User", getCurrentUser());
  const response = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers
  });
  if (!response.ok) {
    let message = `请求失败(${response.status})`;
    try {
      const body = await response.json();
      message = body.detail || message;
    } catch {
      // ignore json parse error
    }
    throw new Error(message);
  }
  if (response.status === 204) {
    return null;
  }
  const contentType = response.headers.get("content-type") || "";
  if (!contentType.includes("application/json")) {
    return response;
  }
  return response.json();
}

export { API_BASE, getCurrentUser, request };
