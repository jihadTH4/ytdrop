"use strict";
// YTDrop — the page talks only to the local engine (127.0.0.1) with the per-start token.

const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const ic = (n, cls = "") => `<svg class="icon ${cls}"><use href="#i-${n}"/></svg>`;

async function api(path, body) {
  const opt = { method: body === undefined ? "GET" : "POST", headers: { "X-YTDrop-Token": window.API_TOKEN } };
  if (body !== undefined) { opt.body = JSON.stringify(body); opt.headers["Content-Type"] = "application/json"; }
  let r;
  try { r = await fetch(path, opt); } catch (e) { throw new Error("البرنامج متوقف، أعد تشغيل YTDrop"); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || "حدث خطأ غير متوقع");
  return j;
}

function toast(msg, err) {
  const t = document.createElement("div");
  t.className = "toast" + (err ? " err" : "");
  t.innerHTML = ic(err ? "alert" : "check-circle", "sm") + `<span>${esc(msg)}</span>`;
  $("#toasts").appendChild(t);
  setTimeout(() => t.remove(), err ? 6000 : 3200);
}

// ---------- formatting ----------
// numbers like "47.7 MB" are wrapped in a left-to-right isolate so they don't scramble inside Arabic text
const iso = (s) => s ? "\u2066" + s + "\u2069" : "";
const sizeRaw = (b) => {
  if (!b || b <= 0) return "";
  const u = ["B", "KB", "MB", "GB"]; let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return (b >= 100 || i === 0 ? Math.round(b) : b.toFixed(1)) + " " + u[i];
};
const fmtSize = (b) => iso(sizeRaw(b));
const fmtSpeed = (b) => b ? iso(sizeRaw(b) + "/s") : "";
const fmtDur = (s) => {
  if (!s) return "";
  s = Math.round(s); const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60;
  return (h ? h + ":" + String(m).padStart(2, "0") : m) + ":" + String(x).padStart(2, "0");
};
const fmtETA = (s) => !s || s <= 0 ? "" : s < 60 ? s + " ث" : s < 3600 ? Math.round(s / 60) + " د" : Math.floor(s / 3600) + " س " + Math.round((s % 3600) / 60) + " د";
const fmtNum = (n) => n ? new Intl.NumberFormat("ar-EG-u-nu-latn", { notation: "compact" }).format(n) : "";
const qName = (q) => q === "audio" ? "صوت فقط" : q === "best" ? "أعلى جودة" : q + "p";
const LANGS = [["ar", "العربية"], ["en", "الإنجليزية"], ["fr", "الفرنسية"], ["tr", "التركية"], ["es", "الإسبانية"], ["de", "الألمانية"], ["ur", "الأردية"], ["fa", "الفارسية"], ["id", "الإندونيسية"]];
const langLabel = (c) => {
  const b = c.replace(/-orig$/, "");
  const f = LANGS.find(([k]) => k === b);
  if (f) return f[1];
  const p = S.probe && [...(S.probe.subs || []), ...(S.probe.autoSubs || [])].find((s) => s.code === c);
  return p ? p.name : c;
};

// ---------- state ----------
const S = { view: "home", drawer: false, state: null, jobs: [], filter: "all", url: "", probing: false, probe: null, probeErr: "", pick: null };
const cfg = () => (S.state && S.state.config) || {};

function go(v) {
  S.view = v; S.drawer = false;
  render(true, true);
  window.scrollTo({ top: 0 });
}

// ---------- theme ----------
function applyTheme(t) {
  let eff = t || "dark";
  if (eff === "auto") eff = matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  document.documentElement.dataset.theme = eff;
  try { localStorage.setItem("yd-theme", t || "dark"); } catch (e) { /* storage off */ }
  const b = $("#theme-btn"); if (b) b.innerHTML = ic(eff === "dark" ? "sun" : "moon");
}

// ---------- render ----------
const last = { view: "", fab: "", drawer: "" };
function render(force, animate) {
  const a = document.activeElement;
  const typing = a && a.tagName === "INPUT" && (a.closest("#view") || a.closest("#drawer-slot"));
  if (!force && typing && !S.probing) { renderChrome(); return; }
  const id = a && a.id, pos = a && a.selectionStart;
  const v = S.view === "queue" ? viewQueue() : viewHome();
  if (force || v !== last.view) {
    last.view = v;
    const el = $("#view");
    if (animate) { el.innerHTML = v; el.classList.remove("enter"); void el.offsetWidth; el.classList.add("enter"); }
    else patch(el, v);
  }
  const f = S.view === "home" && S.probe && S.pick && !S.probing ? fabHTML() : "";
  // patch when already shown so the slide-in animations don't replay on every click
  const put = (el, html) => { if (html && el.firstElementChild) patch(el, html); else el.innerHTML = html; };
  if (f !== last.fab) { last.fab = f; put($("#fab-slot"), f); }
  const d = S.drawer ? drawerHTML() : "";
  if (force || d !== last.drawer) {
    last.drawer = d; put($("#drawer-slot"), d);
  }
  if (id) { const n = document.getElementById(id); if (n && n !== document.activeElement) { n.focus(); try { n.setSelectionRange(pos, pos); } catch (e) { /* not a text input */ } } }
  renderChrome();
}

// patch updates only what changed (a percentage, a button) instead of rebuilding the whole page:
// pictures are not reloaded and nothing flickers while downloads tick every second.
const tpl = document.createElement("template");
const badImg = new Set(); // pictures that failed once are left out of later updates
function patch(el, html) {
  tpl.innerHTML = html;
  tpl.content.querySelectorAll("img").forEach((i) => { if (badImg.has(i.getAttribute("src"))) i.remove(); });
  morph(el, tpl.content);
}
function morph(cur, next) {
  const a = cur.childNodes, b = [...next.childNodes];
  for (let i = 0; i < b.length; i++) {
    const n = b[i], c = a[i];
    if (!c) { cur.appendChild(n); continue; }
    if (c.nodeType !== n.nodeType || c.nodeName !== n.nodeName) { cur.replaceChild(n, c); continue; }
    if (n.nodeType === 3) { if (c.nodeValue !== n.nodeValue) c.nodeValue = n.nodeValue; continue; }
    if (n.nodeType !== 1) continue;
    for (const at of [...c.attributes]) if (!n.hasAttribute(at.name)) c.removeAttribute(at.name);
    for (const at of n.attributes) if (c.getAttribute(at.name) !== at.value) c.setAttribute(at.name, at.value);
    if (c.tagName === "INPUT") { if (c !== document.activeElement && c.value !== n.value) c.value = n.value; continue; }
    morph(c, n);
  }
  while (a.length > b.length) cur.removeChild(cur.lastChild);
}

