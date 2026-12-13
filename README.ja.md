# hcq

[English](README.md)

hc（herdr-core）で動かしている司令塔・リードの Claude Code から、ユーザーへの判断の依頼をキューに集める道具。キューは司令塔（GitHub org）ごとに分かれる。ユーザーは TUI かブラウザで、全 org をまとめて、または org を切り替えながらキューを捌き、回答は `hc send` で依頼元に届く。

hcq は **Human Call Queue** の略。人間にしか下せない判断（make the call）、つまり Claude Code のエージェントが頼む判断・承認・作業を並べるキュー。

使い方（ユーザー向けの操作、エージェント向けの `hcq add` の書き方、回答が届く流れ、入れ替え手順）は [docs/usage.md](docs/usage.md) にまとめてある。

## インストール

```sh
go build -o ~/.local/bin/hcq .
```

稼働中の司令塔と、開いている `hcq tui` / `hcq serve` がある場合は、[入れ替えの手順](docs/usage.md#5-新しいバイナリへの入れ替え) に従う。

## 早見

```sh
# エージェント: 項目を出す・読む・処理済みにする（org は --org か HCQ_ORG で毎回指定する）
hcq add --org myorg --type decision --area blog --from myorg --title "…" --summary "…" --option "A=…" --option "B=…" --recommend A
hcq get <id> --org myorg
hcq close <id> --org myorg

# ユーザー: 捌く（org を指定しなければ全 org の all から始まる。[ ] で切り替える）
hcq tui
hcq tui --layout column   # 1 列で開く（端末を左右に分け、右で hc attach <司令塔>。docs/usage.md の「左右に分割して使う」）
hcq tui --plans           # プランの区画も出す（既定では出さない。プランの TODO は hcq plan ls でも見られる）
hcq serve
```

## 保存の形式

キューは `<HCQ_ROOT>/<org>/queue`（`HCQ_ROOT` の既定は `~/.claude/commander`）。`--dir` か `HCQ_DIR` を指定すると、そのディレクトリ 1 つだけを扱う。

```
<queue>/<id>/item.json    項目
<queue>/<id>/body.md      本文
<queue>/<id>/evidence/    証跡（hcq add --evidence でコピーしたファイル）
<queue>/<id>/.lock        書き換えるときのロック
<queue>/decisions.jsonl   回答の記録（1 回答 1 行）
```

DB は使わない。項目は 1 件ずつ別ディレクトリなので、同時に足しても衝突しない。回答は項目ごとに `flock` を取ってから `status` を確かめるので、TUI とブラウザで同時に回答しても 1 回しか通らない。やり取り（`thread.jsonl`）と回答の記録（`decisions.jsonl`）は追記する。ほかのファイルは一時ファイルに書いてから `rename` で置き換える。落ちて `thread.jsonl` の行が途中で切れたときは、読むときにその行を飛ばし、次の発言は新しい行に書く。

id はキューの中でしか一意でないので、項目は (org, id) で指す。`item.json` の `org` は読むたびにキューの org で上書きするので、`org` の無い古い項目もそのまま読める。

## web 画面の安全面

- 127.0.0.1 だけで待ち受け、Host ヘッダーも確かめる
- 起動のたびに乱数のトークンを作り、トークンの無いリクエストは断る。POST は Origin も確かめる
- CSP で外部の読み込みとインラインのスクリプトを禁止する。証跡は `sandbox` 付きで返す

## ライセンス

MIT。[LICENSE](LICENSE) を参照。
