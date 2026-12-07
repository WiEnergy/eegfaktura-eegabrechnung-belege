// Portal-Erweiterung "Rechnungen aus EEGFaktura".
// Holt per postMessage ein kurzlebiges Mitglieds-Token vom eegabrechnung-Portal,
// lädt damit die Belegliste und zeigt PDFs mit pdf.js direkt im Tab an.

import * as pdfjsLib from "/pdfjs/pdf.min.mjs";

pdfjsLib.GlobalWorkerOptions.workerSrc = "/pdfjs/pdf.worker.min.mjs";

const TOKEN_REQUEST = "eeg-portal:token-request";
const TOKEN_RESPONSE = "eeg-portal:token";
const TOKEN_ERROR = "eeg-portal:token-error";

const origins = JSON.parse(document.body.dataset.origins || "[]");
const $ = (id) => document.getElementById(id);

// ---- Token ---------------------------------------------------------------

let cached = null; // { token, until }
let pending = null;

function portalOrigin() {
  // referrerPolicy="strict-origin" im Portal liefert dessen Herkunft als Referrer.
  try {
    const o = new URL(document.referrer).origin;
    if (origins.includes(o)) return [o];
  } catch { /* kein Referrer */ }
  return origins;
}

function requestToken() {
  if (window.parent === window) return Promise.reject(new Error("nicht-eingebettet"));
  if (pending) return pending;
  pending = new Promise((resolve, reject) => {
    const timer = setTimeout(() => done(new Error("zeitüberschreitung")), 10000);
    function done(err, value) {
      clearTimeout(timer);
      window.removeEventListener("message", onMsg);
      pending = null;
      err ? reject(err) : resolve(value);
    }
    function onMsg(ev) {
      if (ev.source !== window.parent || !origins.includes(ev.origin)) return;
      const d = ev.data;
      if (!d || typeof d !== "object") return;
      if (d.type === TOKEN_RESPONSE && typeof d.token === "string") {
        const ttl = Number(d.expires_in) || 300;
        cached = { token: d.token, until: Date.now() + Math.max(ttl - 30, 10) * 1000 };
        done(null, d.token);
      } else if (d.type === TOKEN_ERROR) {
        done(new Error("token-fehler-" + d.status));
      }
    }
    window.addEventListener("message", onMsg);
    for (const o of portalOrigin()) window.parent.postMessage({ type: TOKEN_REQUEST }, o);
  });
  return pending;
}

async function token(fresh = false) {
  if (!fresh && cached && Date.now() < cached.until) return cached.token;
  cached = null;
  return requestToken();
}

async function api(path, asBuffer = false) {
  for (let attempt = 0; attempt < 2; attempt++) {
    const res = await fetch(path, {
      headers: { Authorization: "Bearer " + (await token(attempt > 0)) },
      cache: "no-store",
    });
    if (res.status === 401 && attempt === 0) continue;
    if (!res.ok) throw new Error("http-" + res.status);
    return asBuffer ? res.arrayBuffer() : res.json();
  }
}

// ---- Liste ---------------------------------------------------------------

const euro = new Intl.NumberFormat("de-AT", { style: "currency", currency: "EUR" });
const fmtDate = (iso) => (iso && /^\d{4}-\d{2}-\d{2}$/.test(iso) ? iso.split("-").reverse().join(".") : iso || "");

function zeitraum(b) {
  if (!b.von) return fmtDate(b.datum);
  const [y, m] = b.von.split("-");
  const monthStart = b.von.endsWith("-01");
  const last = new Date(Number(y), Number(m), 0).getDate();
  if (monthStart && b.bis === `${y}-${m}-${String(last).padStart(2, "0")}`) {
    return new Date(Number(y), Number(m) - 1, 1).toLocaleDateString("de-AT", { month: "long", year: "numeric" });
  }
  return `${fmtDate(b.von)} – ${fmtDate(b.bis)}`;
}

function cell(text, cls) {
  const td = document.createElement("td");
  if (cls) td.className = cls;
  td.textContent = text;
  return td;
}

async function loadList() {
  const status = $("status");
  try {
    const data = await api("/api/belege");
    const tbody = $("tabelle").querySelector("tbody");
    tbody.replaceChildren();
    if (!data.belege.length) {
      status.textContent = "Für Sie sind keine Belege aus EEGFaktura vorhanden.";
      return;
    }
    for (const b of data.belege) {
      const tr = document.createElement("tr");
      tr.append(cell(zeitraum(b)));
      const art = document.createElement("td");
      const badge = document.createElement("span");
      badge.className = "badge " + b.art;
      badge.textContent = b.art === "gutschrift" ? "Gutschrift" : "Rechnung";
      art.append(badge);
      tr.append(art, cell(b.nummer), cell(euro.format(b.betrag_cent / 100), "r"));
      const act = document.createElement("td");
      act.className = "r";
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "link";
      btn.textContent = "Anzeigen";
      btn.addEventListener("click", () => openPdf(b));
      const dl = document.createElement("button");
      dl.type = "button";
      dl.className = "link";
      dl.textContent = "Herunterladen";
      dl.addEventListener("click", () => download(b));
      act.append(btn, " · ", dl);
      tr.append(act);
      tbody.append(tr);
    }
    status.hidden = true;
    $("tabelle").hidden = false;
  } catch (e) {
    status.classList.add("err");
    status.textContent = errorText(e);
  }
}