function renderChrome() {
  $$("#nav button").forEach((b) => b.classList.toggle("on", b.dataset.go === S.view));
  const on = $("#nav button.on"), pill = $("#nav-pill");
  if (on && pill) { pill.style.left = on.offsetLeft + "px"; pill.style.width = on.offsetWidth + "px"; }
  const active = S.jobs.filter((x) => x.status === "running" || x.status === "queued").length;
  const c = $("#nav-count"); if (c) { c.textContent = active; c.classList.toggle("hide", !active); }
  document.title = active ? `(${active}) YTDrop` : "YTDrop";
  renderBanners();
}

function renderBanners() {
  const st = S.state; if (!st) return;
  const u = st.update || {}, out = [];
  const ban = (icon, title, sub, btns = "") => `<div class="banner"><span class="bi">${ic(icon)}</span><div class="grow"><b>${title}</b><small>${sub}</small></div>${btns}</div>`;
  if (u.installing) out.push(ban("refresh", `جارٍ تثبيت التحديث ${esc(u.available && u.available.version)}… ${u.progress || 0}%`, "سيُعاد فتح البرنامج وتُستكمل التنزيلات تلقائياً"));
  else if (u.available) out.push(ban("sparkles", `إصدار جديد: ${esc(u.available.version)}`, u.needsAdmin ? "البرنامج مثبت لكل المستخدمين، فسيطلب ويندوز الإذن للتحديث" : st.config.autoUpdate && u.canSelf ? "سيُثبَّت تلقائياً بعد انتهاء التنزيلات الجارية" : "التحديث بضغطة واحدة", `<button class="btn fire sm" data-act="update-apply">تحديث الآن</button>`));
  if (st.os === "windows" && !st.installed && st.canInstall && !st.config.hideInstall)
    out.push(ban("install", "ثبّت YTDrop على جهازك", "اختصار على سطح المكتب وقائمة ابدأ، ومكان ثابت يتحدث فيه تلقائياً", `<button class="btn fire sm" data-act="install">تثبيت</button><button class="btn ghost sm" data-act="hide-install">لاحقاً</button>`));
  const t = st.tools || {};
  if (t.busy && !S.probing) out.push(ban("download", `تجهيز ${esc(t.busy)} (مرة واحدة فقط)`, `${fmtSize(t.done)} من ${fmtSize(t.total)}`));
  const html = out.join("");
  if ($("#banners").innerHTML !== html) $("#banners").innerHTML = html;
}

// ================= home =================
function dropHTML() {
  return `<form class="drop ${S.probing ? "busy" : ""}" id="url-form" autocomplete="off">
    ${ic("link", "lg")}
    <input id="url" type="url" inputmode="url" placeholder="الصق رابط فيديو أو قائمة تشغيل من يوتيوب…" value="${esc(S.url)}" spellcheck="false">
    <button type="button" class="paste" data-act="paste">${ic("paste", "sm")}<span>لصق</span></button>
    <button type="submit" class="go" title="فحص الرابط" ${S.probing ? "disabled" : ""}>${S.probing ? '<span class="spin"></span>' : ic("arrow")}</button>
  </form>`;
}

function viewHome() {
  if (S.probe && S.pick && !S.probing) {
    return `<div class="stage compact">${dropHTML()}</div>` + (S.probe.kind === "playlist" ? viewPlaylist(S.probe) : viewVideo(S.probe));
  }
  let h = `<div class="stage">
    <span class="kicker"><b></b>فيديو · قوائم تشغيل · ترجمة بأي لغة</span>
    <h1>الصق الرابط.<br><span class="grad">والباقي علينا.</span></h1>
    <p class="lead">اختر الجودة التي تريدها، والترجمة بلغتك، والمجلد الذي تحفظ فيه. بدون إعلانات وبدون تعقيد.</p>
    ${dropHTML()}`;
  if (S.probing) {
    const t = (S.state && S.state.tools) || {};
    const pct = t.total ? Math.min(100, Math.round(t.done * 100 / t.total)) : 0;
    h += `<div class="scan"><span class="bar ${t.busy ? "det" : ""}"><i ${t.busy ? `style="width:${pct}%"` : ""}></i></span>
      <span>${t.busy ? `تجهيز ${esc(t.busy)} لأول مرة… ${pct}%` : "نقرأ الجودات والترجمات المتاحة…"}</span></div>`;
  } else if (S.probeErr) {
    h += `<div class="oops">${ic("alert", "lg")}<div><b>تعذر قراءة الرابط</b><div>${esc(S.probeErr)}</div></div></div>`;
  }
  h += `</div>`;
  if (S.probing) return h;
  const done = S.jobs.filter((j) => j.status === "done").slice(0, 8);
  if (done.length) {
    h += `<div class="shelf"><div class="shelf-head"><h2>آخر ما نزّلته</h2><a data-go="queue">كل التنزيلات ←</a></div>
      <div class="shelf-row">${done.map((j) => `<div class="mini" data-job="${j.id}" data-op="open" title="${esc(j.title)}">
        <div class="ph">${ic(j.quality === "audio" ? "music" : "film", "xl")}${j.thumb ? `<img src="${esc(j.thumb)}" alt="" loading="lazy" referrerpolicy="no-referrer">` : ""}<span class="play">${ic("play", "lg")}</span></div><p>${esc(j.title)}</p></div>`).join("")}</div></div>`;
  } else {
    h += `<div class="trio"><div><b class="grad">١</b><span>انسخ رابط الفيديو من يوتيوب (مشاركة ← نسخ الرابط) والصقه في الأعلى.</span></div>
      <div><b class="grad">٢</b><span>اختر الجودة حتى 4K، أو صوتاً فقط، والترجمة بأي لغة.</span></div>
      <div><b class="grad">٣</b><span>يُحفظ في المجلد الذي تختاره، وتتابع كل شيء من «تنزيلاتي».</span></div></div>`;
  }
  return h;
}

