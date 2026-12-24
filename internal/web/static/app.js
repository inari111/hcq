"use strict";

const params = new URLSearchParams(location.search);
const token = params.get("token") || "";
// org: 表示中の org（"" は all）。sel と drafts の key は "org/id"（id はキューの中でしか一意でない）
const state = { org: params.get("org") || "", orgs: [], items: [], sel: null, showAll: false, detail: null, drafts: {}, commentMode: null };
// view: 表示中の一覧（queue / requests / plans）。進行中とプランの状態は view ごとに持つ
const VIEWS = [["queue", "キュー"], ["requests", "進行中"], ["plans", "プラン"], ["board", "ボード"]];
state.view = VIEWS.some(([v]) => v === params.get("view")) ? params.get("view") : "queue";
state.req = { list: [], unlinked: [], hcError: "", rexError: "", enabled: true, sel: null, all: false, loaded: false, timelineOpen: new Set() };
state.plan = { list: [], sel: null, all: false, loaded: false };
// board: sel は選んだカードの key。open は詳細を開いているか。item は、依頼のカードの詳細の中で開いた項目（"org/id"）
state.board = { cards: [], hidden: 0, childErrors: {}, sel: null, open: false, item: null, foldOpen: false, loaded: false };
const keyOf = (it) => `${it.org}/${it.id}`;
// Rex で動く org で、届かなかったものを送り直したときに出す文
const REQUEUED = "待ち受けがもう一度知らせるように戻した";

const $ = (sel) => document.querySelector(sel);
const el = (tag, attrs = {}, ...children) => {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v);
  }
  for (const c of children) if (c != null) e.append(c);
  return e;
};

async function api(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    headers: { "X-Hcq-Token": token, "Content-Type": "application/json", ...(opts.headers || {}) },
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(data.error || res.statusText), { status: res.status });
  return data;
}

function toast(msg) {
  const t = $("#toast");
  t.textContent = msg;
  t.classList.add("show");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => t.classList.remove("show"), 2500);
}

function itemPath(it) {
  return `/api/orgs/${encodeURIComponent(it.org)}/items/${encodeURIComponent(it.id)}`;
}

function evidenceURL(it, name) {
  return `${itemPath(it)}/evidence/${encodeURIComponent(name)}?token=${encodeURIComponent(token)}`;
}

function selItem() {
  if (state.view === "board") return boardItem();
  return state.items.find((i) => keyOf(i) === state.sel) ?? null;
}

async function loadList() {
  const org = state.org;
  const q = new URLSearchParams();
  if (org) q.set("org", org);
  if (state.showAll) q.set("all", "1");
  try {
    const data = await api(`/api/items?${q}`);
    if (org !== state.org) return; // 切り替える前に読み始めた一覧
    state.queueSource = data.items;
    orderQueue();
    state.orgs = data.orgs;
    state.queueOrgs = data.queue_orgs || data.orgs;
    renderWaitStopped(data.wait_stopped || []);
    renderOrgs();
    const mine = state.items.filter((i) => i.turn === "user").length;
    const theirs = state.items.filter((i) => i.turn === "agent").length;
    state.queueCount = `あなたの番 ${mine} · AI 対応中 ${theirs}`;
    renderViews();
    if (state.view !== "queue") return;
    if (!selItem()) state.sel = state.items[0] ? keyOf(state.items[0]) : null;
    renderList();
    // 選んだままの項目も読み直す。AI が選択肢を差し替えたのに古い詳細が残ると、1〜9 が見ていない選択肢を送る
    if (state.sel) await loadDetail();
    if (!state.sel) { state.detail = null; renderDetail(); }
  } catch (e) {
    if (org && org === state.org && /キューが無い/.test(e.message)) {
      toast(`org ${org} のキューが無いので all に戻した`);
      setOrg("");
      return;
    }
    toast(`読み込めない: ${e.message}`);
  }
}

function setOrg(org) {
  state.org = org;
  const u = new URL(location.href);
  if (org) u.searchParams.set("org", org); else u.searchParams.delete("org");
  history.replaceState(null, "", u);
  renderOrgs();
  loadList();
  loadRequests();
  loadPlans();
  loadBoard();
}

// switchOrg は all, org1, org2 ... の並びで delta だけ動かす
function switchOrg(delta) {
  const scopes = ["", ...state.orgs];
  const i = Math.max(0, scopes.indexOf(state.org));
  setOrg(scopes[(i + delta + scopes.length) % scopes.length]);
}

$("#orgs").onchange = (ev) => { setOrg(ev.target.value); ev.target.blur(); };
$(".hint").onclick = () => $("#help").showModal();

function renderOrgs() {
  const nav = $("#orgs");
  const orgs = ["", ...state.orgs];
  if (state.org && !orgs.includes(state.org)) orgs.push(state.org);
  if (nav.length !== orgs.length || orgs.some((org, i) => nav.options[i].value !== org)) {
    nav.replaceChildren(...orgs.map(org => el("option", { value: org }, org || "すべての org")));
  }
  nav.value = state.org;
  document.title = `hcq · ${state.org || "all"}`;
}

async function loadDetail() {
  const it = selItem();
  if (!it) return;
  const key = keyOf(it);
  try {
    const next = await api(itemPath(it));
    if (state.sel !== key) return; // 読んでいる間に選び直した
    // 中身が同じなら描き直さない。描き直すと、書きかけのコメント欄（IME の変換中も）と再生中の動画が初めに戻る
    if (state.detail && JSON.stringify(next) === JSON.stringify(state.detail)) return;
    state.detail = next;
  } catch (e) {
    if (state.sel !== key) return;
    state.detail = null;
    toast(e.message);
  }
  renderDetail();
}

// renderWaitStopped は、待ち受け（hcq wait）が動いていない org を、見出しの下に出す。
// 待ち受けは、司令塔が知らせを受け取ってからそのターンを終えるまでのあいだも動いていない
function renderWaitStopped(orgs) {
  const p = $("#wait-stopped");
  p.hidden = orgs.length === 0;
  p.textContent = orgs.length ? `待ち受けが動いていない: ${orgs.join(", ")}（回答は、司令塔の今のターンが終わると届く。司令塔が止まっているなら届かない）` : "";
}

// noticeTag は、Rex で動く org の届けについて、一覧の行に付ける印（notice は hcq が決めた区分）
function noticeTag(notice) {
  if (notice === "unread") return el("span", { class: "tag warn" }, "司令塔が未読");
  if (notice === "queued") return el("span", { class: "tag queued" }, "知らせる前");
  return null;
}

function deliveryTag(it) {
  const d = it.delivery;
  if (!d) return null;
  if (d.state === "undelivered") return el("span", { class: "tag warn" }, "未配達");
  if (d.state === "delivered") return el("span", { class: "tag ok" }, "配達済み");
  return noticeTag(it.notice);
}

// deliveryNote は、項目の届けについて詳細に出す行
function deliveryNote(it) {
  const d = it.delivery;
  if (!d) return null;
  if (d.state === "undelivered") return el("p", { class: "undelivered" }, `届いていない: ${d.error}（d で送り直す）`);
  if (it.notice === "unread") return el("p", { class: "undelivered" }, `司令塔に知らせたが、まだ読まれていない（知らせ ${d.attempts} 回 · 最後は ${new Date(d.at).toLocaleTimeString("ja-JP")}）`);
  if (it.notice === "queued") return el("p", { class: "kv" }, "司令塔には、待ち受け（hcq wait）がこれから知らせる");
  return null;
}

// 先頭の項目が優先度の高い org から並べ、移動・回答後の選択もこの順にする。
state.grouped = params.get("order") !== "priority";
state.queueSource = [];
function orderQueue() {
  state.groups = new Map();
  for (const it of state.queueSource) {
    if (!state.groups.has(it.org)) state.groups.set(it.org, []);
    state.groups.get(it.org).push(it);
  }
  state.items = state.grouped ? [...state.groups.values()].flat() : state.queueSource;
}

function setQueueOrder(grouped) {
  state.grouped = grouped;
  const url = new URL(location.href);
  if (grouped) url.searchParams.delete("order");
  else url.searchParams.set("order", "priority");
  history.replaceState(null, "", url);
  orderQueue();
  renderList();
}

