// Standalone preview only. No requests leave the page.
(() => {
  document.querySelector(".brand").append(" · Demo");
  const ago = minutes => new Date(Date.now() - minutes * 60000).toISOString();
  const orgs = ["new-pc-setup", "share-calendar", "hcq"];
  const rows = [
    [0, "decision", "開発環境の移行方法を選択", "既存の Mac から設定を移行します。新しい環境に引き継ぐ範囲を選んでください。", "あなたの番"],
    [1, "review", "共有リンクの権限を確認", "閲覧専用のリンクを既定にします。", "あなたの番"],
    [0, "review", "Homebrew のパッケージ一覧", "重複しているツールを整理しました。", "あなたの番"],
    [2, "review", "通知の再送設定", "前回の通知が届いていません。", "要確認"],
    [1, "fyi", "週表示のレイアウト調整", "曜日ラベルと余白を調整中です。", "作業中"],
    [2, "fyi", "キューの検索機能を追加", "タイトルと本文の検索を実装中です。", "作業中"],
    [0, "fyi", "SSH 設定の移行", "接続の確認が完了しました。", "完了"],
    [1, "fyi", "祝日データを更新", "来年の祝日を追加しました。", "完了"],
    [2, "fyi", "CLI のヘルプを更新", "新しいオプションの例を追加しました。", "完了"],
    [1, "review", "招待メールの文面を確認", "送信前に内容を確認してください。", "あなたの番"],
  ];
  const items = rows.map(([n,type,title,summary,stage],i) => ({
    org:orgs[n], id:String(i), type,title,summary, area:["setup","web","cli"][n],
    from:"codex", created_at:ago([3,8,17,42,12,23,79,120,185,210][i]),
    priority:i < 2 ? "P1" : i < 6 ? "P2" : "P3", status:stage === "完了" ? "answered":"open",
    turn:stage === "完了" ? "" : stage === "作業中" ? "agent":"user",
    column:{"あなたの番":"your-turn","要確認":"check","作業中":"working","完了":"done"}[stage],
    folded:i === 9,
  }));
  Object.assign(items[0], {
    options:["開発ツールと設定ファイルのみ移行","アプリケーションも含めて移行","新規環境としてセットアップ"].map((label,i) => ({key:"ABC"[i],label,recommended:!i})),
    body:"移行対象\nHomebrew · Git · mise · Zsh · エディタ設定\n\n秘密鍵とアクセストークンは対象外です。",
    negative_action:"reject",
  });
  window.fetch = async (path, opts) => {
    if (opts.method && opts.method !== "GET") throw Error("デモでは変更を保存しません");
    const u = new URL(path,"https://preview.invalid");
    const org = u.searchParams.get("org");
    const list = items.filter(it => !org || it.org === org);
    const data = {
      "/api/items":{orgs,items:list.filter(it => u.searchParams.has("all") || (!it.folded && it.status === "open"))},
      "/api/board":{cards:list.map(it => ({...it,kind:"item",reason:it.summary,at:it.created_at}))},
      "/api/plans":{plans:[]}, "/api/requests":{requests:[],unlinked:[],enabled:true},
    };
    return Response.json(data[u.pathname] ?? list.find(it => path.endsWith("/items/"+it.id)));
  };
})();