function defaultPick(p) {
  const c = cfg();
  const pick = { quality: c.quality || "1080", lastVideo: "1080", audio: c.audioFormat || "mp3", format: c.container || "mp4",
    subs: [], subsOn: false, subAuto: c.subAuto !== false, subMode: c.subMode || "file", dir: c.downloadDir || "", sel: null, q: "" };
  if (p.kind === "video") {
    const hs = (p.qualities || []).map((q) => q.height);
    if (pick.quality !== "audio" && pick.quality !== "best") {
      const fit = hs.filter((h) => h <= +pick.quality);
      pick.quality = hs.length ? String(fit.length ? fit[0] : hs[hs.length - 1]) : "best";
    }
    for (const l of c.subLangs || []) {
      const w = (p.subs || []).find((s) => s.code === l || s.code.split("-")[0] === l);
      const a = (p.autoSubs || []).find((s) => s.code === l) || (p.autoSubs || []).find((s) => s.code === l + "-orig");
      if (w) pick.subs.push(w.code); else if (pick.subAuto && a) pick.subs.push(a.code);
    }
  } else {
    pick.sel = new Set(p.entries.map((e) => e.id || e.url));
    pick.subs = [...(c.subLangs || [])];
  }
  if (pick.quality !== "audio") pick.lastVideo = pick.quality;
  pick.subsOn = pick.subs.length > 0;
  return pick;
}

function sizeOf(p) {
  const P = S.pick;
  if (p.kind !== "video") return 0;
  if (P.quality === "audio") return p.audioSize ? p.audioSize * (P.audio === "mp3" ? 1.6 : 1) : 0;
  return ((p.qualities || []).find((q) => String(q.height) === P.quality) || {}).size || 0;
}

function stepQuality(p) {
  const P = S.pick, audio = P.quality === "audio";
  let rail;
  if (!audio) {
    const opts = p.kind === "video" && (p.qualities || []).length
      ? p.qualities.map((q) => ({ v: String(q.height), b: q.height + "p", s: q.size ? fmtSize(q.size) : (q.fps > 30 ? q.fps + "fps" : ""), e: (q.label || "") + (q.hdr ? " HDR" : "") }))
      : [["best", "الأفضل", "أعلى المتاح"], ["2160", "2160p", "4K"], ["1440", "1440p", "2K"], ["1080", "1080p", "Full HD"], ["720", "720p", "HD"], ["480", "480p", ""], ["360", "360p", ""]].map(([v, b, s]) => ({ v, b, s, e: "" }));
    rail = `<div class="rail">${opts.map((o) => `<div class="res ${P.quality === o.v ? "on" : ""}" data-q="${o.v}">${o.e ? `<em>${esc(o.e)}</em>` : ""}<b>${o.b}</b><small>${o.s || "&nbsp;"}</small></div>`).join("")}</div>
      <div class="subline">صيغة الملف <div class="tog" data-pk="format"><button data-v="mp4" class="${P.format === "mp4" ? "on" : ""}">MP4</button><button data-v="mkv" class="${P.format === "mkv" ? "on" : ""}">MKV</button></div>
      <span>${P.format === "mp4" ? "يعمل على كل الأجهزة" : "يحفظ الجودة الأصلية كما هي"}</span></div>`;
  } else {
    rail = `<div class="rail">${[["mp3", "MP3", "يعمل في كل مكان"], ["m4a", "M4A", "جودة أصلية، أصغر"]].map(([v, b, s]) => `<div class="res ${P.audio === v ? "on" : ""}" data-audio="${v}"><b>${b}</b><small>${s}</small></div>`).join("")}</div>`;
  }
  const vq = p.kind === "video" && (p.qualities || []).length ? p.qualities[0] : null;
  return `<div class="step"><div class="step-h"><span class="step-n">1</span><div><h3>ماذا تريد؟</h3><small>اختر الجودة، والحجم المعروض تقريبي</small></div></div>
    <div class="modes">
      <div class="mode ${!audio ? "on" : ""}" data-mode="video"><span class="mi">${ic("film", "lg")}</span><div><b>فيديو</b><small>${vq ? "حتى " + vq.height + "p" : "صوت وصورة"}</small></div></div>
      <div class="mode ${audio ? "on" : ""}" data-mode="audio"><span class="mi">${ic("music", "lg")}</span><div><b>صوت فقط</b><small>${p.audioSize ? fmtSize(p.audioSize * (P.audio === "mp3" ? 1.6 : 1)) : "MP3 / M4A"}</small></div></div>
    </div>${rail}</div>`;
}

function stepSubs(p) {
  const P = S.pick;
  const chip = (s) => `<span class="chip ${P.subs.includes(s.code) ? "on" : ""}" data-sub="${esc(s.code)}">${P.subs.includes(s.code) ? ic("check") : ""}${esc(s.name)}</span>`;
  let body = "";
  if (P.subsOn) {
    if (p.kind === "video") {
      const written = p.subs || [], autos = p.autoSubs || [];
      if (written.length) body += `<div class="lang-group"><span>مكتوبة من صاحب الفيديو</span><div class="chips">${written.map(chip).join("")}</div></div>`;
      if (autos.length) {
        const q = (P.q || "").trim().toLowerCase();
        const list = q ? autos.filter((s) => s.name.toLowerCase().includes(q) || (s.alt || "").toLowerCase().includes(q) || s.code.toLowerCase().startsWith(q))
          : autos.filter((s) => s.orig || ["ar", "en", "fr", "tr", "es", "de"].includes(s.code) || P.subs.includes(s.code));
        body += `<div class="lang-group"><span>${ic("sparkles", "sm")} ترجمة يوتيوب التلقائية · ${autos.length} لغة</span>
          <label class="lang-search">${ic("search", "sm")}<input id="lang-q" placeholder="ابحث عن أي لغة… عربي، English، Türkçe" value="${esc(P.q || "")}"></label>
          <div class="scroller"><div class="chips">${list.map(chip).join("") || '<span class="empty-note">لا توجد لغة بهذا الاسم</span>'}</div></div></div>`;
      }
      if (!written.length && !autos.length) body = `<div class="empty-note">لا توجد أي ترجمة لهذا الفيديو.</div>`;
    } else {
      body += `<div class="lang-group"><span>اللغات المطلوبة (تُنزَّل إن كانت متوفرة لكل فيديو)</span><div class="chips">${LANGS.map(([c, n]) => chip({ code: c, name: n })).join("")}</div></div>
        <div class="switch-big" data-pk-bool="subAuto"><div><b>استخدم الترجمة التلقائية</b><small>عند عدم وجود ترجمة مكتوبة يترجم يوتيوب آلياً</small></div><span class="sw ${P.subAuto ? "on" : ""}"></span></div>`;
    }
    if (P.quality !== "audio") body += `<div class="subline">طريقة الحفظ <div class="tog" data-pk="subMode"><button data-v="file" class="${P.subMode === "file" ? "on" : ""}">ملف SRT منفصل</button><button data-v="embed" class="${P.subMode === "embed" ? "on" : ""}">داخل الفيديو</button></div></div>`;
  }
  const count = P.subs.length ? P.subs.map(langLabel).slice(0, 3).join("، ") + (P.subs.length > 3 ? "…" : "") : "";
  return `<div class="step"><div class="step-h"><span class="step-n">2</span><div><h3>الترجمة</h3><small>${P.subsOn ? (count || "اختر لغة واحدة أو أكثر") : "بدون ترجمة"}</small></div></div>
    <div class="switch-big" data-act="subs-toggle"><div><b>أضف ترجمة</b><small>مكتوبة، أو مترجمة تلقائياً إلى العربية وأي لغة أخرى</small></div><span class="sw ${P.subsOn ? "on" : ""}"></span></div>
    ${P.subsOn ? `<div class="langs">${body}</div>` : ""}</div>`;
}