function renderList() {
  if (state.view === "board") return renderBoard();
  if (state.view === "requests") return renderRequestList();
  if (state.view === "plans") return renderPlanList();
  const list = $("#list");
  list.replaceChildren();
  list.append(el("div", { class: "queue-tools" },
    el("strong", {}, "確認事項"),
    ...[[true, "org 別"], [false, "優先度順"]].map(([grouped, label]) =>
      el("button", { type: "button", "aria-pressed": String(grouped === state.grouped),
        onclick: () => setQueueOrder(grouped) }, label))));
  if (state.items.length === 0) {
    const noQueue = state.org && state.queueOrgs && !state.queueOrgs.includes(state.org);
    list.append(el("p", { class: "empty pad" }, noQueue ? `${state.org} はキューを使っていない` : "キューは空です"));
    return;
  }
  for (const it of state.items) {
    const group = state.groups.get(it.org);
    if (state.grouped && group[0] === it) {
      list.append(el("h2", { class: "queue-org" }, it.org, el("span", {}, String(group.length))));
    }
    const row = el("div", { class: `row${keyOf(it) === state.sel ? " sel" : ""}${it.status !== "open" ? " done" : ""}${it.turn === "agent" ? " theirs" : ""}`, onclick: () => select(keyOf(it)) },
      el("div", { class: "meta" },
        el("span", { class: `pri ${it.priority}` }, it.priority),
        state.grouped || state.org ? null : el("span", { class: "org" }, it.org),
        el("span", {}, it.type),
        el("span", {}, it.area),
        it.status !== "open" ? el("span", { class: "tag" }, it.status) : null,
        it.turn === "agent" ? el("span", { class: "tag" }, "AI 対応中") : null,
        it.turn === "user" && it.thread?.length ? el("span", { class: "tag reply" }, "AI から返事") : null,
        deliveryTag(it),
        it.brain ? el("span", { class: "tag" }, "brain") : null),
      el("div", { class: "title" }, it.title));
    row.prepend(el("span", { class: "type-icon" }, icon(it.type)));
    list.append(row);
  }
  revealSel(list, ".row.sel", state.sel);
}

// revealSel は、一覧で選んでいる行を、見えるところまで動かす。動かすのは、表示・org・選んだもの・一覧の中身や幅を変える切り替え
// （回答済みの表示、後回しの表示、ボードの詳細）が変わったときだけにする。
// 一覧は一定の間隔で読み直して描き直すので、そのたびに動かすと、スクロールして下のほうの行（新しい項目は同じ優先度の中で下に並ぶ）を
// 見ていても、選んでいる行のところへ戻される
function revealSel(list, selector, key) {
  const shown = [state.view, state.org, state.grouped, key, state.showAll, state.req.all, state.plan.all, state.board.foldOpen, state.board.open].join(" ");
  const row = list.querySelector(selector);
  if (!row || list.dataset.revealed === shown) return;
  list.dataset.revealed = shown;
  row.scrollIntoView({ block: "nearest" });
}

function renderDetail() {
  if (state.view === "board") return renderBoardDetail();
  if (state.view === "requests") return renderRequestDetail();
  if (state.view === "plans") return renderPlanDetail();
  renderItemDetail();
}

