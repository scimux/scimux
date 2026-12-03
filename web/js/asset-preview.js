"use strict";
import { esc } from "./format.js";

export function createAssetPreview(deps = {}){
  const doc = deps.document;
  const overlay = deps.overlay;
  const revoke = typeof deps.revokeObjectURL === "function" ? deps.revokeObjectURL : () => {};
  const activeElement = typeof deps.activeElement === "function"
    ? deps.activeElement : () => doc && doc.activeElement;
  const image = overlay?.querySelector?.("[data-preview-image]") || null;
  const stage = overlay?.querySelector?.("[data-preview-stage]") || overlay;
  const title = overlay?.querySelector?.("[data-preview-title]") || null;
  const status = overlay?.querySelector?.("[data-preview-status]") || null;
  const download = overlay?.querySelector?.("[data-preview-download]") || null;
  const external = overlay?.querySelector?.("[data-preview-external]") || null;
  const closeButton = overlay?.querySelector?.("[data-preview-close]") || null;
  const resetButton = overlay?.querySelector?.("[data-preview-reset]") || null;
  const listeners = [];
  const pointers = new Map();
  let opened = false, name = "", generation = 0, returnFocus = null;
  let ownedURL = "", transform = { scale: 1, x: 0, y: 0 }, pinch = null;
  let imageHandlers = null;

  function on(target, kind, fn, opts){
    if (!target?.addEventListener) return;
    target.addEventListener(kind, fn, opts);
    listeners.push(() => target.removeEventListener(kind, fn, opts));
  }
  function paint(){
    if (image?.style)
      image.style.transform = `translate(${transform.x}px, ${transform.y}px) scale(${transform.scale})`;
  }
  function reset(){ transform = { scale: 1, x: 0, y: 0 }; pinch = null; paint(); }
  function zoomBy(factor){
    const next = Math.max(1, Math.min(8, transform.scale * Number(factor || 1)));
    transform = { ...transform, scale: next };
    paint();
  }
  function panBy(dx, dy){
    transform = { ...transform, x: transform.x + Number(dx || 0), y: transform.y + Number(dy || 0) };
    paint();
  }
  function clearImageHandlers(){
    if (!imageHandlers || !image?.removeEventListener) return;
    image.removeEventListener("load", imageHandlers.load);
    image.removeEventListener("error", imageHandlers.error);
    imageHandlers = null;
  }
  function releaseOwned(){ if (ownedURL){ revoke(ownedURL); ownedURL = ""; } }

  function close(){
    if (!opened) return;
    opened = false;
    generation++;
    pointers.clear();
    clearImageHandlers();
    if (image?.removeAttribute) image.removeAttribute("src");
    if (overlay) overlay.hidden = true;
    releaseOwned();
    const target = returnFocus;
    returnFocus = null;
    target?.focus?.();
  }

  function open(opts = {}){
    const token = ++generation;
    pointers.clear();
    clearImageHandlers();
    releaseOwned();
    opened = true;
    name = String(opts.name || "image");
    returnFocus = activeElement() || null;
    ownedURL = opts.ownedURL ? String(opts.url || "") : "";
    reset();
    if (overlay) overlay.hidden = false;
    if (title) title.textContent = name;
    if (status){ status.textContent = "Loading image…"; status.hidden = false; }
    const url = String(opts.url || "");
    if (download){ setAssetLink(download, url, name); }
    if (external){ external.href = url; }
    if (image){
      const load = () => {
        if (token !== generation || !opened) return;
        if (status) status.hidden = true;
      };
      const error = () => {
        if (token !== generation || !opened) return;
        if (status){ status.textContent = "Image could not be loaded."; status.hidden = false; }
      };
      imageHandlers = { load, error };
      image.addEventListener?.("load", load);
      image.addEventListener?.("error", error);
      image.src = url;
      image.alt = name;
    }
    closeButton?.focus?.();
  }

  function pointerDown(ev){
    pointers.set(ev.pointerId, { x: ev.clientX, y: ev.clientY });
    stage?.setPointerCapture?.(ev.pointerId);
    if (pointers.size === 2){
      const [a, b] = [...pointers.values()];
      pinch = { distance: Math.hypot(a.x - b.x, a.y - b.y), scale: transform.scale };
    }
  }
  function pointerMove(ev){
    const prev = pointers.get(ev.pointerId);
    if (!prev) return;
    pointers.set(ev.pointerId, { x: ev.clientX, y: ev.clientY });
    if (pointers.size === 1 && transform.scale > 1) panBy(ev.clientX - prev.x, ev.clientY - prev.y);
    if (pointers.size === 2 && pinch){
      const [a, b] = [...pointers.values()];
      const distance = Math.hypot(a.x - b.x, a.y - b.y);
      transform = { ...transform, scale: Math.max(1, Math.min(8, pinch.scale * distance / Math.max(1, pinch.distance))) };
      paint();
    }
    ev.preventDefault?.();
  }
  function pointerUp(ev){ pointers.delete(ev.pointerId); if (pointers.size < 2) pinch = null; }
  function keydown(ev){
    if (!opened) return;
    if (ev.key === "Escape" || ev.key === "Esc"){
      ev.preventDefault?.(); ev.stopPropagation?.(); close();
      return;
    }
    if (ev.key !== "Tab") return;
    const focusable = [...(overlay?.querySelectorAll?.("button, a[href]") || [])]
      .filter(el => !el.disabled && !el.hidden);
    if (!focusable.length) return;
    const current = activeElement();
    let index = focusable.indexOf(current);
    index = ev.shiftKey
      ? (index <= 0 ? focusable.length - 1 : index - 1)
      : (index < 0 || index === focusable.length - 1 ? 0 : index + 1);
    ev.preventDefault?.();
    focusable[index].focus?.();
  }
  function destroy(){ close(); while (listeners.length) listeners.pop()(); clearImageHandlers(); releaseOwned(); }
  function state(){ return { open: opened, name, transform: { ...transform } }; }

  on(doc, "keydown", keydown, true);
  on(closeButton, "click", close);
  on(resetButton, "click", reset);
  on(stage, "pointerdown", pointerDown);
  on(stage, "pointermove", pointerMove);
  on(stage, "pointerup", pointerUp);
  on(stage, "pointercancel", pointerUp);
  return { open, close, reset, zoomBy, panBy, destroy, state };
}

