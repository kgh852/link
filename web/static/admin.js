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
  box.textContent = err ? err.message : "";
  box.hidden = !err;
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

function localizeTimes(root = document) {
  for (const el of root.querySelectorAll("time[datetime]")) {
    el.textContent = new Date(el.dateTime).toLocaleString("ko-KR", { dateStyle: "medium", timeStyle: "short" });
  }
}

function wireClicks() {
  document.addEventListener("click", async (event) => {
    const copy = event.target.closest("[data-copy]");
    if (copy && copy.dataset.copy) {
      await navigator.clipboard.writeText(copy.dataset.copy);
      const label = copy.textContent;
      copy.textContent = "복사됨";
      setTimeout(() => { copy.textContent = label; }, 1500);
    }
    const open = event.target.closest("[data-open-dialog]");
    if (open) document.getElementById(open.dataset.openDialog).showModal();
    const close = event.target.closest("[data-close-dialog]");
    if (close) close.closest("dialog").close();
    if (event.target.closest("[data-close-transfers]")) document.getElementById("transfers").hidden = true;
  });
}

async function refreshRows() {
  const rows = document.getElementById("rows");
  if (!rows) return;
  const html = await (await fetch(location.href, { credentials: "same-origin" })).text();
  const fresh = new DOMParser().parseFromString(html, "text/html").getElementById("rows");
  if (!fresh) return;
  localizeTimes(fresh);
  rows.replaceWith(fresh);
}

function optionsOf(form, names) {
  const body = {};
  for (const name of names) {
    const el = form.elements[name];
    if (!el || el.value === "") continue;
    if (el.type === "datetime-local") body[name] = fromLocalInput(el.value);
    else if (el.type === "number") body[name] = Number(el.value);
    else body[name] = el.value;
  }
  return body;
}

function wireShorten() {
  const form = document.getElementById("shorten");
  if (!form) return;
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    showError(form, null);
    const button = form.querySelector("button.primary");
    button.disabled = true;
    try {
      const link = await api("POST", "/api/links", optionsOf(form, ["target_url", "code", "expires_at"]));
      const result = form.querySelector(".result");
      const anchor = result.querySelector(".result-url");
      anchor.href = link.url;
      anchor.textContent = link.url;
      result.querySelector("[data-copy]").dataset.copy = link.url;
      result.hidden = false;
      form.reset();
      await refreshRows();
    } catch (err) {
      showError(form, err);
    } finally {
      button.disabled = false;
    }
  });
}

function transferRow(file) {
  const panel = document.getElementById("transfers");
  panel.hidden = false;
  const item = document.createElement("li");
  const name = document.createElement("span");
  name.className = "name";
  name.textContent = file.name;
  const bar = document.createElement("progress");
  bar.max = 1;
  bar.value = 0;
  const state = document.createElement("span");
  state.className = "state";
  state.textContent = "대기";
  item.append(name, bar, state);
  panel.querySelector(".uploads").append(item);
  return item;
}

