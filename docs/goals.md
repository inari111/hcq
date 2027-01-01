# hcq の目標と測り方

**全体の成功: ユーザーの回答が、ユーザーの見ていた項目に 1 回だけ記録され（記録）、司令塔に届く（配達）。** 司令塔は、ほかのエージェントに作業を割り振るエージェントを指す。「ユーザー」は hcq の利用者を指す。この文書の変更を承認するのは、このリポジトリのメンテナー。

| 目標 | 成り立っていてほしいこと | 目標の値 | 役に立つ先 | 悪くしてはいけない値 |
|---|---|---|---|---|
| G1 | 届いていない回答・コメント・依頼を閉じた知らせが無い | `n` が 1 以上で、`bad` が空 | 配達 | G5。読まれる前に「届いた」と記録しても、`bad` は空になるため |
| G2 | 回答が、知らせ直しなしで、5 分以内に届く | `n` が 1 以上で、`undelivered`・`again`・`late` が空 | 配達 | G1 の `bad`。早く届く回答が増えても、届かない回答が出ては困るため |
| G3 | 回答した項目と、回答の記録（`decisions.jsonl`）の中身が同じ | `ok` の org が 1 つ以上あり、ほかの org は「対象なし」 | 記録 | `ok` の件数。記録を消しても、2 つはそろうため |
| G4 | 回答の取り違えと、二重の回答を断る。エージェントの回答は、見分けられるように出す | 5 | 記録 | G5。正しい回答まで断っても、G4 は通るため |
| G5 | 記録と配達の処理のテストが通る | 5 つとも `ok` | 記録と配達 | Go の全体のテスト。画面の側が壊れても、G5 は通るため |
| G6 | Web の API の形が見本と同じ。Mac アプリのテストも同じ見本を読む | 2 以上 | 記録（画面に正しい項目を出す） | Mac アプリのテスト。見本を書き換えても、G6 は通るため |
| G7 | 書式が崩れていない。静的な検査で誤りが出ない | `ok` が出て、`go vet` が何も出さずに成功 | 記録と配達（誤りを早く見つける） | G5。検査を通すための直しで、動きが変わることがあるため |
| G8 | `docs/usage.md` に、`--help` の一覧にあるコマンドの名前が全部載っている（`hcq req add` の `add` のような下位の名前と、説明の中身は調べない） | 「無い:」が出ず、「調べた」が 1 個以上 | 配達（司令塔が正しいコマンドで回答を読む） | 「調べた」の個数。`--help` から消しても、「無い:」は出なくなるため |

## 動かしている hcq の目標（G1〜G3。変更の合否には使わない）

本物のキュー（質問や依頼をためる場所）を読むだけで、書き換えない。hcq を入れ替える前と後に測る。測った値は本物のデータなので、公開しない場所に残す。本物の項目の id・時刻・件数・org 名は、この文書にも、公開の PR・issue・コミットにも書かない。

```bash
# G1（n は、回答か知らせのある項目と依頼の数。読めないファイルがあれば何も出ない）
f=$(set -o pipefail; find "${HCQ_ROOT:-$HOME/.claude/commander}" -path '*/queue/*/item.json' -o -path '*/requests/*.json' | xargs cat) &&
  jq -sc '{n:[.[]|select(.answer or .delivery)]|length, bad:[.[]|select((.answer and .delivery==null)
    or (.status!="closed" and .delivery and (.delivery.state|IN("delivered","no-target")|not)))|.id]}' <<<"$f"
# G2（ts は、時差を引いて UTC の秒にする。読めないファイルがあれば何も出ない）
f=$(set -o pipefail; find "${HCQ_ROOT:-$HOME/.claude/commander}" -path '*/queue/*/item.json' | xargs cat) && jq -sc '
  def ts: .[-6:] as $z | (.[0:19]+"Z"|fromdateiso8601) - (if $z[5:]=="Z" then 0 else
    (($z[1:3]|tonumber)*3600+($z[4:]|tonumber)*60) * (if $z[:1]=="-" then -1 else 1 end) end);
  [.[]|select(.answer and .delivery.state!="no-target")]|{n:length,
  undelivered:[.[]|select(.status!="closed" and .delivery.state!="delivered")|.id],
  again:[.[]|select(.delivery.attempts>1)|.id],
  late:[.[]|select(.delivery and (.delivery.at|ts)-(.answer.at|ts)>300)|.id]}' <<<"$f"
# G3（org ごとに 1 行、フォルダの名前の順に出る。回答が 0 件なら「対象なし」、読めなければ「失敗」）
for q in "${HCQ_ROOT:-$HOME/.claude/commander}"/*/queue; do (
  set -o pipefail
  a=$(find "$q/" -maxdepth 2 -name item.json | xargs cat | jq -Sc 'select(.status!="open")|{id,answer}' | sort) ||
    { echo "失敗: 項目を読めない"; exit; }
  [ -n "$a" ] || [ -e "$q/decisions.jsonl" ] || { echo "対象なし"; exit; }
  b=$(jq -Sc '{id,answer}' "$q/decisions.jsonl" | sort) || { echo "失敗: 回答の記録を読めない"; exit; }
  if [ "$a" != "$b" ]; then echo "ずれ"; elif [ -z "$a" ]; then echo "対象なし"; else echo "ok $(grep -c . <<<"$a") 件"; fi
) done
```