// renderItemDetail は、項目の詳細（state.detail）を出す。キューの表示と、ボードで開いた項目で使う
function renderItemDetail() {
  const d = $("#detail");
  // 書いている途中のコメント欄は、同じ項目を描き直したあとも、フォーカスとカーソルの位置を戻す。
  // 戻さないと、続けて打った文字が 1 文字のキー（a・1〜9・s など）として効き、回答が送られる
  const old = document.activeElement?.id === "comment" ? document.activeElement : null;
  const typing = old && { key: old.dataset.key, start: old.selectionStart, end: old.selectionEnd, scroll: old.scrollTop };
  d.replaceChildren();
  const it = state.detail;
  if (!it) { d.append(el("p", { class: "empty" }, "項目を選んでください")); return; }
  d.append(el("div", { class: "meta" },
    el("span", { class: `pri ${it.priority}` }, it.priority), " ", el("span", { class: "org" }, it.org), " · ", it.type, " · ", it.area, " · from ", it.from || "（なし）", " · ", new Date(it.created_at).toLocaleString("ja-JP")));
  d.append(el("h1", {}, it.title));
  if (it.summary) d.append(el("p", { class: "summary" }, it.summary));

  if (it.answer) {
    const a = it.answer;
    d.append(el("p", { class: "answer" }, `回答: ${a.action}${a.choice ? " " + a.choice : ""}${a.comment ? " — " + a.comment : ""}（${a.via === "cli-agent" ? "エージェントが hcq answer で記録" : a.via || ""} ${new Date(a.at).toLocaleString("ja-JP")}）`));
  }
  const note = deliveryNote(it);
  if (note) d.append(note);

  if (it.thread?.length) {
    const th = el("div", { class: "thread" }, el("h3", {}, "やり取り"));
    const names = { summary: "要約", options: "選択肢", recommend: "推奨", body: "本文", evidence: "証跡", links: "リンク" };
    for (const e of it.thread) {
      const who = e.role === "agent" ? (e.from || it.from || "AI") : "あなた";
      const changed = e.changed?.length ? `（${e.changed.map((c) => names[c] || c).join("・")}を直した）` : "";
      th.append(el("div", { class: "who" }, `${who} · ${new Date(e.at).toLocaleString("ja-JP")}${changed}`), el("p", { class: "text" }, e.text));
    }
    if (it.turn === "agent") th.append(el("p", { class: "waiting" }, "AI 対応中（返事を待っている）"));
    d.append(th);
  }

  if (it.options?.length) {
    const ul = el("ul", { class: "options" });
    it.options.forEach((o, i) => {
      const pred = it.brain_prediction?.choice === o.key ? `（brain 予測${it.brain_prediction.why ? ": " + it.brain_prediction.why : ""}）` : "";
      ul.append(el("li", { class: o.recommended ? "rec" : "" }, el("kbd", {}, String(i + 1)), `${o.key}: ${o.label}${o.recommended ? "（推奨）" : ""}${pred}`));
    });
    d.append(ul);
  }

  if (it.copy) d.append(el("h3", {}, "コマンド・文案（y でコピー）"), el("pre", { class: "copy" }, it.copy));
  if (it.body) d.append(el("div", { class: "body" }, it.body));

  if (it.evidence?.length) {
    const ev = el("div", { class: "evidence" }, el("h3", {}, "証跡"));
    for (const name of it.evidence) {
      const url = evidenceURL(it, name);
      if (/\.(png|jpe?g|gif|webp)$/i.test(name)) ev.append(el("img", { src: url, alt: name }));
      else if (/\.(mp4|webm|mov)$/i.test(name)) ev.append(el("video", { src: url, controls: "", preload: "metadata" }));
      ev.append(el("a", { href: url, target: "_blank", rel: "noopener" }, name));
    }
    d.append(ev);
  }

  if (it.links?.length) {
    const ul = el("ul");
    for (const l of it.links) {
      ul.append(el("li", {}, /^https?:\/\//.test(l) ? el("a", { href: l, target: "_blank", rel: "noopener noreferrer" }, l) : l));
    }
    d.append(el("h3", {}, "リンク"), ul);
  }

  if (it.status === "open") {
    const keys = [];
    if (it.type === "decision") keys.push("1〜9 選ぶ");
    if (it.primary_action) keys.push(`a ${it.primary_action}`);
    if (it.negative_action) keys.push(`r ${it.negative_action}`);
    keys.push("m AI に返す", "c コメント", "s 後回し");
    d.append(el("p", { class: "actions" }, ...keys.map(key => el("span", {}, el("kbd", {}, key.split(" ")[0]), key.slice(key.indexOf(" ") + 1)))));
    // コメント欄は、キーを押さなくても書けるように最初から出す。フォーカスは当てない。
    // 当てると、項目を開いた直後の j・k・a などが、キーではなく文字として欄に入るため
    const dk = keyOf(it);
    const ta = el("textarea", { id: "comment", "data-key": dk, placeholder: commentPlaceholder() });
    ta.value = state.drafts[dk] || "";
    ta.addEventListener("input", () => { state.drafts[dk] = ta.value; });
    ta.addEventListener("keydown", onCommentKey);
    ta.addEventListener("blur", onCommentBlur);
    // Vimium などの拡張は m をページより先に取るので、m が届かなくても AI に返せるようにボタンを置く。
    // コメント欄の後ろに置き、コメント欄から Tab で移って Enter で押せるようにする
    d.append(el("div", { class: "compose" }, ta,
      el("p", { class: "buttons" }, el("button", { type: "button", onclick: () => startReply(it) }, "AI に返す"))));
    if (typing?.key === dk) {
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(typing.start, typing.end);
      ta.scrollTop = typing.scroll;
    }
  }
}

// commentPlaceholder は、コメント欄の薄字。commentMode（⌘+Enter で何をするか）ごとに変える
function commentPlaceholder() {
  if (state.commentMode === "reject") return "差し戻す理由（⌘+Enter で送る。Esc でキー操作に戻る）";
  if (state.commentMode === "reply") return "AI に返すコメント（項目は開いたまま。⌘+Enter か「AI に返す」ボタンで送る。Esc でキー操作に戻る）";
  return "コメント（次の回答に付く。回答せずに返すときは「AI に返す」。Esc でキー操作に戻る）";
}

// focusComment は、コメント欄にフォーカスを移す（c・r・m・「AI に返す」ボタン）。mode は ⌘+Enter で何をするか。
// 詳細は描き直さない。描き直すと、再生中の動画が初めに戻るため
function focusComment(mode) {
  state.commentMode = mode;
  const ta = $("#comment");
  if (!ta) return;
  ta.placeholder = commentPlaceholder();
  ta.focus();
}

// resetCommentMode は、⌘+Enter の送り先と薄字を、ふつうのコメント（次の回答に付く）に戻す。書いたコメントは消さない
function resetCommentMode() {
  state.commentMode = null;
  const ta = $("#comment");
  if (ta) ta.placeholder = commentPlaceholder();
}

// leaveComment は、コメント欄からフォーカスを外し、1 文字のキーが効くように戻す。⌘+Enter の送り先も、次の回答に付ける形に戻す
function leaveComment() {
  resetCommentMode();
  $("#comment")?.blur();
}

// onCommentBlur は、欄の外をクリックしたときや、拡張が Esc を先に取ったときにも、⌘+Enter の送り先を戻す。
// 戻さないと、あとで欄をクリックして書いた ⌘+Enter で、気づかずに差し戻すか AI に返す。
// 詳細の描き直しでも欄は一度外れるので、すぐには戻さない。描き直しがフォーカスを欄に戻していれば、送り先を残す
function onCommentBlur() {
  setTimeout(() => {
    if (document.activeElement?.id !== "comment") resetCommentMode();
  }, 0);
}

function select(key) {
  if (state.sel === key) return;
  state.sel = key;
  state.commentMode = null;
  renderList();
  loadDetail();
}

function move(delta) {
  if (state.view === "board") return moveCard(delta);
  if (state.view === "requests") return moveIn(state.req, state.req.list, reqKey, delta);
  if (state.view === "plans") return moveIn(state.plan, state.plan.list, (p) => p.path, delta);
  if (!state.items.length) return;
  const i = state.items.findIndex((x) => keyOf(x) === state.sel);
  const n = Math.min(state.items.length - 1, Math.max(0, i + delta));
  select(keyOf(state.items[n]));
}

async function answer(action, choice) {
  const it = state.detail;
  if (!it || it.status !== "open") return;
  const dk = keyOf(it);
  const comment = (state.drafts[dk] || "").trim();
  try {
    // seen は見ていた詳細のやり取りの件数。その後に AI が項目を直していたら、サーバーが 409 で断る
    const res = await api(`${itemPath(it)}/answer`, {
      method: "POST", body: JSON.stringify({ action, choice, comment, seen: it.thread?.length ?? 0 }),
    });
    delete state.drafts[dk];
    state.commentMode = null;
    toast(res.delivery?.state === "undelivered" ? `回答した（未配達: ${res.delivery.error}）` : `回答した: ${action}${choice ? " " + choice : ""}`);
    // ボードでは、回答したカードを選んだまま読み直す（カードは作業中か要確認の列に移る）
    if (state.view === "board") { state.detail = null; itemChanged(); return; }
    const i = state.items.findIndex((x) => keyOf(x) === dk);
    // 回答で org の順番が変わっても、直前に見えていた次の項目へ進む。
    const next = state.items[i + 1] ?? state.items[i - 1];
    if (!state.showAll && state.sel === dk && next) state.sel = keyOf(next);
    state.detail = null;
    await loadList();
  } catch (e) {
    toast(e.message);
    if (e.status === 409) loadList(); // 回答済みか、AI が直した。loadList が詳細も読み直す
  }
}

// startReply は m と「AI に返す」ボタンの動き。下書きがあればすぐ AI に返し、無ければ AI に返すコメントを書くようにコメント欄に移る
function startReply(it) {
  if ((state.drafts[keyOf(it)] || "").trim()) reply();
  else focusComment("reply");
}

// reply は下書きのコメントを AI に返す。項目は一覧に残り、AI の番になる
async function reply() {
  const it = state.detail;
  if (!it || it.status !== "open") return;
  const dk = keyOf(it);
  const comment = (state.drafts[dk] || "").trim();
  if (!comment) { toast("AI に返すコメントが空"); return; }
  try {
    const res = await api(`${itemPath(it)}/reply`, { method: "POST", body: JSON.stringify({ comment }) });
    delete state.drafts[dk];
    state.commentMode = null;
    // 返したあとはキー操作に戻す。欄にフォーカスが残ると、描き直したあともフォーカスが戻り、続けて押した j などが欄に入る
    if ($("#comment")?.dataset.key === dk) leaveComment();
    const st = res.delivery?.state;
    toast(st === "undelivered" ? `AI に返した（未配達: ${res.delivery.error}）` : st === "no-target" ? "コメントを残した（from が空なので送っていない）" : "AI に返した（項目は開いたまま）");
    state.detail = null;
    await itemChanged(); // 項目は一覧に残るので、loadList が詳細も読み直す（ボードでは loadBoard が読み直す）
  } catch (e) {
    toast(e.message);
    if (/回答済み/.test(e.message)) loadList().then(loadDetail);
  }
}

async function post(path, body = {}) {
  try {
    return await api(path, { method: "POST", body: JSON.stringify(body) });
  } catch (e) {
    toast(e.message);
    return null;
  }
}

function onCommentKey(ev) {
  if (ev.isComposing) return;
  // Esc は欄を出るだけにする。欄は消さず、書いたコメントも残す
  if (ev.key === "Escape") {
    ev.preventDefault();
    leaveComment();
    return;
  }
  if (ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) {
    ev.preventDefault();
    const it = state.detail;
    if (state.commentMode === "reject" && it?.negative_action) answer(it.negative_action);
    else if (state.commentMode === "reply") reply();
    else {
      leaveComment();
      if (ev.target.value.trim()) toast("コメントを下書きにした。次の回答に付く");
    }
  }
}

document.addEventListener("keydown", async (ev) => {
  if (ev.target.matches?.("textarea, input, select") || ev.isComposing) return;
  if (ev.metaKey || ev.ctrlKey || ev.altKey) return;
  const it = state.detail;
  const k = ev.key;
  if (k === "j") move(1);
  else if (k === "k") move(-1);
  else if (k === "?") $("#help").showModal();
  else if (k === "]") switchOrg(1);
  else if (k === "[") switchOrg(-1);
  else if (k === "v" || k === "V") switchView(k === "v" ? 1 : -1);
  else if (k === "Tab") { ev.preventDefault(); toggleAll(); }
  else if (state.view === "board") onBoardKey(ev, it);
  else if (state.view !== "queue") onProgressKey(ev);
  else if (it) onItemKey(ev, it);
});

// itemChanged は、項目を変えたあとに読み直す。ボードでは、カードの列も変わるので、ボードも読み直す
async function itemChanged() {
  if (state.view === "board") loadBoard();
  await loadList();
}

// onItemKey は、詳細に出している項目へのキー。キューの表示と、ボードで開いた項目で使う
async function onItemKey(ev, it) {
  const k = ev.key;
  if (/^[1-9]$/.test(k) && it.type === "decision") {
    const o = it.options?.[Number(k) - 1];
    if (o) answer("choose", o.key);
  } else if (k === "a" && it.primary_action) answer(it.primary_action);
  else if (k === "r" && it.negative_action && it.status === "open") {
    ev.preventDefault();
    if ((state.drafts[keyOf(it)] || "").trim()) answer(it.negative_action);
    else focusComment("reject");
  } else if (k === "c" && it.status === "open") { ev.preventDefault(); focusComment(null); }
  else if (k === "m" && it.status === "open") {
    ev.preventDefault();
    startReply(it);
  }
  else if (k === "s" && it.status === "open") {
    if (await post(`${itemPath(it)}/snooze`, { minutes: 60 })) { toast("1 時間後回しにした"); itemChanged(); }
  } else if (k === "b") {
    const r = await post(`${itemPath(it)}/brain`);
    if (r) { toast(r.brain ? "brain の印を付けた" : "brain の印を外した"); state.detail = { ...it, brain: r.brain }; itemChanged(); }
  } else if (k === "y" && it.copy) {
    try { await navigator.clipboard.writeText(it.copy); toast("コピーした"); } catch (e) { toast(`コピーできない: ${e.message}`); }
  } else if (k === "o" && it.evidence?.length) window.open(evidenceURL(it, it.evidence[0]), "_blank", "noopener");
  else if (k === "d" && it.delivery?.state === "undelivered") {
    const r = await post(`${itemPath(it)}/redeliver`);
    // delivery が無いのは、送っている間に AI が返事をしたとき。返事が来たので届いている
    if (r) { toast(!r.delivery || r.delivery.state === "delivered" ? "送り直した" : r.delivery.state === "pending" ? REQUEUED : `まだ届かない: ${r.delivery.error}`); await loadDetail(); itemChanged(); }
  }
}

$("#show-all").addEventListener("change", () => toggleAll());

// ---- 表示の切り替え（キュー / 進行中 / プラン） ----

function setView(v) {
  state.view = v;
  state.commentMode = null;
  const u = new URL(location.href);
  if (v === "queue") u.searchParams.delete("view"); else u.searchParams.set("view", v);
  history.replaceState(null, "", u);
  layout();
  renderViews();
  renderList();
  if (v === "queue") { state.detail = null; loadList(); }
  else if (v === "board") { state.detail = null; renderDetail(); loadBoard(); }
  else renderDetail();
}

function switchView(delta) {
  const i = VIEWS.findIndex(([v]) => v === state.view);
  setView(VIEWS[(i + delta + VIEWS.length) % VIEWS.length][0]);
}

const paths = {
  queue: "M3 13V5h18v14H3z M3 13h5l2 3h4l2-3h5",
  requests: "M12 3a9 9 0 1 1-9 9 M12 7v5l3 2 M4 8l1-1 M8 4l1-.5",
  plans: "M5 3h14v18H5z M9 8h6 M9 12h6 M9 16h3",
  board: "M3 4h18v16H3z M9 4v16 M15 4v16",
  decision: "M12 3v6 M5 19v-6l7-4 7 4v6 M2 16l3 3 3-3 M16 16l3 3 3-3",
  review: "M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0 M8 12l3 3 5-6",
  fyi: "M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0 M12 11v5 M12 7v.5",
  action: "M4 6l6 6-6 6 M12 18h8",
};
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", paths[name] || paths.action);
  svg.append(path);
  return svg;
}

function renderViews() {
  const counts = {
    queue: state.items.filter((i) => i.status === "open").length,
    requests: state.req.list.filter((r) => r.state !== "done" && r.state !== "dropped").length,
    plans: state.plan.list.filter((p) => !p.finished).length,
    board: state.board.cards.filter((c) => c.column === "your-turn" && !c.folded).length,
  };
  const nav = $("#views");
  nav.replaceChildren();
  for (const [v, label] of VIEWS) {
    nav.append(el("button", { type: "button", class: v === state.view ? "sel" : "", "aria-pressed": String(v === state.view), onclick: () => setView(v) }, icon(v), label, el("span", {}, String(counts[v]))));
  }
  $("#view-title").textContent = VIEWS.find(([v]) => v === state.view)[1];
  const labels = { queue: "回答済み・後回しも表示", requests: "閉じた依頼も表示", plans: "終わったプランも表示", board: "後回しにしたものも表示" };
  $("#show-all-label").textContent = labels[state.view];
  $("#show-all").checked = state.view === "queue" ? state.showAll : state.view === "requests" ? state.req.all : state.view === "board" ? state.board.foldOpen : state.plan.all;
  if (state.view === "queue") $("#count").textContent = state.queueCount || "";
  else if (state.view === "requests") $("#count").textContent = childErrorSources().length ? `子の状態: ${childErrorSources().join("・")} から読めない` : "";
  else if (state.view === "board") $("#count").textContent = childErrorNote();
  else $("#count").textContent = "";
}

function toggleAll() {
  if (state.view === "queue") { state.showAll = !state.showAll; loadList(); }
  else if (state.view === "requests") { state.req.all = !state.req.all; loadRequests(); }
  else if (state.view === "board") toggleFold();
  else { state.plan.all = !state.plan.all; loadPlans(); }
  renderViews();
}

// moveIn は進行中・プランの一覧で選ぶものを delta だけ動かす
function moveIn(st, list, key, delta) {
  if (!list.length) return;
  const i = list.findIndex((x) => key(x) === st.sel);
  st.sel = key(list[Math.min(list.length - 1, Math.max(0, i + delta))]);
  renderList();
  renderDetail();
}

function scopeQuery(all) {
  const q = new URLSearchParams();
  if (state.org) q.set("org", state.org);
  if (all) q.set("all", "1");
  return q;
}

// ---- 進行中 ----

const reqKey = (r) => `${r.org}/${r.id}`;
const selRequest = () => state.req.list.find((r) => reqKey(r) === state.req.sel) ?? null;

async function loadRequests() {
  const org = state.org;
  try {
    const data = await api(`/api/requests?${scopeQuery(state.req.all)}`);
    if (org !== state.org) return;
    Object.assign(state.req, { list: data.requests, unlinked: data.unlinked, hcError: data.hc_error || "", rexError: data.rex_error || "", enabled: data.enabled, loaded: true });
    if (!selRequest()) state.req.sel = data.requests[0] ? reqKey(data.requests[0]) : null;
    renderViews();
    if (state.view === "requests") { renderList(); renderDetail(); }
  } catch (e) {
    if (state.view === "requests") toast(`進行中を読み込めない: ${e.message}`);
  }
}

function viewTag(r) {
  const cls = { "your-turn": "tag yours", stale: "tag stale", done: "tag ok" }[r.view] || "tag";
  return el("span", { class: cls }, r.view_label);
}

function childState(c) {
  if (c.state !== "live") return c.state || "";
  return c.status || "live";
}

// childErrorSources は、子を読めなかった先（hc・Rex）。hc で動く org と Rex で動く org は別々に読むので、片方だけのこともある
function childErrorSources() {
  const out = [];
  if (state.req.hcError) out.push("hc");
  if (state.req.rexError) out.push("Rex");
  return out;
}

// childSource は、依頼の子を読んだ先の名前（hc か Rex）
const childSource = (r) => (r.children_from === "rex" ? "Rex" : "hc");

function since(at) {
  const m = Math.floor((Date.now() - new Date(at).getTime()) / 60000);
  if (m < 1) return "今";
  if (m < 60) return `${m} 分前`;
  if (m < 60 * 24) return `${Math.floor(m / 60)} 時間前`;
  return `${Math.floor(m / 60 / 24)} 日前`;
}

function renderRequestList() {
  const list = $("#list");
  list.replaceChildren();
  const st = state.req;
  if (!st.loaded) { list.append(el("p", { class: "empty pad" }, "読み込み中…")); return; }
  if (!st.enabled) {
    list.append(el("p", { class: "empty pad" }, state.org ? `${state.org} は進行中の依頼を記録していない（requests ディレクトリが無い）` : "進行中の依頼を記録している org が無い"));
  } else if (st.list.length === 0) {
    list.append(el("p", { class: "empty pad" }, "進行中の依頼は無い"));
  }
  for (const r of st.list) {
    const live = r.children.filter((c) => c.state === "live");
    let kids = r.children_error ? `子: ${childSource(r)} から読めない` : r.children.length === 0 ? "子なし" : r.children.map((c) => `${c.name || c.address} ${childState(c)}`).join(" · ");
    if (!r.children_error && r.children.length && !live.length) kids += "（生きている子なし）";
    list.append(el("div", { class: `row${reqKey(r) === st.sel ? " sel" : ""}${r.state === "done" || r.state === "dropped" ? " done" : ""}`, onclick: () => { st.sel = reqKey(r); renderList(); renderDetail(); } },
      el("div", { class: "meta" },
        state.org ? null : el("span", { class: "org" }, r.org),
        viewTag(r),
        r.user_turn ? el("span", {}, `判断待ち ${r.user_turn}`) : null,
        r.delivery?.state === "undelivered" ? el("span", { class: "tag warn" }, "未配達") : noticeTag(r.notice),
        el("span", {}, `${since(r.updated_at)}に更新`)),
      el("div", { class: "title" }, r.title),
      el("div", { class: "sub" }, kids)));
  }
  if (st.unlinked.length) {
    list.append(el("div", { class: "section-title" }, "依頼に紐づかない子（hc の子は hcq.req のラベルが無いか当たる依頼が無い。Rex の子は hcq req child で紐づけていない）"));
    for (const c of st.unlinked) {
      const req = c.labels?.["hcq.req"];
      list.append(el("div", { class: "row static" },
        el("div", { class: "meta" }, state.org ? null : el("span", { class: "org" }, c.rex?.session || c.labels?.org || ""), el("span", {}, childState(c)),
          req ? el("span", { class: "tag warn" }, `hcq.req=${req} の依頼が無い`) : null,
          c.rex ? el("span", { class: "tag warn" }, `hcq req child <依頼 id> --name ${c.name} で紐づける`) : null),
        el("div", { class: "title" }, c.name || c.address),
        c.title ? el("div", { class: "sub" }, c.title) : null));
    }
  }
  revealSel(list, ".row.sel", st.sel);
}

function bar(done, total) {
  const n = 8;
  const k = total ? Math.round((done / total) * n) : 0;
  return `[${"#".repeat(k)}${"-".repeat(n - k)}] ${done}/${total}`;
}

// r は出す依頼。ボードは、選んだカードの依頼を渡す。子を読めなかった理由は、依頼ごとの children_error を出す
// （hc で動く org と Rex で動く org は別々に読むので、読めなかった側の org の依頼にだけ付く）
function renderRequestDetail(r = selRequest()) {
  const d = $("#detail");
  d.replaceChildren();
  if (!r) { d.append(el("p", { class: "empty" }, state.req.list.length ? "依頼を選んでください" : "")); return; }
  d.append(el("div", { class: "meta" }, el("span", { class: "org" }, r.org), ` · 依頼 ${r.id} · ${new Date(r.created_at).toLocaleString("ja-JP")} から`));
  d.append(el("h1", {}, r.title));
  d.append(el("p", {}, viewTag(r), ` 記録した状態: ${r.state}（${new Date(r.updated_at).toLocaleString("ja-JP")} に更新）`));
  if (r.summary) d.append(el("p", { class: "summary" }, r.summary));
  if (r.delivery?.state === "undelivered") d.append(el("p", { class: "undelivered" }, `閉じたことを司令塔に知らせられていない: ${r.delivery.error}（d で送り直す）`));
  else if (r.delivery?.state === "delivered") d.append(el("p", { class: "kv" }, `閉じたことを司令塔（${r.delivery.to}）に知らせた`));
  else if (r.notice === "unread") d.append(el("p", { class: "undelivered" }, `閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない（知らせ ${r.delivery.attempts} 回 · 最後は ${new Date(r.delivery.at).toLocaleTimeString("ja-JP")}）`));
  else if (r.notice === "queued") d.append(el("p", { class: "kv" }, "閉じたことは、待ち受け（hcq wait）がこれから司令塔に知らせる"));

  d.append(el("h3", {}, "子"));
  if (r.children_error) d.append(el("p", { class: "kv" }, `（${r.children_error}）`));
  else if (!r.children.length && r.children_from === "rex") d.append(el("p", { class: "kv" }, `なし（Rex で動く org の子は、hcq req child ${r.id} --name <タブの名前> で紐づける）`));
  else if (!r.children.length) d.append(el("p", { class: "kv" }, "なし（子を起こすときに hc run --label hcq.req=" + r.id + " を付ける）"));
  else {
    // Rex で動く org の子は、hcq から開かない。開く場所（Rex のセッションと、子の名前のタブ）を出す
    if (r.children_from === "rex") d.append(el("p", { class: "kv" }, `Rex のセッション ${r.org} のタブ（開くのは Rex.app で）`));
    const ul = el("ul", { class: "children" });
    for (const c of r.children) ul.append(el("li", {}, `${c.name || c.address}  ${childState(c)}${c.title ? "  " + c.title : ""}${c.cwd ? "  " + c.cwd : ""}`));
    d.append(ul);
  }

  d.append(el("h3", {}, "キュー"));
  if (!r.linked_items.length) d.append(el("p", { class: "kv" }, "なし"));
  else {
    const ul = el("ul", { class: "linked" });
    for (const it of r.linked_items) {
      const tag = it.status !== "open" ? it.status : it.turn === "agent" ? "AI 対応中" : "あなたの番";
      ul.append(el("li", { onclick: () => openItem(it) }, el("span", { class: `pri ${it.priority}` }, it.priority), ` ${it.title} `, el("span", { class: it.turn === "user" ? "tag yours" : "tag" }, tag)));
    }
    d.append(ul);
  }

  if (r.plan) {
    d.append(el("h3", {}, "プラン"));
    const p = r.plan_progress;
    if (!p) d.append(el("p", {}, el("code", { class: "path" }, r.plan)));
    else if (p.missing) d.append(el("p", { class: "kv" }, `見つからない: ${r.plan}`));
    else d.append(el("p", {}, `${p.name}  `, el("span", { class: "bar" }, bar(p.done, p.total)), p.next ? `  次: ${p.next}` : ""));
  }


  if (r.notes?.length) {
    d.append(el("h3", {}, "メモ"));
    const ul = el("ul", { class: "notes" });
    for (const n of r.notes) ul.append(el("li", {}, el("span", { class: "at" }, new Date(n.at).toLocaleString("ja-JP")), n.text));
    d.append(ul);
  }

  const keys = [];
  if (r.state !== "done" && r.state !== "dropped") keys.push("x 閉じる（司令塔に知らせる）");
  if (r.delivery?.state === "undelivered") keys.push("d 送り直す");
  if (r.children.some((c) => c.state === "live")) keys.push(r.children_from === "rex" ? "y 子の画面を読むコマンド（rex capture）をコピー" : "y 子に入るコマンドをコピー");
  if (keys.length) d.append(el("p", { class: "actions" }, ...keys.map(key => el("span", {}, el("kbd", {}, key.split(" ")[0]), key.slice(key.indexOf(" ") + 1)))));
  if (r.timeline?.length) d.append(...renderTimeline(r));
}

// タイムラインの種類ごとの語（overview.Event の kind）
const TIMELINE_KINDS = { created: "作成", note: "メモ", notified: "知らせ", item: "項目", comment: "打ち返し", reply: "返事", answer: "回答", child: "子" };
const TIMELINE_LIMIT = 10;

// renderTimeline は依頼の出来事を新しい順に出す。多いときは新しい TIMELINE_LIMIT 件だけ出し、残りは押すと出す
function renderTimeline(r) {
  const key = reqKey(r);
  const open = state.req.timelineOpen.has(key);
  const shown = open ? r.timeline : r.timeline.slice(0, TIMELINE_LIMIT);
  const ul = el("ul", { class: "timeline" });
  for (const e of shown) {
    const it = e.item ? r.linked_items.find((x) => x.id === e.item) : null;
    const kindCls = e.kind === "child" ? `k-child s-${e.text}` : `k-${e.kind}`;
    const li = el("li", { class: e.warn ? "warn" : "" },
      el("span", { class: `dot ${kindCls}` }),
      el("span", { class: "at", title: new Date(e.at).toLocaleString("ja-JP") }, timelineAt(e.at)),
      el("span", { class: "kind" }, TIMELINE_KINDS[e.kind] || e.kind),
      e.who ? el("span", { class: "who" }, e.who) : null,
      el("span", { class: "text" }, e.text),
      e.ref ? el("span", { class: "ref" }, e.ref) : null);
    if (it) { li.classList.add("link"); li.addEventListener("click", () => openItem(it)); }
    ul.append(li);
  }
  const out = [el("h3", {}, "タイムライン"), ul];
  if (r.timeline.length > TIMELINE_LIMIT) {
    const label = open ? "古いものを隠す" : `ほか ${r.timeline.length - TIMELINE_LIMIT} 件を表示`;
    out.push(el("button", { class: "more", onclick: () => {
      if (open) state.req.timelineOpen.delete(key); else state.req.timelineOpen.add(key);
      renderDetail();
    } }, label));
  }
  return out;
}

// timelineAt は今日なら時刻だけ、それ以外は日付も出す
function timelineAt(at) {
  const t = new Date(at);
  const hm = t.toLocaleTimeString("ja-JP", { hour: "2-digit", minute: "2-digit" });
  if (t.toDateString() === new Date().toDateString()) return hm;
  return `${t.getMonth() + 1}/${t.getDate()} ${hm}`;
}

// openItem は紐づいたキューの項目へ移る
function openItem(it) {
  if (state.view === "board") return openBoardItem(it);
  const key = keyOf(it);
  if (it.status !== "open" && !state.showAll) state.showAll = true;
  state.sel = key;
  state.detail = null;
  setView("queue");
}

// closeRequest は、ユーザーが依頼を閉じる（進行中とボードの x、ボードの「完了」ボタン、完了の列へのドラッグ）。
// 閉じたことは司令塔に知らせ、画面からは開き直せないので、確かめてから送る
async function closeRequest(r) {
  if (!confirm(`依頼「${r.title}」を閉じて、司令塔（${r.org}）に知らせますか`)) return;
  const res = await post(`/api/orgs/${encodeURIComponent(r.org)}/requests/${encodeURIComponent(r.id)}/close`);
  if (res) toast(res.delivery?.state === "undelivered" ? `閉じた（未配達: ${res.delivery.error}。d で送り直す）` : res.delivery?.state === "pending" ? "閉じた（司令塔には、待ち受けが知らせる）" : "閉じて、司令塔に知らせた");
  requestChanged();
}

// r は、キーを効かせる依頼。ボードは、選んだカードの依頼を渡す
async function onProgressKey(ev, r = selRequest()) {
  const k = ev.key;
  if (state.view === "plans") {
    const p = state.plan.list.find((x) => x.path === state.plan.sel);
    if (k === "y" && p) {
      try { await navigator.clipboard.writeText(p.path); toast("パスをコピーした"); } catch (e) { toast(`コピーできない: ${e.message}`); }
    }
    return;
  }
  if (!r) return;
  const path = `/api/orgs/${encodeURIComponent(r.org)}/requests/${encodeURIComponent(r.id)}`;
  if (k === "x" && r.state !== "done" && r.state !== "dropped") {
    await closeRequest(r);
  } else if (k === "d" && r.delivery?.state === "undelivered") {
    const res = await post(`${path}/redeliver`);
    if (res) toast(res.delivery?.state === "delivered" ? "送り直した" : res.delivery?.state === "pending" ? REQUEUED : `まだ届かない: ${res.delivery.error}`);
    requestChanged();
  } else if (k === "y") {
    const c = r.children.find((x) => x.state === "live");
    if (!c) { toast("生きている子が無い"); return; }
    // Rex で動く org の子は hcq から開かないので、画面を読む rex capture を写す（開くのは Rex.app で）
    const text = c.rex ? c.rex.capture : `hc attach ${c.name || c.address}`;
    try { await navigator.clipboard.writeText(text); toast(`コピーした: ${text}`); } catch (e) { toast(`コピーできない: ${e.message}`); }
  }
}

// ---- プラン ----

async function loadPlans() {
  const org = state.org;
  try {
    const data = await api(`/api/plans?${scopeQuery(state.plan.all)}`);
    if (org !== state.org) return;
    Object.assign(state.plan, { list: data.plans, loaded: true });
    if (!state.plan.list.some((p) => p.path === state.plan.sel)) state.plan.sel = data.plans[0]?.path ?? null;
    renderViews();
    if (state.view === "plans") { renderList(); renderDetail(); }
  } catch (e) {
    if (state.view === "plans") toast(`プランを読み込めない: ${e.message}`);
  }
}

function planPlace(p) {
  return [state.org ? null : p.org, p.repo || "-", p.folder].filter((x) => x != null).join(" · ");
}

function renderPlanList() {
  const list = $("#list");
  list.replaceChildren();
  const st = state.plan;
  if (!st.loaded) { list.append(el("p", { class: "empty pad" }, "読み込み中…")); return; }
  if (!st.list.length) { list.append(el("p", { class: "empty pad" }, "## TODO 節のあるプランは無い")); return; }
  for (const p of st.list) {
    let sub = p.missing ? "見つからない" : p.error ? `読めない: ${p.error}` : !p.has_todo ? "TODO 節なし" : p.next ? `次: ${p.next}` : "TODO は全部済み";
    list.append(el("div", { class: `row${p.path === st.sel ? " sel" : ""}${p.finished ? " done" : ""}`, onclick: () => { st.sel = p.path; renderList(); renderDetail(); } },
      el("div", { class: "meta" },
        el("span", {}, planPlace(p)),
        p.has_todo ? el("span", { class: "bar" }, bar(p.done, p.total)) : null,
        p.finished ? el("span", { class: "tag ok" }, "完了") : null,
        p.too_many ? el("span", { class: "tag warn" }, "TODO が多い") : null),
      el("div", { class: "title" }, p.name),
      el("div", { class: "sub" }, sub)));
  }
  revealSel(list, ".row.sel", st.sel);
}

function renderPlanDetail() {
  const d = $("#detail");
  d.replaceChildren();
  const p = state.plan.list.find((x) => x.path === state.plan.sel);
  if (!p) { d.append(el("p", { class: "empty" }, state.plan.list.length ? "プランを選んでください" : "")); return; }
  d.append(el("div", { class: "meta" }, el("span", { class: "org" }, p.org), ` · ${p.repo || "-"} · ${p.folder}${p.registered ? " · 登録したプラン" : ""}`));
  d.append(el("h1", {}, p.name));
  if (p.state) d.append(el("p", {}, `状態: ${p.state}`));
  if (p.missing) d.append(el("p", { class: "undelivered" }, "ファイルが見つからない（登録は残っている。hcq plan rm で外す）"));
  if (p.error) d.append(el("p", { class: "undelivered" }, `読めない: ${p.error}`));
  if (p.has_todo) {
    d.append(el("p", {}, el("span", { class: "bar" }, bar(p.done, p.total)), p.too_many ? `（TODO が多い: ${p.total} 行。段階か PR 1 本の粒度で 3〜7 行にする）` : ""));
    const ul = el("ul", { class: "todos" });
    for (const t of p.todos || []) {
      const box = el("input", { type: "checkbox", disabled: "" });
      box.checked = t.done;
      ul.append(el("li", { class: t.done ? "done" : "" }, box, t.text));
    }
    d.append(ul);
  } else if (!p.missing && !p.error) d.append(el("p", { class: "kv" }, "## TODO 節が無い"));
  d.append(el("p", {}, el("code", { class: "path" }, p.path)));
  d.append(el("p", { class: "actions" }, "y パスをコピー · TODO は md を直す（実装した子が [x] にする）"));
}

// ---- ボード ----

// ボードの列（overview の Column*）。値・見出し・見出しの下の 1 行
const COLUMNS = [
  ["your-turn", "あなたの番", "あなたの回答か作業を待っている"],
  ["check", "要確認", "止まっているか、届いていない"],
  ["working", "作業中", "司令塔か子が進めている"],
  ["done", "完了", "この 7 日に終わった"],
];
// カードの種類を、カードの上の行に出す語（依頼と、待ち受けが動いていない org のカードには出さない。org のカードは題で分かる）
const KINDS = { item: "項目", child: "子" };
// 依頼のカードの すること が、紐づいた項目の届けに効くとき（依頼の 9）の、その届けの印
const ACTION_NOTICES = { redeliver: "undelivered", "resume-commander": "queued" };
// 依頼の詳細の状態の印に、ボードの列を出す。印の色は、進行中の表示上の状態と同じものを使う
const COLUMN_VIEWS = { "your-turn": "your-turn", check: "stale", working: "working", done: "done" };

const selCard = () => state.board.cards.find((c) => c.key === state.board.sel) ?? null;
const columnLabel = (col) => COLUMNS.find(([v]) => v === col)?.[1] ?? col;

async function loadBoard() {
  const org = state.org;
  try {
    const data = await api(`/api/board?${scopeQuery(false)}`);
    if (org !== state.org) return;
    // 名前の無い子は id が空なので、並びの番号で見分ける
    data.cards.forEach((c, i) => { c.key = `${c.kind}/${c.org}/${c.id || "#" + i}`; });
    const st = state.board;
    // 選んでいたカードの、列の中で見えている高さ。後回しにして畳んだ中に入ったら、同じ高さのカードを選び直す
    const old = selCard();
    const row = old ? Math.max(0, boardColumn(old.column).findIndex((x) => x.key === old.key)) : 0;
    Object.assign(st, { cards: data.cards, hidden: data.hidden_done, childErrors: data.child_errors || {}, loaded: true });
    if (!selCard()) {
      // 選んでいたカードが無くなった（7 日を過ぎた、子が終わった、org を切り替えた）。開いていた詳細も閉じる
      Object.assign(st, { sel: firstCard()?.key ?? null, item: null, open: false });
      if (state.view === "board") layout();
    } else if (st.item && !openedItem(selCard())) st.item = null;
    hideFolded(row);
    renderViews();
    if (state.view !== "board") return;
    renderList();
    // 開いている項目は読み直す（キューの表示と同じ。AI が選択肢を差し替えたのに古い詳細が残ると、1〜9 が見ていない選択肢を送る）
    const it = boardItem();
    if (it) { state.sel = keyOf(it); await loadDetail(); refreshBoardHead(); } else renderDetail();
  } catch (e) {
    if (state.view === "board") toast(`ボードを読み込めない: ${e.message}`);
  }
}

// layout は、ボードのときに一覧の欄を横いっぱいに使い、詳細を開いているときだけ右に詳細を出す
function layout() {
  const main = $("main");
  main.classList.toggle("queue-view", state.view === "queue");
  main.classList.toggle("board-view", state.view === "board");
  main.classList.toggle("board-open", state.view === "board" && state.board.open);
  // 詳細を開く・閉じると一覧の幅が変わり、カードの高さも変わるので、選んだカードが一覧の外へずれることがある
  if (state.view === "board") revealSel($("#list"), ".card.sel", state.board.sel);
}

// boardColumn は、列のカードのうち、j / k で動けるもの（畳んだ後回しは、開いているときだけ）
function boardColumn(col) {
  const cs = state.board.cards.filter((c) => c.column === col);
  return state.board.foldOpen ? cs : cs.filter((c) => !c.folded);
}

// firstCard は、左の列から見て最初のカード
function firstCard() {
  for (const [col] of COLUMNS) {
    const cs = boardColumn(col);
    if (cs.length) return cs[0];
  }
  return null;
}

// openedItem は、依頼のカードの詳細の中で開いた項目。紐づいた項目から探す
function openedItem(c) {
  if (c?.kind !== "request" || !state.board.item) return null;
  return c.request?.linked_items.find((it) => keyOf(it) === state.board.item) ?? null;
}

// boardItem は、ボードで詳細に出している項目（項目のカードか、依頼のカードの詳細の中で開いた項目）。無ければ null
function boardItem() {
  const c = selCard();
  if (!c || !state.board.open) return null;
  if (c.kind === "item") return { org: c.org, id: c.id };
  return openedItem(c);
}

// openBoardDetail は、選んだカードの詳細を開く。項目なら、キューと同じ詳細を読み、同じキーで回答できるようにする
function openBoardDetail() {
  if (!selCard()) return;
  state.board.open = true;
  state.commentMode = null;
  state.detail = null;
  layout();
  const it = boardItem();
  if (it) state.sel = keyOf(it);
  renderDetail();
  if (it) loadDetail();
}

// closeBoardDetail は、詳細を閉じる。依頼の詳細の中で開いた項目からは、依頼に戻る（all なら、すぐ閉じる）
function closeBoardDetail(all = false) {
  const st = state.board;
  if (!st.open) return;
  if (st.item && !all) { st.item = null; openBoardDetail(); return; }
  Object.assign(st, { open: false, item: null });
  state.detail = null;
  state.commentMode = null;
  layout();
  renderDetail();
}

// selectCard は、カードを選ぶ。詳細を開いているときは、詳細も選んだカードに替える
function selectCard(key) {
  const st = state.board;
  if (!key || st.sel === key) return;
  Object.assign(st, { sel: key, item: null });
  renderList();
  if (st.open) openBoardDetail();
}

// openCard は、押したカードを選んで、詳細を開く
function openCard(key) {
  Object.assign(state.board, { sel: key, item: null });
  renderList();
  openBoardDetail();
}

// openBoardItem は、依頼のカードの詳細の中で、紐づいた項目を開く。ボードを離れずに回答するため
function openBoardItem(it) {
  state.board.item = keyOf(it);
  openBoardDetail();
}

// moveCard は、同じ列の中で delta だけ動く（j / k）
function moveCard(delta) {
  const c = selCard();
  if (!c) { selectCard(firstCard()?.key); return; }
  const cs = boardColumn(c.column);
  const i = cs.findIndex((x) => x.key === c.key);
  selectCard(cs[Math.min(cs.length - 1, Math.max(0, i + delta))]?.key);
}

// moveColumn は、隣の列（空の列は飛ばす）の、同じくらいの高さのカードへ動く（h / l）
function moveColumn(delta) {
  const c = selCard();
  const from = c ? COLUMNS.findIndex(([v]) => v === c.column) : -1;
  const row = c ? Math.max(0, boardColumn(c.column).findIndex((x) => x.key === c.key)) : 0;
  for (let j = from + delta; j >= 0 && j < COLUMNS.length; j += delta) {
    const cs = boardColumn(COLUMNS[j][0]);
    if (cs.length) { selectCard(cs[Math.min(row, cs.length - 1)].key); return; }
  }
}

function toggleFold() {
  state.board.foldOpen = !state.board.foldOpen;
  // 畳んだ中のカードを選んでいたら、畳んだすぐ上のカード（列の中で見えている最後のカード）を選び直す
  const hid = hideFolded(Infinity);
  renderViews();
  if (state.view === "board") { renderList(); if (hid) renderDetail(); }
}

// hideFolded は、選んでいたカードが、畳んだ後回しの中に入って見えなくなったとき（s で後回しにした、tab で畳んだ）、
// 同じ列の row 番目に見えているカード（列が空なら、最初のカード）を選び直し、詳細を閉じる。
// 詳細が開いたままだと、そのあとのキー（a など）が、見えないカードの項目に効くため
function hideFolded(row) {
  const st = state.board;
  const c = selCard();
  if (!c?.folded || st.foldOpen) return false;
  const cs = boardColumn(c.column);
  Object.assign(st, { sel: (cs[Math.min(row, cs.length - 1)] ?? firstCard())?.key ?? null, item: null, open: false });
  if (state.view === "board") layout();
  return true;
}

// requestChanged は、依頼を変えたあとに読み直す。ボードでは、カードの列も変わるので、ボードも読み直す
function requestChanged() {
  loadRequests();
  if (state.view === "board") loadBoard();
}

// childErrorNote は、子を読めなかった org を 1 行にする。読めない org では、止まった子（blocked・error）と、
// 動いている子が無いまま更新の無い依頼を、要確認に出せない。読めない理由は、依頼の詳細の上の欄に出す
function childErrorNote() {
  const orgs = Object.keys(state.board.childErrors);
  return orgs.length ? `子の状態を読めない: ${orgs.join(", ")}（止まった子は要確認に出ない）` : "";
}

// closable は、カードを完了にできるか。完了にできるのは、終わっていない依頼のカードだけ。
// 項目は種類ごとの回答で終わり、子と待ち受けが動いていない org のカードには、閉じる操作が無い
const closable = (c) => c?.kind === "request" && c.request != null && !["done", "dropped"].includes(c.request.state);

// ドラッグ中は、state.board.drag に動かしているカードの key を入れる。
// そのあいだは描き直さず、stale に印を付けて、ドラッグが終わってから描き直す。描き直すとドラッグ元のカードが消え、ドラッグが途切れるため
function dragCard() {
  const c = state.board.cards.find((x) => x.key === state.board.drag);
  return closable(c) ? c : null;
}

function endDrag() {
  const st = state.board;
  if (!st.drag) return;
  st.drag = null;
  $("#list .board")?.classList.remove("dragging");
  $("#list .card.dragging")?.classList.remove("dragging");
  $("#list .col-done")?.classList.remove("drop");
  if (st.stale) { st.stale = false; renderList(); }
}

// doneDropZone は、完了の列で、依頼のカードを落とすと閉じるようにする
function doneDropZone(box) {
  box.addEventListener("dragover", (ev) => {
    if (!dragCard()) return;
    ev.preventDefault(); // 落とせることにする
    ev.dataTransfer.dropEffect = "move";
    box.classList.add("drop");
  });
  box.addEventListener("dragleave", (ev) => {
    if (!box.contains(ev.relatedTarget)) box.classList.remove("drop");
  });
  box.addEventListener("drop", (ev) => {
    ev.preventDefault();
    const c = dragCard();
    endDrag();
    // ドロップを終えてから確かめる。drop の中で confirm を出すと、ドラッグの見た目が残ったままになるため
    if (c) setTimeout(() => closeRequest(c.request), 0);
  });
}

function renderBoard() {
  const list = $("#list");
  const st = state.board;
  if (st.drag) { st.stale = true; return; }
  list.replaceChildren();
  if (!st.loaded) { list.append(el("p", { class: "empty pad" }, "読み込み中…")); return; }
  const board = el("div", { class: "board" });
  for (const [col, label, sub] of COLUMNS) {
    const cs = st.cards.filter((c) => c.column === col);
    const shown = cs.filter((c) => !c.folded);
    const folded = cs.filter((c) => c.folded);
    const box = el("section", { class: `col col-${col}`, "aria-label": label },
      el("div", { class: "col-head" }, el("div", {}, el("h2", {}, label), el("p", {}, sub)), el("span", { class: "n" }, String(shown.length))));
    if (col === "done") {
      doneDropZone(box);
      box.append(el("p", { class: "drop-hint" }, "ここに落とすと、依頼を閉じて司令塔に知らせる"));
    }
    for (const c of shown) box.append(cardEl(c));
    if (folded.length) {
      box.append(el("button", { type: "button", class: "fold", "aria-expanded": String(st.foldOpen), onclick: toggleFold }, `${st.foldOpen ? "▼" : "▶"} 後回しにしたもの ${folded.length} 件`));
      if (st.foldOpen) for (const c of folded) box.append(cardEl(c));
    }
    if (col === "done" && st.hidden) box.append(el("p", { class: "note" }, `7 日より前に終わった ${st.hidden} 件は、出していない`));
    else if (!cs.length) box.append(el("p", { class: "note" }, "なし"));
    board.append(box);
  }
  list.append(board);
  revealSel(list, ".card.sel", st.sel);
}

// cardEl はカード 1 枚。上の行に org・種類・時刻、題、理由、すること、待っている項目、動いている子、プランの進み具合。
// 終わっていない依頼のカードには、マウスを乗せると出る「完了」ボタンを付け、完了の列へドラッグできるようにする
function cardEl(c) {
  const color = [...c.org].reduce((sum, ch) => ((sum * 31 + ch.codePointAt(0)) >>> 0), 0) % 5;
  const card = el("div", { class: `card${c.key === state.board.sel ? " sel" : ""}`, onclick: () => openCard(c.key) },
    el("div", { class: "meta" },
      el("span", { class: "org" }, el("b", { "aria-hidden": "true", class: "color-" + color }, [...c.org][0]?.toUpperCase()), c.org),
      KINDS[c.kind] ? el("span", {}, KINDS[c.kind]) : null,
      c.dropped ? el("span", { class: "tag" }, "取り下げ") : null,
      c.at ? el("span", { class: "at" }, since(c.at)) : null),
    el("div", { class: "title" }, c.title));
  if (c.reason) card.append(el("div", { class: `reason${c.column === "check" ? " ng" : ""}` }, c.reason));
  if (c.action_label) card.append(el("div", { class: "todo" }, `すること: ${c.action_label}`));
  if (c.kind === "item") card.append(el("div", { class: "sub" }, el("span", { class: `pri ${c.priority}` }, c.priority), ` ${c.type}`));
  for (const w of c.waiting || []) {
    card.append(el("div", { class: "sub waiting" }, el("span", { class: `pri ${w.priority}` }, w.priority), ` ${w.type} `, w.title, w.snoozed ? "（後回し）" : ""));
  }
  const kids = (c.children || []).filter((k) => k.live);
  if (kids.length) card.append(el("div", { class: "kids" }, ...kids.map((k) => el("span", { class: `kid s-${k.status || "none"}` }, `${k.name || "名前の無い子"} ${k.status || "状態の報告なし"}`))));
  const p = c.request?.plan_progress;
  if (p?.total) card.append(el("div", { class: "sub plan" }, `プラン ${p.done}/${p.total} `, el("progress", { max: String(p.total), value: String(p.done) })));
  if (closable(c)) {
    card.draggable = true;
    card.addEventListener("dragstart", (ev) => {
      state.board.drag = c.key;
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData("text/plain", c.title); // Firefox は、データの無いドラッグを始めない
      // 見た目は、dragstart を終えてから変える。dragstart の中で変えると、ドラッグの絵が薄いカードになるため
      setTimeout(() => {
        if (state.board.drag !== c.key) return; // すぐに落とした
        card.classList.add("dragging");
        $("#list .board")?.classList.add("dragging");
      }, 0);
    });
    card.addEventListener("dragend", endDrag);
    // カードを押すと詳細が開くので、ボタンの押下はカードに伝えない
    card.append(el("button", { type: "button", class: "done-btn", title: "依頼を閉じて、司令塔に知らせる（x と同じ）", "aria-label": `依頼「${c.title}」を完了にする`,
      onclick: (ev) => { ev.stopPropagation(); closeRequest(c.request); } }, "完了"));
  }
  return card;
}

function renderBoardDetail() {
  const d = $("#detail");
  const c = selCard();
  if (!state.board.open || !c) { d.replaceChildren(); return; }
  const it = boardItem();
  if (it && state.detail && keyOf(state.detail) === keyOf(it)) renderItemDetail();
  else if (it) d.replaceChildren(el("p", { class: "empty" }, "読み込み中…"));
  else if (c.kind === "request") renderRequestDetail({ ...c.request, view: COLUMN_VIEWS[c.column], view_label: columnLabel(c.column) });
  else renderBoardOther(c);
  d.prepend(boardHead(c));
}

// boardHead は、ボードの詳細の上の欄。カードの列・理由・すること。依頼の中で開いた項目なら、依頼に戻るボタンも出す
function boardHead(c) {
  const st = state.board;
  const t = st.item ? null : requestTarget(c);
  return el("div", { class: "board-head" },
    el("div", { class: "nav" },
      st.item ? el("button", { type: "button", class: "more", onclick: () => closeBoardDetail() }, `← 依頼「${c.title}」に戻る（Esc）`) : el("span"),
      el("button", { type: "button", class: "more", onclick: () => closeBoardDetail(true) }, "閉じる")),
    el("p", {}, viewTag({ view: COLUMN_VIEWS[c.column], view_label: columnLabel(c.column) }), c.reason ? ` ${c.reason}` : ""),
    c.action_label ? el("p", { class: "todo" }, `すること: ${c.action_label}`) : null,
    t ? el("p", { class: "actions" }, `Enter ${t.why}`) : null);
}

// requestTarget は、依頼の詳細で Enter を押したときに開く項目。あなたを待っている項目を先にし、無ければ、
// 届けが止まっている項目（依頼の 9）を開く。依頼の詳細のキーでは、紐づいた項目を送り直せないため。
// 閉じた依頼の すること は、依頼を閉じた知らせに効く（d）ので、項目は開かない
function requestTarget(c) {
  if (c?.kind !== "request") return null;
  if (c.waiting?.length) return { org: c.org, id: c.waiting[0].id, why: "あなたを待っている項目を開く" };
  if (["done", "dropped"].includes(c.request?.state)) return null;
  const n = ACTION_NOTICES[c.action];
  const it = n ? c.request?.linked_items.find((x) => x.notice === n) : null;
  return it ? { org: it.org, id: it.id, why: "届けが止まっている項目を開く" } : null;
}

// refreshBoardHead は、詳細の上の欄だけを描き直す。項目の詳細を描き直すと、書きかけのコメント欄が初めに戻るため
function refreshBoardHead() {
  const c = selCard();
  if (c) $("#detail .board-head")?.replaceWith(boardHead(c));
}

// renderBoardOther は、子と、待ち受けが動いていない org のカードの詳細
function renderBoardOther(c) {
  const d = $("#detail");
  d.replaceChildren(el("div", { class: "meta" }, el("span", { class: "org" }, c.org), KINDS[c.kind] ? ` · ${KINDS[c.kind]}` : ""), el("h1", {}, c.title));
  if (c.kind === "child") {
    const k = c.children[0];
    d.append(el("p", {}, `状態: ${k.status || "報告なし"}${k.status_at ? `（${since(k.status_at)}から）` : ""}`));
    d.append(el("p", { class: "kv" }, "どの依頼にも紐づいていない子。依頼の作業なら、司令塔に、依頼に紐づけてもらう"));
  } else if (c.kind === "org") {
    d.append(el("p", { class: "kv" }, `${c.org} の待ち受け（hcq wait）が動いていない。回答と、依頼を閉じた知らせは、待ち受けが司令塔に知らせるまで届かない（いちばん古いものは ${since(c.at)}から残っている）`));
  }
}

// onBoardKey はボードのキー。カードに効くキーは、詳細を開いているときだけ受ける。見えていないカードに効かせないため。
// 項目を開いていればキューと同じキー、依頼を開いていれば進行中と同じキー（閉じる・送り直す・子に入るコマンド）
async function onBoardKey(ev, it) {
  const k = ev.key;
  const st = state.board;
  if (k === "h" || k === "l") return moveColumn(k === "l" ? 1 : -1);
  if (k === "Escape") return closeBoardDetail();
  if (k === "Enter") {
    if (ev.target.tagName === "BUTTON") return; // ボタンの上の Enter は、ボタンが受ける
    const t = st.open && !st.item ? requestTarget(selCard()) : null;
    return t ? openBoardItem(t) : openBoardDetail();
  }
  if (!st.open) return;
  const bi = boardItem();
  if (bi) {
    if (it && keyOf(it) === keyOf(bi)) await onItemKey(ev, it);
    return;
  }
  const c = selCard();
  if (c?.kind === "request") await onProgressKey(ev, c.request);
}

layout();
renderOrgs();
renderViews();
renderList();
loadList();
loadRequests();
loadPlans();
loadBoard();
// キューは 3 秒、プランは 30 秒ごとに読み直す。進行中とボードは、子を読むのに hc か rex を呼ぶので 10 秒ごと。
// 出していないほうは、タブの数字のためだけなので 30 秒ごとにする。2 つを 10 秒ごとに読むと、hc や rex を 2 倍に呼ぶ
setInterval(() => { if (!document.hidden) loadList(); }, 3000);
let ticks = 0;
setInterval(() => {
  if (document.hidden) return;
  const slow = ticks++ % 3 === 0;
  if (state.view !== "board" || slow) loadRequests();
  if (state.view === "board" || slow) loadBoard();
}, 10000);
setInterval(() => { if (!document.hidden) loadPlans(); }, 30000);