function stepFolder() {
  const P = S.pick, st = S.state || {}, c = cfg();
  const recent = (c.recentDirs || []).filter((d) => d !== P.dir && d !== c.downloadDir).slice(0, 4);
  const extra = [];
  if (P.dir !== c.downloadDir) extra.push(`<span class="chip" data-dir="${esc(c.downloadDir)}">${ic("refresh")}<span>الافتراضي</span></span>`);
  recent.forEach((d) => extra.push(`<span class="chip" data-dir="${esc(d)}" title="${esc(d)}">${ic("clock")}<span>${esc(d)}</span></span>`));
  return `<div class="step"><div class="step-h"><span class="step-n">3</span><div><h3>أين نحفظه؟</h3><small>${S.probe.kind === "playlist" && c.listFolder ? "داخل مجلد باسم القائمة" : "المجلد على جهازك"}</small></div></div>
    <div class="where"><label class="path">${ic("folder")}<input id="dir" value="${esc(P.dir)}" spellcheck="false"></label>
    ${st.canPick ? `<button class="btn" data-act="pick">${ic("folder", "sm")}تغيير</button>` : ""}</div>
    ${extra.length ? `<div class="chips recent">${extra.join("")}</div>` : ""}</div>`;
}

function viewVideo(p) {
  const nSubs = (p.subs || []).length, nAuto = (p.autoSubs || []).length;
  return `<div class="composer">
    <aside class="media">
      <div class="ph">${p.thumb ? `<img src="${esc(p.thumb)}" alt="" referrerpolicy="no-referrer">` : ""}${p.duration ? `<span class="dur">${fmtDur(p.duration)}</span>` : ""}</div>
      <div class="body"><h2>${esc(p.title)}</h2><div class="facts">
        ${p.channel ? `<span class="fact">${ic("user")}${esc(p.channel)}</span>` : ""}
        ${p.views ? `<span class="fact">${ic("eye")}${fmtNum(p.views)} مشاهدة</span>` : ""}
        ${p.uploaded ? `<span class="fact">${ic("calendar")}${esc(p.uploaded)}</span>` : ""}
        ${nSubs + nAuto ? `<span class="fact">${ic("cc")}${nSubs ? nSubs + " مكتوبة" : "تلقائية"}</span>` : ""}</div>
        ${p.listId ? `<div class="note"><span>${ic("list", "sm")} هذا الفيديو من قائمة تشغيل</span><button class="btn sm" data-act="as-list">نزّل القائمة</button></div>` : ""}
        ${p.live ? `<div class="note">${ic("alert", "sm")} بث مباشر: يمكن تنزيله بعد انتهائه</div>` : ""}</div>
    </aside>
    <div class="steps">${stepQuality(p)}${stepSubs(p)}${stepFolder()}</div></div>`;
}

function viewPlaylist(p) {
  const P = S.pick, n = P.sel.size, all = n === p.entries.length;
  const items = p.entries.map((e) => {
    const k = e.id || e.url;
    return `<div class="pli ${P.sel.has(k) ? "on" : ""}" data-sel="${esc(k)}"><span class="box">${ic("check")}</span><span class="n">${e.index}</span>
      <span class="ph">${e.thumb ? `<img src="${esc(e.thumb)}" alt="" loading="lazy" referrerpolicy="no-referrer">` : ""}</span>
      <div class="t"><b>${esc(e.title)}</b><small>${fmtDur(e.duration)}</small></div></div>`;
  }).join("");
  return `<div class="pl"><div class="pl-top"><span class="ph">${p.thumb ? `<img src="${esc(p.thumb)}" alt="" referrerpolicy="no-referrer">` : ic("list", "xl")}</span>
      <div class="pl-info"><span class="fact">${ic("list")}قائمة تشغيل</span><h2>${esc(p.title)}</h2>
      <div class="facts"><span class="fact">${p.entries.length} فيديو</span>${p.channel ? `<span class="fact">${ic("user")}${esc(p.channel)}</span>` : ""}<span class="fact hot">محدد ${n}</span></div></div>
      <button class="btn sm" data-act="sel-all">${all ? "إلغاء الكل" : "تحديد الكل"}</button></div>
    <div class="pl-items">${items}</div></div>
    <div class="composer pl-mode"><div class="steps">${stepQuality(p)}${stepSubs(p)}${stepFolder()}</div></div>`;
}

function fabHTML() {
  const p = S.probe, P = S.pick;
  const n = p.kind === "playlist" ? P.sel.size : 1;
  const size = fmtSize(sizeOf(p));
  const what = P.quality === "audio" ? "صوت " + P.audio.toUpperCase() : qName(P.quality) + " · " + P.format.toUpperCase();
  const subs = P.subsOn && P.subs.length ? " · ترجمة " + esc(P.subs.map(langLabel).slice(0, 2).join("، ")) + (P.subs.length > 2 ? "…" : "") : "";
  return `<div class="fab"><div class="sum"><b>${p.kind === "playlist" ? n + " فيديو" : esc(what)}</b>${p.kind === "playlist" ? " · " + esc(what) : ""}${size ? " · " + size : ""}${subs}</div>
    <button class="btn fire" data-act="download" ${n ? "" : "disabled"}>${ic("download")}${p.kind === "playlist" ? "نزّل " + n : "نزّل الآن"}</button></div>`;
}

