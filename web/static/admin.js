"use strict";

const csrf = document.querySelector('meta[name="csrf-token"]')?.content ?? "";

async function api(method, path, body) {
  const headers = { "X-CSRF-Token": csrf };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body), credentials: "same-origin" });
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok) throw new Error(data.error || `요청 실패 (${res.status})`);
  return data;
}

function showError(form, err) {
  const box = form.querySelector(".error");
  box.textContent = err.message;
  box.hidden = false;
}

function toLocalInput(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromLocalInput(value) {
  return value ? new Date(value).toISOString() : null;
}

function localizeTimes() {
  for (const el of document.querySelectorAll("time[datetime]")) {
    el.textContent = new Date(el.dateTime).toLocaleString("ko-KR", { dateStyle: "medium", timeStyle: "short" });
  }
}

function wireCopy() {
  for (const button of document.querySelectorAll("[data-copy]")) {
    button.addEventListener("click", async () => {
      await navigator.clipboard.writeText(button.dataset.copy);
      const label = button.textContent;
      button.textContent = "복사됨";
      setTimeout(() => { button.textContent = label; }, 1500);
    });
  }
}

function linkPath() {
  return `/api/links/${document.getElementById("link").dataset.linkId}`;
}

function patchFrom(form) {
  const f = form.elements;
  const patch = {};
  const initialExpiry = toLocalInput(form.dataset.expires);
  if (f.expires_at.value !== initialExpiry) patch.expires_at = fromLocalInput(f.expires_at.value);
  if (f.disabled.checked !== f.disabled.defaultChecked) patch.disabled = f.disabled.checked;
  if (f.title && f.title.value !== f.title.defaultValue) patch.title = f.title.value;
  if (f.target_url && f.target_url.value !== f.target_url.defaultValue) patch.target_url = f.target_url.value;
  if (f.max_downloads && f.max_downloads.value !== f.max_downloads.defaultValue) {
    patch.max_downloads = f.max_downloads.value === "" ? null : Number(f.max_downloads.value);
  }
  if (f.clear_password?.checked) patch.password = null;
  else if (f.password && f.password.value !== "") patch.password = f.password.value;
  return patch;
}

function wireEdit() {
  const form = document.getElementById("edit");
  if (!form) return;
  form.elements.expires_at.value = toLocalInput(form.dataset.expires);
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    const patch = patchFrom(form);
    if (Object.keys(patch).length === 0) return;
    try {
      await api("PATCH", linkPath(), patch);
      location.reload();
    } catch (err) {
      showError(form, err);
    }
  });
}

function fieldsOf(form) {
  const body = {};
  for (const el of form.elements) {
    if (!el.name || el.value === "") continue;
    if (el.type === "datetime-local") body[el.name] = fromLocalInput(el.value);
    else if (el.type === "number") body[el.name] = Number(el.value);
    else body[el.name] = el.value;
  }
  return body;
}

function wireCreate(id, path) {
  const form = document.getElementById(id);
  if (!form) return;
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    try {
      const link = await api("POST", path, fieldsOf(form));
      location.assign(`/admin/links/${link.id}`);
    } catch (err) {
      showError(form, err);
    }
  });
}

function uploadOne(file, item) {
  const bar = item.querySelector("progress");
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/bundles/${document.getElementById("link").dataset.linkId}/files`);
    xhr.setRequestHeader("X-CSRF-Token", csrf);
    xhr.upload.addEventListener("progress", (e) => { if (e.lengthComputable) bar.value = e.loaded / e.total; });
    xhr.addEventListener("load", () => {
      if (xhr.status === 201) return resolve();
      let message = `업로드 실패 (${xhr.status})`;
      try { message = JSON.parse(xhr.responseText).error || message; } catch { }
      reject(new Error(message));
    });
    xhr.addEventListener("error", () => reject(new Error("연결이 끊겼습니다")));
    const data = new FormData();
    data.append("file", file, file.name);
    xhr.send(data);
  });
}

async function uploadAll(files, list) {
  let failed = false;
  for (const file of files) {
    const item = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = file.name;
    item.append(name, document.createElement("progress"));
    list.append(item);
    try {
      await uploadOne(file, item);
      item.classList.add("done");
    } catch (err) {
      failed = true;
      item.classList.add("failed");
      item.append(` ${err.message}`);
    }
  }
  if (!failed) location.reload();
}

function wireUpload() {
  const zone = document.getElementById("upload");
  if (!zone) return;
  const input = zone.querySelector("input[type=file]");
  const list = zone.querySelector(".progress");
  input.addEventListener("change", () => uploadAll([...input.files], list));
  zone.addEventListener("dragover", (e) => { e.preventDefault(); zone.classList.add("over"); });
  zone.addEventListener("dragleave", () => zone.classList.remove("over"));
  zone.addEventListener("drop", (e) => {
    e.preventDefault();
    zone.classList.remove("over");
    uploadAll([...e.dataTransfer.files], list);
  });
}

function wireDeletes() {
  for (const button of document.querySelectorAll("[data-delete-file]")) {
    button.addEventListener("click", async () => {
      const item = button.closest("li");
      if (!confirm(`${item.querySelector(".name").textContent} 파일을 삭제할까요?`)) return;
      const id = document.getElementById("link").dataset.linkId;
      try {
        await api("DELETE", `/api/bundles/${id}/files/${button.dataset.deleteFile}`);
        item.remove();
      } catch (err) {
        alert(err.message);
      }
    });
  }
  const remove = document.getElementById("delete-link");
  remove?.addEventListener("click", async () => {
    if (!confirm("이 링크와 모든 파일을 삭제합니다. 되돌릴 수 없습니다.")) return;
    try {
      await api("DELETE", linkPath());
      location.assign("/admin");
    } catch (err) {
      alert(err.message);
    }
  });
}

document.addEventListener("DOMContentLoaded", () => {
  localizeTimes();
  wireCopy();
  wireEdit();
  wireCreate("create-bundle", "/api/bundles");
  wireCreate("create-url", "/api/links");
  wireUpload();
  wireDeletes();
});