- 回答した直後は、司令塔が読むまで `bad` と `undelivered` に id が出る。5 分待って測り直し、同じ id が残っていたら、いつのどの項目かを司令塔に報告する。
- 送り先の無い項目（`no-target`）は、G1 でも G2 でも、届いていない回答に数えない。
- G2 の 5 分は、超えたら調べる目安。司令塔が長いターンの途中だと、正常でも超えることがある。
- `d` キーで送り直すと知らせた回数は 0 に戻るので、送り直した回答は `again` に出ない。時間がかかった分は `late` に出る。

## 作業中の変更の目標（G4〜G8。変更の合否に使う）

リポジトリの直下で実行する。Go は `go.mod` の版を使う。`mise exec --` は、mise（道具の版をそろえる道具）で入れた Go を使うために付けてある。`go version` が `go.mod` の版を出すなら、外してよい。G4〜G8 は、2027-01-01 にコミット efddb1f で測り、5 つとも目標の値だった。

```bash
# G4（今 5。何も出なければ失敗）
out=$(mise exec -- go test -count=1 -v -run '^(TestAnswerRejectsWhenItemChangedSinceSeen|TestAnswerRefusedWhenItemChanged|TestAnswerOnlyOnceUnderConcurrency|TestMessageShowsAgentAnswer|TestDetailShowsAgentAnswer)$' ./internal/...) && grep -c '^--- PASS' <<<"$out"
# G5
mise exec -- go test ./internal/queue ./internal/deliver ./internal/wait ./internal/request ./internal/plan
# G6（今 2）
out=$(mise exec -- go test -count=1 -v -run '^TestGolden' ./internal/web) && grep -c '^--- PASS' <<<"$out"
# G7
out=$(mise exec -- gofmt -l .) && [ -z "$out" ] && echo ok
mise exec -- go vet ./...
# G8（今、調べた 12 個）
h=$(mise exec -- go run . --help) && grep -oE '^  hcq [a-z]+' <<<"$h" | sort -u | while read -r c; do
  grep -qw "$c" docs/usage.md || echo "無い: $c"; done; echo "調べた $(grep -cE '^  hcq [a-z]+' <<<"$h") 個"
```

次の 2 つは時間がかかるので、最後に 1 回だけ実行する。

- Go の全体のテスト: `mise exec -- go test ./...` が全部 `ok`
- Mac アプリのテスト: `macos/` か `internal/web/testdata/api` を変えたときに、`cd macos && swift test` が全部通る

## 案を確かめるとき

回答の記録か配達に触れる直しは、小さくても `empirical-research` skill の手順を使う。skill が入っていない環境では、下の一時の環境で、変更の前と後の動きを比べる。

前の判断は、コミットの記録（`git log --oneline --grep=<語>`）、`docs/usage.md`、公開しない場所に残した作業の資料、hcq の項目で探す。項目は `hcq ls --org <org> --all` で見つけ、`HCQ_FROM= hcq get <id> --org <org>` で読む。`HCQ_FROM=` を付けないと、司令塔が打ったときに、まだ読んでいない回答まで既読になる。

一時の `HCQ_ROOT` で動かすと、本物の項目にも司令塔にも触れない。空のファイル `rex` を置くと、`hcq wait` で回答を届ける形になる。次を 1 つのシェルで続けて実行する。変えたコードを試すときは、`hcq` を `mise exec -- go run .` に替える。

```bash
T=$(mktemp -d); mkdir -p $T/t/queue; touch $T/t/rex
id=$(HCQ_ROOT=$T hcq add --org t --type decision --area t --from t --title 試し --summary 試し --option A=a --option B=b)
HCQ_ROOT=$T hcq answer $id --org t --action choose --choice A   # 届けの状態は pending
HCQ_ROOT=$T hcq wait --org t --from t                           # 知らせる文が出て announced。終了コードは 2
HCQ_ROOT=$T HCQ_FROM=t hcq get $id --org t                      # 読むと delivered
```
