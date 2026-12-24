import HcqKit
import SwiftUI

/// 上の 2 段（設計 8.1）。1 段目は表示の切り替え、org の選択、キー一覧。2 段目は表示の名前、件数、「…も表示」。
struct Toolbar: View {
    @Environment(AppEnvironment.self) private var env
    @Environment(KeyRouter.self) private var router

    var body: some View {
        let app = env.app
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                ForEach(AppView.allCases, id: \.self) { view in
                    viewButton(view, selected: view == app.view)
                }
                Spacer()
                // 選んだら org を変え、4 つを読み直す。項目の選び直しと同じく AppModel を通す（app.js:114）
                Picker("org の切り替え", selection: Binding(
                    get: { app.org ?? "" },
                    set: { next in Task { await app.setOrg(next.isEmpty ? nil : next) } }
                )) {
                    ForEach(orgChoices(app), id: \.self) { org in
                        Text(verbatim: org.isEmpty ? "すべての org" : org).tag(org) // app.js:122
                    }
                }
                .labelsHidden()
                .frame(maxWidth: 220)
                Button("?") { router.showingHelp = true }
                    .help("キー操作") // index.html:14
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .background(Color.sidebar)
            .environment(\.colorScheme, .dark)

            HStack(spacing: 14) {
                Text(verbatim: Self.title(app.view)).font(.title3.bold())
                Text(verbatim: countText(app))
                    .font(.caption)
                    .foregroundStyle(Tint.muted)
                Spacer()
                Toggle(isOn: Binding(get: { showsAll(app) }, set: { _ in Task { await app.toggleShowAll() } })) {
                    HStack(spacing: 6) {
                        Text(verbatim: Self.showAllLabel(app.view))
                        Kbd("Tab") // index.html:19
                    }
                    .font(.caption)
                    .foregroundStyle(Tint.muted)
                }
                .toggleStyle(.switch)
                .controlSize(.small)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            Divider()
        }
    }

    private func viewButton(_ view: AppView, selected: Bool) -> some View {
        Button {
            Task { await env.app.setView(view) }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: Self.icon(view))
                Text(verbatim: Self.title(view))
                Text(verbatim: String(count(view)))
                    .font(.caption)
                    .padding(.horizontal, 5)
                    .background(Color.white.opacity(0.07), in: RoundedRectangle(cornerRadius: 5))
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .foregroundStyle(selected ? Color(hex: 0xffd18a) : Color(hex: 0xbbc4c5)) // app.css:24、29
            .background(selected ? Color(hex: 0x41403a) : .clear, in: RoundedRectangle(cornerRadius: 8))
        }
        .buttonStyle(.plain)
    }

    /// 表示のボタンの件数（app.js:590-596）。
    private func count(_ view: AppView) -> Int {
        switch view {
        case .queue: env.app.queue.items.filter { $0.status == "open" }.count
        case .requests: RequestLabels.activeCount(env.app.requests.list)
        case .plans: PlanLabels.unfinishedCount(env.app.plans.plans)
        case .board: BoardNav.yourTurnCount(env.app.board.cards)
        }
    }

    /// 表示の名前の横の文（app.js:606-609）。
    private func countText(_ app: AppModel) -> String {
        switch app.view {
        case .queue: ItemLabels.queueCountText(app.queue.items)
        case .requests: RequestLabels.childErrorNote(hcError: app.requests.hcError, rexError: app.requests.rexError)
        case .plans: ""
        case .board: BoardLabels.childErrorNote(app.board.childErrors)
        }
    }

    private func showsAll(_ app: AppModel) -> Bool {
        switch app.view {
        case .queue: app.queue.showAll
        case .requests: app.requests.showAll
        case .plans: app.plans.showAll
        case .board: app.board.foldOpen
        }
    }

    /// 「…も表示」の文（app.js:603）。
    private static func showAllLabel(_ view: AppView) -> String {
        switch view {
        case .queue: "回答済み・後回しも表示"
        case .requests: "閉じた依頼も表示"
        case .plans: "終わったプランも表示"
        case .board: "後回しにしたものも表示"
        }
    }

    /// all と org の一覧。選んでいる org が一覧に無くても、選べるように残す（app.js:117-124）。
    private func orgChoices(_ app: AppModel) -> [String] {
        var orgs = [""] + app.queue.orgs
        if let org = app.org, !orgs.contains(org) { orgs.append(org) }
        return orgs
    }

    /// 表示の名前（app.js:8）。
    static func title(_ view: AppView) -> String {
        switch view {
        case .queue: "キュー"
        case .requests: "進行中"
        case .plans: "プラン"
        case .board: "ボード"
        }
    }

    /// 表示の印（app.js:570-574 の絵に近い SF Symbols）。
    private static func icon(_ view: AppView) -> String {
        switch view {
        case .queue: "tray"
        case .requests: "clock"
        case .plans: "doc.text"
        case .board: "rectangle.split.3x1"
        }
    }
}

/// `?` で開くキー一覧のうち、キューの表（index.html:27-45）。進行中・プラン・ボードの表は、段階 5 で足す。
struct QueueKeyHelp: View {
    @Environment(\.dismiss) private var dismiss

    private static let rows: [(String, String)] = [
        ("v / V", "キュー → 進行中 → プラン → ボードの順に表示を切り替える（V は逆）"),
        ("j / k", "次 / 前の項目"),
        ("1〜9", "選択肢を選んで回答（decision）"),
        ("a", "承認・実行した・既読"),
        ("r", "差し戻す（コメント欄が空なら、欄に移る。理由を書いて ⌘+Enter で送る。送る前に欄を出ると、⌘+Enter は下書きに戻る）"),
        ("c", "コメント欄に移る（欄は詳細の下に最初から出ている。クリックでも移れる）。コメントは次の回答に付く。macOS の音声入力もここで使う"),
        ("m", "コメントを AI に返す（項目は開いたまま。コメント欄が空なら、欄に移る。⌘+Enter で送る。送る前に欄を出ると、⌘+Enter は下書きに戻る）。詳細の「AI に返す」ボタンも同じ動き。Vimium などの拡張が m を取るときはボタンを使う"),
        ("s", "1 時間後回し"),
        ("y", "コマンド・文案をクリップボードへ"),
        ("b", "brain に覚えさせる印を切り替える"),
        ("o", "最初の証跡を新しいタブで開く"),
        ("d", "届いていない回答を送り直す"),
        ("[ / ]", "表示する org を切り替える（all → org1 → org2 …）"),
        ("tab", "回答済み・後回しも表示"),
        ("Esc", "コメント欄を出て、キー操作に戻る（書いたコメントは残る。r・m で付いた ⌘+Enter の送り先は、下書きに戻る。欄の外をクリックしても同じ。欄にいるあいだは 1 文字のキーは効かない）"),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("キー操作").font(.title2.bold()) // index.html:28
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 16, verticalSpacing: 6) {
                ForEach(Self.rows, id: \.0) { key, text in
                    GridRow {
                        Text(verbatim: key).font(.system(.body, design: .monospaced))
                        Text(verbatim: text).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            HStack {
                Spacer()
                Button("閉じる") { dismiss() } // index.html:68
                    .keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 620)
    }
}