async function doProbe(playlist) {
  const url = ($("#url") && $("#url").value.trim()) || S.url;
  if (!url) { toast("الصق رابطاً أولاً", true); return; }
  S.url = url; if (document.activeElement) document.activeElement.blur();
  S.probing = true; S.probe = null; S.pick = null; S.probeErr = ""; render(true);
  try {
    const p = await api("/api/probe", { url, playlist: !!playlist });
    S.probe = p; S.pick = defaultPick(p);
  } catch (e) { S.probeErr = e.message; }
  S.probing = false; render(true, true);
}

async function startDownload() {
  const p = S.probe, P = S.pick;
  const dir = ($("#dir") && $("#dir").value.trim()) || P.dir;
  const items = p.kind === "video" ? [{ id: p.id, url: p.url, title: p.title, thumb: p.thumb, duration: p.duration, channel: p.channel }]
    : p.entries.filter((e) => P.sel.has(e.id || e.url));
  const subs = P.subsOn ? P.subs : [];
  const usesAuto = p.kind === "video" ? subs.some((c) => !(p.subs || []).some((s) => s.code === c)) : P.subAuto;
  const btn = $("[data-act=download]"); if (btn) btn.disabled = true;
  try {
    const r = await api("/api/add", { items, playlist: p.kind === "playlist" ? p.title : "", dir, quality: P.quality, audio: P.audio,
      format: P.format, subs, subAuto: usesAuto, subMode: P.subMode });
    toast(r.added > 1 ? `أُضيف ${r.added} فيديو إلى تنزيلاتك` : "بدأ التنزيل");
    S.probe = null; S.url = ""; S.pick = null;
    await refresh();
    go("queue");
  } catch (e) { toast(e.message, true); if (btn) btn.disabled = false; }
}

// ================= downloads =================
function ring(pct) {
  const r = 24, c = 2 * Math.PI * r;
  return `<span class="ring"><svg viewBox="0 0 58 58"><circle class="bg" cx="29" cy="29" r="${r}"/><circle class="fg" cx="29" cy="29" r="${r}" stroke-dasharray="${c.toFixed(1)}" stroke-dashoffset="${(c * (1 - pct / 100)).toFixed(1)}"/></svg><b>${pct}%</b></span>`;
}

function itemHTML(j) {
  const pct = j.total ? Math.min(100, Math.floor(j.done * 100 / j.total)) : 0;
  const tags = [`<span class="tag hot">${j.quality === "audio" ? ic("music") + (j.audio || "mp3").toUpperCase() : ic("film") + esc(qName(j.quality))}</span>`];
  if (j.subs && j.subs.length) tags.push(`<span class="tag">${ic("cc")}${esc(j.subs.map(langLabel).join("، "))}${j.subMode === "embed" ? " · مدمجة" : ""}</span>`);
  if (j.playlist) tags.push(`<span class="tag">${ic("list")}${j.index ? j.index + " · " : ""}${esc(j.playlist)}</span>`);
  if (j.size) tags.push(`<span class="tag">${fmtSize(j.size)}</span>`);
  const b = (op, icon, title, cls = "") => `<button class="ibtn ${cls}" data-job="${j.id}" data-op="${op}" title="${title}">${ic(icon)}</button>`;
  let mid = "", acts = "", veil = "";
  switch (j.status) {
    case "running": {
      const dl = j.total && (!j.stage || j.stage.startsWith("تنزيل"));
      veil = dl ? ring(pct) : '<span class="spin"></span>';
      mid = `<div class="line ${dl ? "" : "indet"}"><i style="width:${pct}%"></i></div><div class="state"><span><b>${esc(j.stage || "يجهّز")}</b></span>
        <span>${j.total ? fmtSize(j.done) + " / " + fmtSize(j.total) : ""}${j.speed ? " · " + fmtSpeed(j.speed) : ""}${j.eta ? " · متبقٍ " + fmtETA(j.eta) : ""}</span></div>`;
      acts = b("pause", "pause", "إيقاف مؤقت") + b("cancel", "x", "إلغاء", "bad");
      break;
    }
    case "queued":
      veil = ic("clock", "lg");
      mid = `<div class="line wait"><i style="width:${pct}%"></i></div><div class="state"><span>في الدور${pct ? " · " + pct + "%" : ""}</span></div>`;
      acts = b("top", "up", "ابدأ به أولاً") + b("pause", "pause", "إيقاف مؤقت") + b("cancel", "x", "إلغاء", "bad");
      break;
    case "paused":
      veil = ic("pause", "lg");
      mid = `<div class="line wait"><i style="width:${pct}%"></i></div><div class="state"><span>متوقف مؤقتاً${pct ? " · " + pct + "%" : ""}</span><span>${j.total ? fmtSize(j.done) + " / " + fmtSize(j.total) : ""}</span></div>`;
      acts = `<button class="btn fire sm" data-job="${j.id}" data-op="resume">${ic("play", "sm")}استئناف</button>` + b("cancel", "x", "إلغاء", "bad");
      break;
    case "done":
      mid = `<span class="ok">${ic("check-circle", "sm")}جاهز${j.subFiles && j.subFiles.length ? " · " + j.subFiles.length + " ملف ترجمة" : ""}</span>`;
      acts = `<button class="btn sm" data-job="${j.id}" data-op="open">${ic("play", "sm")}تشغيل</button>` + b("reveal", "folder", "إظهار في المجلد") + b("remove", "trash", "إزالة من القائمة (الملف يبقى)");
      break;
    case "error":
      veil = ic("alert", "lg");
      mid = `<div class="bad">${ic("alert")}<span>${esc(j.error || "تعذر التنزيل")}</span></div>`;
      acts = `<button class="btn sm" data-job="${j.id}" data-op="retry">${ic("refresh", "sm")}إعادة المحاولة</button>` + b("remove", "trash", "إزالة", "bad");
      break;
    case "canceled":
      veil = ic("x", "lg");
      mid = `<div class="state"><span>أُلغي</span></div>`;
      acts = b("retry", "refresh", "تنزيل من جديد") + b("remove", "trash", "إزالة");
      break;
  }
  if (j.warning) mid += `<div class="warn">${ic("info")}<span>${esc(j.warning)}</span></div>`;
  return `<div class="item ${j.status}"><div class="ph" ${j.status === "done" ? `data-job="${j.id}" data-op="open"` : ""}>${veil ? "" : ic(j.quality === "audio" ? "music" : "film", "xl")}${j.thumb ? `<img src="${esc(j.thumb)}" alt="" loading="lazy" referrerpolicy="no-referrer">` : ""}${veil ? `<span class="veil">${veil}</span>` : ""}</div>
    <div class="main"><h4 title="${esc(j.title)}">${esc(j.title || j.url)}</h4><div class="tags">${tags.join("")}</div>${mid}</div>
    <div class="acts">${acts}</div></div>`;
}