function uploadOne(linkId, file, item) {
  const bar = item.querySelector("progress");
  const state = item.querySelector(".state");
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/bundles/${linkId}/files`);
    xhr.setRequestHeader("X-CSRF-Token", csrf);
    xhr.upload.addEventListener("progress", (e) => {
      if (!e.lengthComputable) return;
      bar.value = e.loaded / e.total;
      state.textContent = `${Math.round(bar.value * 100)}%`;
    });
    xhr.addEventListener("load", () => {
      if (xhr.status === 201) return resolve();
      let message = `실패 (${xhr.status})`;
      try { message = JSON.parse(xhr.responseText).error || message; } catch { }
      reject(new Error(message));
    });
    xhr.addEventListener("error", () => reject(new Error("연결 끊김")));
    const data = new FormData();
    data.append("file", file, file.name);
    xhr.send(data);
  });
}

async function uploadAll(linkId, files) {
  let failed = 0;
  for (const file of files) {
    const item = transferRow(file);
    try {
      await uploadOne(linkId, file, item);
      item.classList.add("done");
      item.querySelector(".state").textContent = "완료";
    } catch (err) {
      failed++;
      item.classList.add("failed");
      item.querySelector(".state").textContent = "실패";
      item.title = err.message;
    }
  }
  return failed;
}

function defaultTitle(files) {
  if (files.length === 0) return "새 폴더";
  return (files.length === 1 ? files[0].name : `${files[0].name} 외 ${files.length - 1}개`).slice(0, 200);
}

async function createFolder(files, options = {}) {
  const link = await api("POST", "/api/bundles", { ...options, title: options.title || defaultTitle(files) });
  await uploadAll(link.id, files);
  return link;
}

function wireDropArea(area, onFiles) {
  let depth = 0;
  area.addEventListener("dragenter", (e) => { e.preventDefault(); depth++; area.classList.add("over"); });
  area.addEventListener("dragover", (e) => e.preventDefault());
  area.addEventListener("dragleave", () => { depth = Math.max(0, depth - 1); if (depth === 0) area.classList.remove("over"); });
  area.addEventListener("drop", (e) => {
    e.preventDefault();
    depth = 0;
    area.classList.remove("over");
    if (e.dataTransfer.files.length) onFiles([...e.dataTransfer.files]);
  });
}

function wirePicker(input, onFiles) {
  input?.addEventListener("change", () => {
    const files = [...input.files];
    input.value = "";
    if (files.length) onFiles(files);
  });
}

function wireFolders() {
  const area = document.getElementById("drop-area");
  if (!area) return;
  const dropped = async (files) => {
    try {
      await createFolder(files);
      await refreshRows();
    } catch (err) {
      alert(err.message);
    }
  };
  wireDropArea(area, dropped);
  wirePicker(document.getElementById("root-upload"), dropped);
  document.getElementById("new-folder").addEventListener("click", () => document.getElementById("folder-dialog").showModal());
  const form = document.getElementById("dropzone");
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    showError(form, null);
    const button = form.querySelector("button.primary");
    button.disabled = true;
    try {
      const link = await createFolder([...form.elements.files.files], optionsOf(form, ["title", "password", "expires_at", "max_downloads"]));
      location.assign(`/admin/links/${link.id}`);
    } catch (err) {
      showError(form, err);
      button.disabled = false;
    }
  });
}

function wireFolderUpload() {
  const area = document.getElementById("upload");
  if (!area) return;
  const linkId = document.getElementById("link").dataset.linkId;
  const upload = async (files) => {
    if (await uploadAll(linkId, files) === 0) location.reload();
  };
  wireDropArea(area, upload);
  wirePicker(document.getElementById("folder-upload"), upload);
}

function linkPath() {
  return `/api/links/${document.getElementById("link").dataset.linkId}`;
}

function patchFrom(form) {
  const f = form.elements;
  const patch = {};
  if (f.expires_at.value !== toLocalInput(form.dataset.expires)) patch.expires_at = fromLocalInput(f.expires_at.value);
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
    if (Object.keys(patch).length === 0) {
      form.closest("dialog").close();
      return;
    }
    try {
      await api("PATCH", linkPath(), patch);
      location.reload();
    } catch (err) {
      showError(form, err);
    }
  });
}

function wireDeletes() {
  for (const button of document.querySelectorAll("[data-delete-file]")) {
    button.addEventListener("click", async () => {
      const row = button.closest("tr");
      if (!confirm(`${row.querySelector(".name").textContent} 파일을 삭제할까요?`)) return;
      const id = document.getElementById("link").dataset.linkId;
      try {
        await api("DELETE", `/api/bundles/${id}/files/${button.dataset.deleteFile}`);
        row.remove();
      } catch (err) {
        alert(err.message);
      }
    });
  }
  document.getElementById("delete-link")?.addEventListener("click", async () => {
    const kind = document.getElementById("link").dataset.kind;
    const what = kind === "bundle" ? "이 폴더와 안의 모든 파일을" : "이 링크를";
    if (!confirm(`${what} 삭제합니다. 되돌릴 수 없습니다.`)) return;
    try {
      await api("DELETE", linkPath());
      location.assign(kind === "bundle" ? "/admin/shares" : "/admin/links");
    } catch (err) {
      alert(err.message);
    }
  });
}

document.addEventListener("DOMContentLoaded", () => {
  localizeTimes();
  wireClicks();
  wireShorten();
  wireFolders();
  wireFolderUpload();
  wireEdit();
  wireDeletes();
});