function errorText(e) {
  const m = String(e && e.message);
  if (m === "nicht-eingebettet") return "Diese Seite ist nur im Mitgliederportal verfügbar.";
  if (m === "zeitüberschreitung" || m.startsWith("token-fehler")) return "Anmeldung über das Mitgliederportal nicht möglich. Bitte die Seite neu laden.";
  return "Die Belege konnten nicht geladen werden. Bitte später erneut versuchen.";
}

// ---- PDF-Anzeige -----------------------------------------------------------

let doc = null;
let scale = 1.0;
let renderSeq = 0;
let current = null; // { beleg, blob } des angezeigten PDFs

function dateiname(b) {
  return `${b.art === "gutschrift" ? "Gutschrift" : "Rechnung"}_${b.nummer}.pdf`;
}

function speichern(blob, name) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}

// Herunterladen braucht "allow-downloads" in der iframe-Sandbox des Portals.
async function download(b) {
  try {
    const blob = current && current.beleg.nummer === b.nummer
      ? current.blob
      : new Blob([await api(`/api/belege/${encodeURIComponent(b.nummer)}/pdf`, true)], { type: "application/pdf" });
    speichern(blob, dateiname(b));
  } catch (e) {
    alertText("Das PDF konnte nicht heruntergeladen werden.");
  }
}

function alertText(msg) {
  const st = $("liste").hidden ? $("pdfstatus") : $("status");
  st.hidden = false;
  st.classList.add("err");
  st.textContent = msg;
}

async function openPdf(b) {
  $("liste").hidden = true;
  $("ansicht").hidden = false;
  $("titel").textContent = `${b.art === "gutschrift" ? "Gutschrift" : "Rechnung"} ${b.nummer}`;
  $("seiten").replaceChildren();
  const st = $("pdfstatus");
  st.hidden = false;
  st.classList.remove("err");
  st.textContent = "PDF wird geladen …";
  try {
    const buf = await api(`/api/belege/${encodeURIComponent(b.nummer)}/pdf`, true);
    // Kopie für den Download behalten: pdf.js übergibt den Puffer an seinen Worker.
    current = { beleg: b, blob: new Blob([buf.slice(0)], { type: "application/pdf" }) };
    if (doc) doc.destroy();
    doc = await pdfjsLib.getDocument({ data: new Uint8Array(buf), isEvalSupported: false }).promise;
    scale = fitScale(await doc.getPage(1));
    st.hidden = true;
    await renderAll();
  } catch (e) {
    st.classList.add("err");
    st.textContent = "Das PDF konnte nicht angezeigt werden.";
  }
}

function fitScale(page) {
  const avail = $("seiten").clientWidth - 24;
  const w = page.getViewport({ scale: 1 }).width;
  return Math.min(Math.max(avail / w, 0.5), 1.6);
}

async function renderAll() {
  const seq = ++renderSeq;
  const container = $("seiten");
  container.replaceChildren();
  const ratio = window.devicePixelRatio || 1;
  for (let i = 1; i <= doc.numPages; i++) {
    const page = await doc.getPage(i);
    if (seq !== renderSeq) return;
    const vp = page.getViewport({ scale });
    const canvas = document.createElement("canvas");
    canvas.width = Math.floor(vp.width * ratio);
    canvas.height = Math.floor(vp.height * ratio);
    canvas.style.width = Math.floor(vp.width) + "px";
    canvas.style.height = Math.floor(vp.height) + "px";
    container.append(canvas);
    await page.render({
      canvasContext: canvas.getContext("2d"),
      viewport: vp,
      transform: ratio !== 1 ? [ratio, 0, 0, ratio, 0, 0] : null,
    }).promise;
  }
}

function back() {
  renderSeq++;
  current = null;
  if (doc) { doc.destroy(); doc = null; }
  $("seiten").replaceChildren();
  $("ansicht").hidden = true;
  $("liste").hidden = false;
}

$("zurueck").addEventListener("click", back);
$("herunterladen").addEventListener("click", () => { if (current) download(current.beleg); });
$("groesser").addEventListener("click", () => { if (doc) { scale = Math.min(scale * 1.2, 4); renderAll(); } });
$("kleiner").addEventListener("click", () => { if (doc) { scale = Math.max(scale / 1.2, 0.3); renderAll(); } });

loadList();