function viewQueue() {
  const J = S.jobs, act = (j) => ["running", "queued", "paused"].includes(j.status);
  const cnt = { all: J.length, active: J.filter(act).length, done: J.filter((j) => j.status === "done").length, error: J.filter((j) => j.status === "error").length };
  const running = J.filter((j) => j.status === "running"), speed = running.reduce((a, j) => a + (j.speed || 0), 0);
  const list = J.filter((j) => S.filter === "all" || (S.filter === "active" ? act(j) : j.status === S.filter));
  const f = (k, t) => `<button data-filter="${k}" class="${S.filter === k ? "on" : ""}">${t}<i>${cnt[k]}</i></button>`;
  return `<div class="head"><div><h1>تنزيلاتي</h1><p>تستمر حتى لو أغلقت النافذة، وتُستكمل بعد إعادة تشغيل الجهاز.</p></div>
      <div class="stats"><div class="stat ${running.length ? "hot" : ""}"><b>${running.length}</b><small>يعمل الآن</small></div>
      <div class="stat"><b class="ltr">${speed ? fmtSpeed(speed) : "—"}</b><small>السرعة</small></div>
      <div class="stat"><b>${cnt.done}</b><small>مكتمل</small></div></div></div>
    ${J.length ? `<div class="toolbar"><div class="filters">${f("all", "الكل")}${f("active", "الجارية")}${f("done", "المكتملة")}${f("error", "تعذّرت")}</div>
      <div class="end">${cnt.active ? `<button class="btn sm" data-bulk="pauseall">${ic("pause", "sm")}إيقاف الكل</button><button class="btn sm" data-bulk="resumeall">${ic("play", "sm")}استئناف الكل</button>` : ""}
      ${cnt.done ? `<button class="btn ghost sm" data-bulk="clear">${ic("trash", "sm")}مسح المكتمل</button>` : ""}
      <button class="btn ghost sm" data-act="open-dir">${ic("folder", "sm")}المجلد</button></div></div>` : ""}
    <div class="list">${list.map(itemHTML).join("") || `<div class="void">${ic("download")}<h3>${J.length ? "لا شيء هنا" : "لا توجد تنزيلات بعد"}</h3>${J.length ? "" : `<div>الصق رابطاً في الصفحة الرئيسية لتبدأ.</div><button class="btn fire" data-go="home">${ic("plus", "sm")}تنزيل جديد</button>`}</div>`}</div>`;
}

// ================= settings drawer =================
const swRow = (key, on, title, sub) => `<div class="row click" data-set="${key}"><span>${title}${sub ? `<small>${sub}</small>` : ""}</span><span class="sw ${on ? "on" : ""}"></span></div>`;
const tog = (key, val, opts) => `<div class="tog" data-setseg="${key}">${opts.map(([v, t]) => `<button data-v="${v}" class="${String(val) === String(v) ? "on" : ""}">${t}</button>`).join("")}</div>`;