export function bindAssetPreviewLinks(root, preview, { capture = false, stop = false } = {}){
  if (!root?.addEventListener || !preview?.open) return () => {};
  const click = ev => {
    const link = ev.target?.closest?.("[data-asset-preview]");
    if (!link) return;
    ev.preventDefault?.();
    if (stop) ev.stopPropagation?.();
    preview.open({ url: link.href, name: link.dataset?.name || link.title || "image" });
  };
  root.addEventListener("click", click, capture);
  return () => root.removeEventListener("click", click, capture);
}

/* assetInlineHTML is the file preview of a Find row or pane, without the overlay:
   an image shows its own bytes; any other file shows its name. Bytes that are
   not present are said so, with no image and no source (U-2, §5). */
const IMAGE_NAME = /\.(png|jpe?g|gif|webp|svg)$/i;
export function isImageName(name) { return IMAGE_NAME.test(String(name)); }

/* Files Find shows as text (F8): Markdown, CSV and TSV, plain text and the like. */
const TEXT_NAME = /\.(md|markdown|csv|tsv|txt|text|log|json|ya?ml)$/i;
export function isTextName(name) { return TEXT_NAME.test(String(name)); }

/* fileFormatLabel names a file's format for the preview heading; "" when unknown. */
const FORMATS = [
  [/\.(md|markdown)$/i, "Markdown"], [/\.csv$/i, "CSV"], [/\.tsv$/i, "TSV"],
  [/\.(txt|text|log)$/i, "Text"], [/\.json$/i, "JSON"], [/\.ya?ml$/i, "YAML"],
  [/\.pdf$/i, "PDF"], [IMAGE_NAME, "Image"],
];
export function fileFormatLabel(name) {
  const hit = FORMATS.find(([re]) => re.test(String(name)));
  return hit ? hit[1] : "";
}
/* pane: the wide preview's own image (DP-7). The list's thumbnail class is hidden on wide layouts, so the
   pane's image has its own class, sized for the pane, and loads now rather than when it nears a viewport. */
export function assetInlineHTML({ name = "", src = "", availability = "", path = "", pane = false } = {}) {
  const label = esc(name);
  if (availability !== "present") {
    return `<div class="findasset unavailable" data-availability="${esc(availability)}">` +
      `<span class="findassetname">${label}</span>` +
      `<span class="findstatus">The file is not available.</span></div>`;
  }
  if (isImageName(name)) {
    /* the bytes are not on the page yet: a placeholder, never an image without a source (DP-4). Its route
       names it, so Find asks for the bytes only when the placeholder comes near the viewport (DP-4c). */
    if (!src) return `<span class="findthumb findthumbpending" role="img" aria-label="${label}"` +
      `${path ? ` data-thumb="${esc(path)}"` : ""}></span>`;
    if (pane) return `<img class="findpreviewimg" src="${esc(src)}" alt="${label}">`;
    return `<img class="findthumb" src="${esc(src)}" alt="${label}" loading="lazy">`;
  }
  return `<div class="findasset"><span class="findassetname">${label}</span></div>`;
}

/* resolveAsset is the URL a file route is read from, through the shell's asset transport (DP-4),
   the adapter chat attachments use: retryAsset loads the bytes over the channel when the page does
   not have them yet ('' when it cannot). A shell with no transport reads the route as it is. */
export function resolveAsset(path, { assetURL = (p) => p, retryAsset } = {}) {
  if (typeof retryAsset === "function") return Promise.resolve(retryAsset(path)).then((url) => url || "");
  return Promise.resolve(assetURL(path) || "");
}

/* downloadAsset saves one file under its real name. The link's address is what resolveAsset gave:
   the transport's URL in a remote shell (DP-4), and nothing starts while it has no bytes. */
export function downloadAsset(doc, resolve, path, name) {
  return Promise.resolve(resolve(path)).then((url) => {
    if (url) assetDownload(doc, url, name);
    return url;
  });
}

/* setAssetLink points an anchor at an asset URL the transport seam has resolved,
   and names its download. The one place a download link's address is assigned. */
export function setAssetLink(link, url, name) {
  link.href = url;
  link.download = name;
}

/* assetDownload starts the download of one resolved asset through a transient
   link, as Find's Download does: Find stays open, and the server names the file. */
export function assetDownload(doc, url, name) {
  const link = doc.createElement("a");
  setAssetLink(link, url, name);
  doc.body.appendChild(link);
  link.click();
  link.remove();
}