function drawerHTML() {
  const st = S.state; if (!st) return "";
  const c = st.config, t = st.tools || {}, u = st.update || {};
  return `<div class="scrim" data-act="close-drawer"></div><aside class="drawer">
    <div class="drawer-h"><h2>الإعدادات</h2><button class="round" data-act="close-drawer" title="إغلاق">${ic("x")}</button></div>
    <div class="sec"><h3>${ic("folder")}مجلد التنزيل الافتراضي</h3>
      <div class="where"><label class="path">${ic("folder")}<input id="set-dir" value="${esc(c.downloadDir)}" spellcheck="false"></label>
      ${st.canPick ? `<button class="btn sm" data-act="pick-default">تغيير</button>` : `<button class="btn sm" data-act="save-dir">حفظ</button>`}</div></div>
    <div class="sec"><h3>${ic("film")}عند فتح أي رابط</h3>
      <div class="row"><span>الجودة المختارة تلقائياً<small>أو أقرب جودة أقل منها</small></span></div>
      ${tog("quality", c.quality, [["best", "الأفضل"], ["2160", "4K"], ["1080", "1080"], ["720", "720"], ["480", "480"], ["audio", "صوت"]])}
      <div class="row"><span>صيغة الفيديو</span>${tog("container", c.container, [["mp4", "MP4"], ["mkv", "MKV"]])}</div>
      <div class="row"><span>صيغة الصوت</span>${tog("audioFormat", c.audioFormat, [["mp3", "MP3"], ["m4a", "M4A"]])}</div>
      <div class="row"><span>لغات الترجمة المختارة تلقائياً</span></div>
      <div class="chips">${LANGS.slice(0, 8).map(([k, n]) => `<span class="chip ${(c.subLangs || []).includes(k) ? "on" : ""}" data-setlang="${k}">${(c.subLangs || []).includes(k) ? ic("check") : ""}${n}</span>`).join("")}</div>
      ${swRow("subAuto", c.subAuto, "الترجمة التلقائية", "عند عدم وجود ترجمة مكتوبة")}
      <div class="row"><span>حفظ الترجمة</span>${tog("subMode", c.subMode, [["file", "ملف SRT"], ["embed", "داخل الفيديو"]])}</div></div>
    <div class="sec"><h3>${ic("gauge")}التنزيل</h3>
      <div class="row"><span>تنزيلات في نفس الوقت</span>${tog("parallel", c.parallel, [[1, "1"], [2, "2"], [3, "3"]])}</div>
      <div class="row"><span>حد السرعة<small>ميغابايت/ثانية</small></span>${tog("rateLimit", c.rateLimit || "", [["", "بلا حد"], ["1M", "1"], ["2M", "2"], ["5M", "5"], ["10M", "10"]])}</div>
      ${swRow("embedThumb", c.embedThumb, "صورة الغلاف داخل الملف")}
      ${swRow("embedMeta", c.embedMeta, "العنوان والقناة داخل الملف")}
      ${swRow("listFolder", c.listFolder, "مجلد خاص لكل قائمة تشغيل", "مع ترقيم الفيديوهات")}</div>
    <div class="sec"><h3>${ic("user")}حساب يوتيوب</h3>
      <div class="row"><span>للفيديوهات المقيدة بالعمر أو عند طلب التحقق<small>يُقرأ تسجيل دخولك من المتصفح على جهازك فقط. Firefox الأكثر توافقاً.</small></span></div>
      ${tog("cookies", c.cookies || "", [["", "بدون"], ["firefox", "Firefox"], ["edge", "Edge"], ["chrome", "Chrome"], ["brave", "Brave"]])}</div>
    <div class="sec"><h3>${ic("palette")}عام</h3>
      <div class="row"><span>المظهر</span>${tog("theme", c.theme || "dark", [["dark", "داكن"], ["light", "فاتح"], ["auto", "تلقائي"]])}</div>
      ${swRow("toasts", c.toasts, "إشعار عند اكتمال التنزيل")}
      ${st.os === "windows" ? swRow("autostart", st.autostart, "التشغيل مع ويندوز", "يستكمل التنزيلات بعد إعادة تشغيل الجهاز") : ""}</div>
    <div class="sec"><h3>${ic("refresh")}التحديثات</h3>
      ${swRow("autoUpdate", c.autoUpdate, "تحديث البرنامج تلقائياً", "عندما لا يكون هناك تنزيل جارٍ")}
      <div class="kv"><span>الإصدار</span><b>${esc(st.version)}</b><span>الحالة</span><span>${u.checking ? "يبحث…" : u.error ? `<span class="err-t">${esc(u.error)}</span>` : u.available ? "يوجد إصدار " + esc(u.available.version) : "أحدث إصدار"}</span></div>
      <div class="chips"><button class="btn sm" data-act="update-check">${ic("refresh", "sm")}بحث عن تحديث</button>
      ${u.available ? `<button class="btn fire sm" data-act="update-apply">تثبيت ${esc(u.available.version)}</button>` : ""}</div></div>
    <div class="sec"><h3>${ic("shield")}أدوات التنزيل</h3>
      <div class="chips"><span class="dot ${t.ytdlp ? "ok" : ""}">yt-dlp</span>${st.os === "windows" ? `<span class="dot ${t.ffmpeg ? "ok" : ""}">FFmpeg</span><span class="dot ${t.deno ? "ok" : ""}">Deno</span>` : ""}</div>
      <div class="row"><span><small>تُجهَّز تلقائياً من مصادرها الرسمية مع التحقق من بصمة كل ملف، وتُحدَّث يومياً.</small></span>
      <button class="btn sm" data-act="tools-update">${ic("refresh", "sm")}حدّث الآن</button></div>
      ${t.error ? `<div class="bad">${ic("alert")}<span>${esc(t.error)}</span></div>` : ""}</div>
    <p class="foot">YTDrop ${esc(st.version)} · <a data-href="https://github.com/${esc(st.repo)}">github.com/${esc(st.repo)}</a><br>نزّل فقط ما تملك حق تنزيله.</p>
  </aside>`;
}

async function saveSetting(obj) {
  try {
    S.state = await api("/api/settings", obj);
    if (obj.theme) applyTheme(obj.theme);
  } catch (e) { toast(e.message, true); }
  render(true);
}

// ================= events =================
document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-go],[data-act],[data-q],[data-audio],[data-mode],[data-pk] button,[data-pk-bool],[data-sub],[data-sel],[data-dir],[data-job],[data-bulk],[data-filter],[data-setseg] button,[data-set],[data-setlang],[data-href]");
  if (!el) return;
  const P = S.pick;
  if (el.dataset.go) { go(el.dataset.go); return; }
  if (el.dataset.href) { api("/api/openurl", { url: el.dataset.href }).catch((e) => toast(e.message, true)); return; }
  if (el.dataset.mode && P) {
    if (el.dataset.mode === "audio") { if (P.quality !== "audio") P.lastVideo = P.quality; P.quality = "audio"; } else P.quality = P.lastVideo || "best";
    render(true); return;
  }
  if (el.dataset.q !== undefined && P) { P.quality = P.lastVideo = el.dataset.q; render(true); return; }
  if (el.dataset.audio && P) { P.audio = el.dataset.audio; render(true); return; }
  if (el.parentElement && el.parentElement.dataset.pk && P) { P[el.parentElement.dataset.pk] = el.dataset.v; render(true); return; }
  if (el.dataset.pkBool && P) { P[el.dataset.pkBool] = !P[el.dataset.pkBool]; render(true); return; }
  if (el.dataset.sub !== undefined && P) { const c = el.dataset.sub, i = P.subs.indexOf(c); if (i >= 0) P.subs.splice(i, 1); else P.subs.push(c); render(true); return; }
  if (el.dataset.sel !== undefined && P) { const k = el.dataset.sel; if (P.sel.has(k)) P.sel.delete(k); else P.sel.add(k); render(true); return; }
  if (el.dataset.dir !== undefined && P) { P.dir = el.dataset.dir; render(true); return; }
  if (el.dataset.filter) { S.filter = el.dataset.filter; render(true); return; }
  if (el.dataset.bulk) { await api("/api/jobs/bulk", { op: el.dataset.bulk }).catch((e) => toast(e.message, true)); refresh(); return; }
  if (el.dataset.job) { try { await api("/api/job", { id: el.dataset.job, op: el.dataset.op }); } catch (e) { toast(e.message, true); } refresh(); return; }
  if (el.parentElement && el.parentElement.dataset.setseg) { const k = el.parentElement.dataset.setseg; saveSetting({ [k]: k === "parallel" ? +el.dataset.v : el.dataset.v }); return; }
  if (el.dataset.set) { const k = el.dataset.set; const cur = k === "autostart" ? S.state.autostart : cfg()[k]; saveSetting({ [k]: !cur }); return; }
  if (el.dataset.setlang) { const l = [...(cfg().subLangs || [])], k = el.dataset.setlang, i = l.indexOf(k); if (i >= 0) l.splice(i, 1); else l.push(k); saveSetting({ subLangs: l }); return; }
  switch (el.dataset.act) {
    case "paste":
      try { const t = await navigator.clipboard.readText(); if (t) { $("#url").value = t.trim(); doProbe(); } }
      catch (e) { $("#url").focus(); toast("اضغط Ctrl+V للصق الرابط", true); }
      break;
    case "subs-toggle":
      P.subsOn = !P.subsOn;
      if (P.subsOn && !P.subs.length && S.probe.kind === "video") { // a friendly start: Arabic if it exists in any form
        const w = (S.probe.subs || []).find((s) => s.code.startsWith("ar")), a = (S.probe.autoSubs || []).find((s) => s.code === "ar");
        if (w || a) P.subs.push((w || a).code);
      } else if (P.subsOn && !P.subs.length) P.subs.push("ar");
      render(true); break;
    case "as-list": S.url = S.probe.url.split("&")[0] + "&list=" + S.probe.listId; doProbe(true); break;
    case "sel-all": P.sel = P.sel.size === S.probe.entries.length ? new Set() : new Set(S.probe.entries.map((e) => e.id || e.url)); render(true); break;
    case "pick": { const r = await api("/api/pickfolder", { start: ($("#dir") || {}).value || P.dir }).catch(() => ({})); if (r.path) { P.dir = r.path; render(true); } break; }
    case "pick-default": { const r = await api("/api/pickfolder", { start: cfg().downloadDir }).catch(() => ({})); if (r.path) saveSetting({ downloadDir: r.path }); break; }
    case "save-dir": await saveSetting({ downloadDir: $("#set-dir").value }); toast("تم الحفظ"); break;
    case "open-dir": api("/api/openfolder", { path: cfg().downloadDir }).catch((e) => toast(e.message, true)); break;
    case "download": startDownload(); break;
    case "settings": S.drawer = true; render(true); break;
    case "close-drawer": S.drawer = false; render(true); break;
    case "theme": saveSetting({ theme: document.documentElement.dataset.theme === "dark" ? "light" : "dark" }); break;
    case "update-check":
      try { const u = await api("/api/update/check", {}); toast(u.available ? "يوجد إصدار جديد: " + u.available.version : "أنت على أحدث إصدار"); } catch (e) { toast(e.message, true); }
      refresh(); break;
    case "update-apply": try { await api("/api/update/apply", {}); toast("جارٍ تنزيل التحديث…"); waitRestart(); } catch (e) { toast(e.message, true); } refresh(); break;
    case "tools-update":
      el.disabled = true; el.innerHTML = '<span class="spin"></span>';
      try { await api("/api/tools/update", {}); toast("أداة التنزيل محدّثة"); } catch (e) { toast(e.message, true); }
      refresh(); render(true); break;
    case "install": try { await api("/api/install", {}); toast("جارٍ التثبيت… سيُفتح البرنامج من مكانه الجديد"); waitRestart(); } catch (e) { toast(e.message, true); } break;
    case "hide-install": saveSetting({ hideInstall: true }); break;
    case "close-modal": $("#modal").classList.add("hide"); api("/api/update/seen", {}).catch(() => {}); break;
  }
});

document.addEventListener("submit", (ev) => { if (ev.target.id === "url-form") { ev.preventDefault(); doProbe(); } });
document.addEventListener("paste", (ev) => {
  if (ev.target && ev.target.id === "url") setTimeout(() => { if (/^https?:\/\//.test($("#url").value.trim())) doProbe(); }, 30);
});
document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (t.id === "url") S.url = t.value;
  if (t.id === "dir" && S.pick) S.pick.dir = t.value;
  if (t.id === "lang-q" && S.pick) { S.pick.q = t.value; render(true); }
});
document.addEventListener("change", (ev) => { if (ev.target.id === "set-dir") saveSetting({ downloadDir: ev.target.value }); });
document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && S.drawer) { S.drawer = false; render(true); }
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "v" && S.view === "home" && document.activeElement.tagName !== "INPUT") { const u = $("#url"); if (u) u.focus(); }
});
// a picture that can't load (offline, removed video) is hidden instead of a broken icon
document.addEventListener("error", (ev) => { if (ev.target.tagName === "IMG") { badImg.add(ev.target.getAttribute("src")); ev.target.style.display = "none"; } }, true);
window.addEventListener("resize", renderChrome);

// after an update or install the engine restarts: reload when the new one answers
function waitRestart() {
  let n = 0;
  const t = setInterval(async () => {
    n++;
    try { const p = await (await fetch("/api/ping", { cache: "no-store" })).json(); if (p.version && S.state && p.version !== S.state.version) { clearInterval(t); location.reload(); } } catch (e) { /* restarting */ }
    if (n > 120) clearInterval(t);
  }, 1500);
}

async function refresh() {
  try {
    const [st, j] = await Promise.all([api("/api/state"), api("/api/jobs")]);
    S.state = st; S.jobs = j.jobs || [];
    if (st.update && st.update.justUpdated && $("#modal").classList.contains("hide") && !S.seenNotes) {
      S.seenNotes = true;
      $("#modal").innerHTML = `<div class="card"><h2>${ic("sparkles")} أهلاً بالإصدار ${esc(st.version)}</h2><div class="notes">${esc(st.update.notes || "تحسينات وإصلاحات.")}</div>
        <div class="card-end"><button class="btn fire" data-act="close-modal">رائع</button></div></div>`;
      $("#modal").classList.remove("hide");
    }
    render(false);
  } catch (e) { /* engine restarting */ }
}

// poll fast only while something is downloading or being prepared; slow down when idle or hidden
function busy() {
  const t = S.state && S.state.tools, u = S.state && S.state.update;
  return S.probing || (t && t.busy) || (u && u.installing) || S.jobs.some((j) => j.status === "running");
}
async function loop() {
  if (!document.hidden) await refresh();
  setTimeout(loop, busy() ? 1000 : document.hidden ? 5000 : 2500);
}
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });

(function init() {
  try { applyTheme(localStorage.getItem("yd-theme") || "dark"); } catch (e) { applyTheme("dark"); }
  render(true, true); // the page appears at once; data fills in a moment later
  const u = $("#url"); if (u) u.focus();
  refresh().then(() => { applyTheme(cfg().theme || "dark"); render(true); setTimeout(loop, 1000); });
})();
